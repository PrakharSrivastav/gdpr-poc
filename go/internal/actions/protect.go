package actions

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"

	"gdprpoc/internal/keyclient"
)

const (
	minimiseVersion = "0007_minimise_contract.sql"
	protectVersion  = "0008_protect_contract.sql"
)

// keyKind turns a domain name into the kind the key service knows: personal_email_encrypted -> email.
func keyKind(domain string) (string, bool) {
	s, ok := strings.CutSuffix(domain, "_encrypted")
	return strings.TrimPrefix(s, "personal_"), ok
}

func applied(ctx context.Context, q Querier, version string) (bool, error) {
	var done bool
	err := q.QueryRow(ctx, "SELECT EXISTS (SELECT 1 FROM schema_migration WHERE version = $1)", version).Scan(&done)
	return done, err
}

// Minimised says whether the copies of the user's e-mail and IP address are gone.
func Minimised(ctx context.Context, q Querier) (bool, error) { return applied(ctx, q, minimiseVersion) }

// Protected says whether the clear columns are gone.
func Protected(ctx context.Context, q Querier) (bool, error) { return applied(ctx, q, protectVersion) }

// applyContract runs one file of db/contract as the migration role, records it, and rewrites the
// named tables: a dropped or updated value stays in the data file until the table is rewritten.
func applyContract(ctx context.Context, migratorURL, dbDir, version string, log *strings.Builder, rewrite ...string) error {
	ddl, err := os.ReadFile(filepath.Join(dbDir, "contract", version))
	if err != nil {
		return fmt.Errorf("read contract: %w", err)
	}
	conn, err := pgx.Connect(ctx, migratorURL)
	if err != nil {
		return fmt.Errorf("connect as the migration role: %w", err)
	}
	defer conn.Close(ctx)
	err = pgx.BeginFunc(ctx, conn, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, string(ddl)); err != nil {
			return err
		}
		_, err := tx.Exec(ctx, "INSERT INTO schema_migration (version) VALUES ($1)", version)
		return err
	})
	if err != nil {
		return fmt.Errorf("%s: %w", version, err)
	}
	fmt.Fprintf(log, "applied %s as the migration role\n", version)
	for _, t := range rewrite {
		if _, err := conn.Exec(ctx, "VACUUM (FULL) "+pgx.Identifier{t}.Sanitize()); err != nil {
			return fmt.Errorf("vacuum %s: %w", t, err)
		}
		fmt.Fprintf(log, "VACUUM (FULL) %s: old values removed from the table file\n", t)
	}
	return nil
}

// ---------- the encryption job ----------

// Protect is the one-time job: it encrypts every clear value, empties the clear column, applies the
// contract migration and rewrites the tables. The marks decide which columns it touches.
func Protect(ctx context.Context, pool *pgxpool.Pool, migratorURL, dbDir string, keys keyclient.Client) (string, error) {
	var log strings.Builder
	done, err := Protected(ctx, pool)
	if err != nil {
		return "", err
	}
	if done {
		return "already protected: " + protectVersion + " is applied, nothing to do\n", nil
	}
	minimised, err := Minimised(ctx, pool)
	if err != nil {
		return "", err
	}
	if !minimised {
		return "", errors.New("the copies of the user's e-mail are still there: run the cleanup job first (make minimise)")
	}
	if err := encryptAll(ctx, pool, keys, &log); err != nil {
		return log.String(), err
	}
	err = applyContract(ctx, migratorURL, dbDir, protectVersion, &log, "contact_person", "technician", "app_user")
	return log.String(), err
}

// encryptAll handles two cases, both found through the inventory:
//   - a clear column x with a sibling x_enc: encrypt into x_enc and empty x;
//   - a column marked *_encrypted that still holds clear bytes: encrypt in place.
func encryptAll(ctx context.Context, pool *pgxpool.Pool, keys keyclient.Client, log *strings.Builder) error {
	inv, err := Inventory(ctx, pool)
	if err != nil {
		return err
	}
	byName := map[string]string{}
	for _, r := range inv {
		byName[r.Table+"."+r.Column] = r.Kind
	}
	return pgx.BeginFunc(ctx, pool, func(tx pgx.Tx) error {
		for _, r := range inv {
			source, target := r.Column, r.Column+"_enc"
			kind, paired := keyKind(byName[r.Table+"."+target])
			inPlace := false
			if !paired {
				k, encrypted := keyKind(r.Kind)
				if !encrypted || strings.HasSuffix(r.Column, "_enc") && byName[r.Table+"."+strings.TrimSuffix(r.Column, "_enc")] != "" {
					continue
				}
				kind, target, inPlace = k, r.Column, true
			}
			t, s, d := pgx.Identifier{r.Table}.Sanitize(), pgx.Identifier{source}.Sanitize(), pgx.Identifier{target}.Sanitize()
			where := s + " IS NOT NULL"
			if inPlace {
				where += fmt.Sprintf(" AND position(convert_to('enc:v1:%s:', 'UTF8') IN %s) <> 1", kind, s)
			}
			sel := fmt.Sprintf("SELECT id, %s FROM %s WHERE %s ORDER BY id FOR UPDATE", s, t, where)
			if !inPlace {
				sel = fmt.Sprintf("SELECT id, convert_to(%s::text, 'UTF8') FROM %s WHERE %s ORDER BY id FOR UPDATE", s, t, where)
			}
			rows, err := tx.Query(ctx, sel)
			if err != nil {
				return err
			}
			type value struct {
				ID    int64
				Clear []byte
			}
			values, err := pgx.CollectRows(rows, pgx.RowToStructByPos[value])
			if err != nil {
				return err
			}
			update := fmt.Sprintf("UPDATE %s SET %s = $1 WHERE id = $2", t, d)
			if !inPlace {
				update = fmt.Sprintf("UPDATE %s SET %s = $1, %s = NULL WHERE id = $2", t, d, s)
			}
			for _, v := range values {
				sealed, err := keys.Encrypt(ctx, kind, v.Clear)
				if err != nil {
					return err
				}
				if _, err := tx.Exec(ctx, update, sealed, v.ID); err != nil {
					return fmt.Errorf("%s.%s id=%d: %w", r.Table, target, v.ID, err)
				}
			}
			fmt.Fprintf(log, "encrypted %d value(s) with key %-12s %s.%s -> %s\n", len(values), kind, r.Table, source, target)
		}
		return nil
	})
}

// ---------- what the database refuses ----------

type Refusal struct{ What, SQL, Error string }

// Refusals tries writes the schema must refuse. Each runs in a transaction that is rolled back.
func Refusals(ctx context.Context, pool *pgxpool.Pool) ([]Refusal, error) {
	tries := []Refusal{
		{What: "an e-mail where a record names the user", SQL: "INSERT INTO work_order (customer_id, title, created_by) VALUES (1, 'demo', 'dana.dispatcher@example.invalid')"},
		{What: "an id that is no user", SQL: "INSERT INTO work_order (customer_id, title, created_by) VALUES (1, 'demo', 424242)"},
		{What: "a clear e-mail in an encrypted column", SQL: "UPDATE contact_person SET email_enc = convert_to('alex.example@example.invalid', 'UTF8') WHERE id = 1"},
		{What: "an e-mail ciphertext in a phone column", SQL: "UPDATE contact_person SET phone_enc = (SELECT email_enc::bytea FROM contact_person WHERE id = 1) WHERE id = 1"},
		{What: "a change of an audit line", SQL: "UPDATE audit_log SET actor_id = 9002"},
		{What: "a removal of audit lines", SQL: "DELETE FROM audit_log"},
	}
	for i := range tries {
		tx, err := pool.Begin(ctx)
		if err != nil {
			return nil, err
		}
		tag, err := tx.Exec(ctx, tries[i].SQL)
		tx.Rollback(ctx)
		pgErr, isPg := errors.AsType[*pgconn.PgError](err)
		switch {
		case isPg:
			tries[i].Error = pgErr.Message
		case err != nil:
			return nil, err
		default:
			tries[i].Error = fmt.Sprintf("NOT REFUSED (%s)", tag)
		}
	}
	return tries, nil
}

func RefusalsText(rs []Refusal) string {
	var b strings.Builder
	for _, r := range rs {
		fmt.Fprintf(&b, "%s\n  %s\n  -> %s\n", r.What, r.SQL, r.Error)
	}
	return b.String()
}

// WrongKey relabels a real e-mail ciphertext as a phone ciphertext and asks for it with the phone key.
// It returns the answer of the key service; the call must fail.
func WrongKey(ctx context.Context, q Querier, keys keyclient.Client) (string, error) {
	var sealed []byte
	if err := q.QueryRow(ctx, "SELECT email_enc FROM contact_person WHERE email_enc IS NOT NULL ORDER BY id LIMIT 1").Scan(&sealed); err != nil {
		return "", err
	}
	relabelled := append([]byte("enc:v1:phone:"), sealed[len("enc:v1:email:"):]...)
	if _, err := keys.Decrypt(ctx, "phone", relabelled); err != nil {
		return "e-mail ciphertext, header changed to phone, decrypted with the phone key\n  -> " + err.Error() + "\n", nil
	}
	return "", errors.New("the phone key opened an e-mail ciphertext: the keys are not separate")
}

// ---------- masked read ----------

// MaskedRead lists contact persons. It selects only whether a value is on file, so no ciphertext
// leaves the database and nothing is decrypted. The decrypt counter of the key service shows it.
func MaskedRead(ctx context.Context, q Querier, keys keyclient.Client) (string, error) {
	before, err := keys.Decrypts(ctx)
	if err != nil {
		return "", err
	}
	rows, err := q.Query(ctx, `SELECT id,
		CASE WHEN email_enc IS NULL THEN '-' ELSE '***' END,
		CASE WHEN phone_enc IS NULL THEN '-' ELSE '***' END
		FROM contact_person ORDER BY id`)
	if err != nil {
		return "", err
	}
	defer rows.Close()
	var b strings.Builder
	fmt.Fprintf(&b, "%-4s %-6s %s\n", "id", "email", "phone")
	for rows.Next() {
		var id int64
		var email, phone string
		if err := rows.Scan(&id, &email, &phone); err != nil {
			return "", err
		}
		fmt.Fprintf(&b, "%-4d %-6s %s\n", id, email, phone)
	}
	if err := rows.Err(); err != nil {
		return "", err
	}
	after, err := keys.Decrypts(ctx)
	if err != nil {
		return "", err
	}
	fmt.Fprintf(&b, "decrypt calls on the key service: %d before, %d after\n", before, after)
	return b.String(), nil
}

// ---------- reveal ----------

type RevealRequest struct {
	ActorID       int64
	Table, Column string
	RowID         int64
	Purpose       string
}

// Reveal returns one clear value. The audit line is committed first: if it cannot be written, no
// value comes back. The line can therefore also record an attempt whose decrypt failed.
func Reveal(ctx context.Context, pool *pgxpool.Pool, keys keyclient.Client, req RevealRequest) (string, error) {
	inv, err := Inventory(ctx, pool)
	if err != nil {
		return "", err
	}
	// Only a table and column the inventory marks as encrypted may reach the SQL text.
	kind := ""
	for _, r := range inv {
		if k, ok := keyKind(r.Kind); ok && r.Table == req.Table && r.Column == req.Column {
			kind = k
		}
	}
	if kind == "" {
		return "", fmt.Errorf("%s.%s is not an encrypted personal column", req.Table, req.Column)
	}
	var sealed []byte
	sel := fmt.Sprintf("SELECT %s FROM %s WHERE id = $1 AND %[1]s IS NOT NULL",
		pgx.Identifier{req.Column}.Sanitize(), pgx.Identifier{req.Table}.Sanitize())
	if err := pool.QueryRow(ctx, sel, req.RowID).Scan(&sealed); err != nil {
		return "", fmt.Errorf("%s.%s id=%d: %w", req.Table, req.Column, req.RowID, err)
	}
	_, err = pool.Exec(ctx, `INSERT INTO audit_log (actor_id, action, table_name, column_name, row_id, purpose)
		VALUES ($1, 'reveal', $2, $3, $4, $5)`, req.ActorID, req.Table, req.Column, req.RowID, req.Purpose)
	if err != nil {
		return "", fmt.Errorf("no audit line, no reveal: %w", err)
	}
	clear, err := keys.Decrypt(ctx, kind, sealed)
	return string(clear), err
}

// AuditText prints the newest audit lines exactly as the table holds them.
func AuditText(ctx context.Context, q Querier, limit int) (string, error) {
	rows, err := q.Query(ctx, `SELECT id, created_at, actor_id, action, table_name, column_name, row_id, purpose
		FROM audit_log ORDER BY id DESC LIMIT $1`, limit)
	if err != nil {
		return "", err
	}
	defer rows.Close()
	var b strings.Builder
	for rows.Next() {
		var id, actor, row int64
		var at time.Time
		var action, table, column, purpose string
		if err := rows.Scan(&id, &at, &actor, &action, &table, &column, &row, &purpose); err != nil {
			return "", err
		}
		fmt.Fprintf(&b, "audit #%d %s actor=%d %s %s.%s row=%d purpose=%s\n",
			id, at.UTC().Format(time.RFC3339), actor, action, table, column, row, purpose)
	}
	return b.String(), rows.Err()
}
