// Package actions holds every demo action as a function that returns its result.
// cmd/demo prints the results and cmd/web serves them.
package actions

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"

	"gdprpoc/internal/personal"
)

// querier is satisfied by *pgxpool.Pool, *pgx.Conn and pgx.Tx.
type querier interface {
	Query(ctx context.Context, sql string, args ...any) (pgx.Rows, error)
}

// AppendOnlyCode is the error code the trigger of audit_log raises (db/migrations/0005_audit_log.sql).
const AppendOnlyCode = "AU001"

type InventoryRow struct {
	Table   string `json:"table"`
	Column  string `json:"column"`
	Kind    string `json:"kind"`
	Subject string `json:"subject"`
}

// InventoryQuery is what Inventory runs; the view behind it reads only the catalogue.
const InventoryQuery = "SELECT table_name, column_name, kind,\n       coalesce(subject, '') AS subject\nFROM personal_data_inventory\nORDER BY 1, 2;"

func Inventory(ctx context.Context, q querier) ([]InventoryRow, error) {
	rows, err := q.Query(ctx, InventoryQuery)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(r pgx.CollectableRow) (InventoryRow, error) {
		var x InventoryRow
		err := r.Scan(&x.Table, &x.Column, &x.Kind, &x.Subject)
		return x, err
	})
}

type Problem struct {
	Column  string `json:"column"`
	Problem string `json:"problem"`
}

type CheckResult struct {
	Passed   bool      `json:"passed"`
	Problems []Problem `json:"problems"`
}

// allowList reads allowlist.txt the way scripts/check.sh does: the part before "|", comments skipped.
func allowList(dbDir string) (string, error) {
	raw, err := os.ReadFile(filepath.Join(dbDir, "check", "allowlist.txt"))
	if err != nil {
		return "", err
	}
	var names []string
	for _, line := range strings.Split(string(raw), "\n") {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		names = append(names, strings.ReplaceAll(strings.SplitN(line, "|", 2)[0], " ", ""))
	}
	return strings.Join(names, ","), nil
}

func RunCheck(ctx context.Context, q querier, dbDir string) (CheckResult, error) {
	allow, err := allowList(dbDir)
	if err != nil {
		return CheckResult{}, err
	}
	sqlText, err := os.ReadFile(filepath.Join(dbDir, "check", "unmarked.sql"))
	if err != nil {
		return CheckResult{}, err
	}
	// The file is written for psql, which binds :'allow'; here the same value is bound as $1.
	query := strings.ReplaceAll(string(sqlText), ":'allow'", "$1")
	rows, err := q.Query(ctx, query, allow)
	if err != nil {
		return CheckResult{}, err
	}
	problems, err := pgx.CollectRows(rows, func(r pgx.CollectableRow) (Problem, error) {
		var p Problem
		err := r.Scan(&p.Column, &p.Problem)
		return p, err
	})
	return CheckResult{Passed: len(problems) == 0, Problems: problems}, err
}

// DemoChange is the SQL of db/demo/unmarked_column.sql without its comment lines.
func DemoChange(dbDir string) (string, error) {
	raw, err := os.ReadFile(filepath.Join(dbDir, "demo", "unmarked_column.sql"))
	if err != nil {
		return "", err
	}
	var keep []string
	for _, line := range strings.Split(string(raw), "\n") {
		if t := strings.TrimSpace(line); t != "" && !strings.HasPrefix(t, "--") {
			keep = append(keep, line)
		}
	}
	return strings.Join(keep, "\n"), nil
}

// inRolledBackTx runs fn in a transaction of the migration role and always rolls it back.
func inRolledBackTx(ctx context.Context, migURL string, fn func(pgx.Tx) error) error {
	conn, err := connect(ctx, migURL)
	if err != nil {
		return err
	}
	defer conn.Close(ctx)
	tx, err := conn.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	// A schema change that waits behind a long query makes every later query wait too: give up instead.
	if _, err := tx.Exec(ctx, "SET LOCAL lock_timeout = '2s'"); err != nil {
		return err
	}
	return fn(tx)
}

// CheckAfterDemoMigration applies the demo change as the migration role, runs the check, and rolls back.
func CheckAfterDemoMigration(ctx context.Context, migURL, dbDir string) (CheckResult, error) {
	change, err := DemoChange(dbDir)
	if err != nil {
		return CheckResult{}, err
	}
	var res CheckResult
	err = inRolledBackTx(ctx, migURL, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, change); err != nil {
			return fmt.Errorf("the database refused the demo change: %w", err)
		}
		res, err = RunCheck(ctx, tx, dbDir)
		return err
	})
	return res, err
}

type Step struct {
	Statement string  `json:"statement"`
	Rewritten bool    `json:"rewritten"`
	Ms        float64 `json:"ms"`
}

type MarkResult struct {
	Rows           int    `json:"rows"`
	Steps          []Step `json:"steps"`
	LongValueError string `json:"longValueError"`
}

// MarkExisting changes a column that holds rows, in a transaction that is rolled back. The rule is added
// NOT VALID and validated in a second step: validation takes a lock that lets reads and writes go on.
func MarkExisting(ctx context.Context, migURL string) (MarkResult, error) {
	const rows = 50000
	res := MarkResult{Rows: rows}
	err := inRolledBackTx(ctx, migURL, func(tx pgx.Tx) error {
		if _, err := tx.Exec(ctx, "CREATE TABLE mark_existing_demo (id int PRIMARY KEY, note varchar(100))"); err != nil {
			return err
		}
		if _, err := tx.Exec(ctx, "INSERT INTO mark_existing_demo SELECT g, 'note ' || g FROM generate_series(1, $1) g", rows); err != nil {
			return err
		}
		for _, stmt := range []string{
			"ALTER TABLE mark_existing_demo ALTER COLUMN note TYPE personal_text",
			"ALTER TABLE mark_existing_demo ADD CONSTRAINT note_length CHECK (char_length(note) <= 100) NOT VALID",
			"ALTER TABLE mark_existing_demo VALIDATE CONSTRAINT note_length",
		} {
			var before, after *int64
			if err := tx.QueryRow(ctx, "SELECT pg_relation_filenode('mark_existing_demo')::int8").Scan(&before); err != nil {
				return err
			}
			start := time.Now()
			if _, err := tx.Exec(ctx, stmt); err != nil {
				return err
			}
			ms := float64(time.Since(start).Microseconds()) / 1000
			if err := tx.QueryRow(ctx, "SELECT pg_relation_filenode('mark_existing_demo')::int8").Scan(&after); err != nil {
				return err
			}
			res.Steps = append(res.Steps, Step{Statement: stmt, Rewritten: *before != *after, Ms: ms})
		}
		// A failed statement aborts the transaction, so the try runs in a savepoint.
		sp, err := tx.Begin(ctx)
		if err != nil {
			return err
		}
		defer sp.Rollback(ctx)
		_, err = sp.Exec(ctx, "INSERT INTO mark_existing_demo VALUES (-1, repeat('x', 150))")
		pgErr, ok := errors.AsType[*pgconn.PgError](err)
		if !ok || pgErr.Code != "23514" {
			return fmt.Errorf("a 150-character value was not refused by the rule: %v", err)
		}
		res.LongValueError = pgErr.Message
		return nil
	})
	return res, err
}

type RoundTripResult struct {
	FullName  personal.Text
	Email     personal.Text
	CreatedBy personal.Actor
	UpdatedBy personal.Actor // NULL in the database
	Extra     personal.JSON
	Same      bool // every value read back equals the value written
	NullKept  bool // the NULL came back as a NULL
}

const (
	writtenName  = "Pat Roundtrip"
	writtenEmail = "pat.roundtrip@example.invalid"
	writtenActor = "u-1001"
	writtenExtra = `{"floor": 3}`
)

// RoundTrip writes and reads in a transaction that is rolled back, so the sample data stays the same.
func RoundTrip(ctx context.Context, pool *pgxpool.Pool) (RoundTripResult, error) {
	var res RoundTripResult
	tx, err := pool.Begin(ctx)
	if err != nil {
		return res, err
	}
	defer tx.Rollback(ctx)

	var contactID int64
	err = tx.QueryRow(ctx, `INSERT INTO contact_person (tenant_id, full_name, email, created_by, updated_by)
	                        VALUES (1, $1, $2, $3, $4) RETURNING id`,
		personal.NewText(writtenName), personal.NewText(writtenEmail), personal.NewActor(writtenActor), personal.Actor{}).Scan(&contactID)
	if err != nil {
		return res, fmt.Errorf("insert contact_person: %w", err)
	}
	if _, err = tx.Exec(ctx, `INSERT INTO work_order (tenant_id, contact_person_id, title, status, extra, created_by)
	                          VALUES (1, $1, 'Round trip', 'open', $2, $3)`,
		contactID, personal.NewJSON(writtenExtra), personal.NewActor(writtenActor)); err != nil {
		return res, fmt.Errorf("insert work_order: %w", err)
	}
	err = tx.QueryRow(ctx, "SELECT full_name, email, created_by, updated_by FROM contact_person WHERE id = $1", contactID).
		Scan(&res.FullName, &res.Email, &res.CreatedBy, &res.UpdatedBy)
	if err != nil {
		return res, fmt.Errorf("read contact_person: %w", err)
	}
	if err = tx.QueryRow(ctx, "SELECT extra FROM work_order WHERE contact_person_id = $1", contactID).Scan(&res.Extra); err != nil {
		return res, fmt.Errorf("read work_order: %w", err)
	}
	res.NullKept = res.UpdatedBy.IsNull()
	var extra, written any
	if err := json.Unmarshal([]byte(res.Extra.Reveal()), &extra); err != nil {
		return res, err
	}
	_ = json.Unmarshal([]byte(writtenExtra), &written) // jsonb does not keep the spacing, so compare the content
	res.Same = res.FullName.Reveal() == writtenName && res.Email.Reveal() == writtenEmail &&
		res.CreatedBy.Reveal() == writtenActor && fmt.Sprint(extra) == fmt.Sprint(written)
	return res, nil
}

// PlainResult is what code with its own SQL and plain Go strings does on marked columns, in one query mode.
type PlainResult struct {
	Mode        string `json:"mode"`
	Read        string `json:"read"`        // the three values read back, and the NULL, as plain strings
	AfterUpdate string `json:"afterUpdate"` // full_name after an UPDATE with a plain string
	Extra       string `json:"extra"`       // the personal_json value read as a plain string
	Same        bool   `json:"same"`        // every value read back equals the value written
}

// PlainStrings runs the round trip of RoundTrip with no type of package personal, once per query mode, each in
// a transaction that is rolled back. The pool's own settings give the first mode; the second is the simple
// protocol, which sends every value as text.
func PlainStrings(ctx context.Context, pool *pgxpool.Pool) ([]PlainResult, error) {
	cfg := pool.Config().ConnConfig.Copy()
	var out []PlainResult
	for _, m := range []struct {
		name string
		mode pgx.QueryExecMode
	}{{"default (prepared statements)", pgx.QueryExecModeCacheStatement}, {"simple protocol (text)", pgx.QueryExecModeSimpleProtocol}} {
		cfg.DefaultQueryExecMode = m.mode
		res, err := plainStrings(ctx, cfg, m.name)
		if err != nil {
			return nil, fmt.Errorf("%s: %w", m.name, err)
		}
		out = append(out, res)
	}
	return out, nil
}

func plainStrings(ctx context.Context, cfg *pgx.ConnConfig, mode string) (PlainResult, error) {
	res := PlainResult{Mode: mode}
	conn, err := pgx.ConnectConfig(ctx, cfg)
	if err != nil {
		return res, err
	}
	defer conn.Close(ctx)
	tx, err := conn.Begin(ctx)
	if err != nil {
		return res, err
	}
	defer tx.Rollback(ctx)

	var id int64
	if err = tx.QueryRow(ctx, `INSERT INTO contact_person (tenant_id, full_name, email, created_by)
	                        VALUES (1, $1, $2, $3) RETURNING id`, writtenName, writtenEmail, writtenActor).Scan(&id); err != nil {
		return res, fmt.Errorf("insert contact_person: %w", err)
	}
	if _, err = tx.Exec(ctx, `INSERT INTO work_order (tenant_id, contact_person_id, title, status, extra, created_by)
	                          VALUES (1, $1, 'Plain strings', 'open', $2, $3)`, id, writtenExtra, writtenActor); err != nil {
		return res, fmt.Errorf("insert work_order: %w", err)
	}
	var name, email, createdBy string
	var updatedBy *string
	if err = tx.QueryRow(ctx, "SELECT full_name, email, created_by, updated_by FROM contact_person WHERE id = $1", id).
		Scan(&name, &email, &createdBy, &updatedBy); err != nil {
		return res, fmt.Errorf("read contact_person: %w", err)
	}
	const updated = "Pat Updated"
	if _, err = tx.Exec(ctx, "UPDATE contact_person SET full_name = $1 WHERE id = $2", updated, id); err != nil {
		return res, fmt.Errorf("update contact_person: %w", err)
	}
	if err = tx.QueryRow(ctx, "SELECT full_name FROM contact_person WHERE id = $1", id).Scan(&res.AfterUpdate); err != nil {
		return res, fmt.Errorf("read the updated name: %w", err)
	}
	if err = tx.QueryRow(ctx, "SELECT extra FROM work_order WHERE contact_person_id = $1", id).Scan(&res.Extra); err != nil {
		return res, fmt.Errorf("read work_order: %w", err)
	}
	res.Read = fmt.Sprintf("%s, %s, %s, updated_by NULL: %v", name, email, createdBy, updatedBy == nil)
	res.Same = name == writtenName && email == writtenEmail && createdBy == writtenActor && updatedBy == nil &&
		res.AfterUpdate == updated && res.Extra == writtenExtra
	return res, nil
}

func (r RoundTripResult) Text() string {
	return fmt.Sprintf("read back as personal.Text, personal.JSON and personal.Actor; printed with %%v: %v %v %v %v\n"+
		"every value equals the value written: %v\n"+
		"a NULL column comes back as a NULL: %v\n"+
		"(the transaction is rolled back, the sample data is unchanged)\n",
		r.FullName, r.Email, r.CreatedBy, r.Extra, r.Same, r.NullKept)
}

type logged struct {
	Tenant    int64
	FullName  personal.Text
	Email     personal.Text
	CreatedBy personal.Actor
	Extra     personal.JSON
	Stored    personal.Encrypted
}

// MaskedLoggingCode is the call the first two lines of MaskedLogging make, for the page to show.
const MaskedLoggingCode = `slog.Info("contact", "row", row, "full_name", row.FullName)`

// sampleClear is the value behind the encrypted sample of MaskedLogging.
const sampleClear = "000000-00001"

// MaskedLogging logs one real contact in every common form and returns the lines. It fails when a line holds a value.
func MaskedLogging(ctx context.Context, pool *pgxpool.Pool) (string, error) {
	var row logged
	err := pool.QueryRow(ctx, `SELECT c.tenant_id, c.full_name, c.email, c.created_by, w.extra
	                           FROM contact_person c JOIN work_order w ON w.contact_person_id = c.id
	                           WHERE w.extra IS NOT NULL ORDER BY c.id LIMIT 1`).
		Scan(&row.Tenant, &row.FullName, &row.Email, &row.CreatedBy, &row.Extra)
	if err != nil {
		return "", err
	}
	// A throw-away key makes an encrypted sample that exists in every state of the database, also before the
	// column of the encrypted type is made.
	var key personal.Key
	rand.Read(key[:])
	if row.Stored, err = personal.NewEncrypted(key, sampleClear, "sample", "value", 1); err != nil {
		return "", err
	}
	var buf bytes.Buffer
	noTime := &slog.HandlerOptions{ReplaceAttr: func(g []string, a slog.Attr) slog.Attr {
		if a.Key == slog.TimeKey && len(g) == 0 {
			return slog.Attr{}
		}
		return a
	}}
	buf.WriteString("slog JSON handler:  ")
	slog.New(slog.NewJSONHandler(&buf, noTime)).Info("contact", "row", row, "full_name", row.FullName)
	buf.WriteString("slog text handler:  ")
	slog.New(slog.NewTextHandler(&buf, noTime)).Info("contact", "row", row, "full_name", row.FullName)
	asJSON, err := json.Marshal(row)
	if err != nil {
		return "", err
	}
	fmt.Fprintf(&buf, "encoding/json:      %s\n", asJSON)
	fmt.Fprintf(&buf, "fmt %%v %%+v %%#v %%s:  %v | %+v | %#v | %s\n", row.Email, row.Email, row.Email, row.Email)
	for _, v := range []any{row.FullName, row.CreatedBy, row.Extra, row.Stored} {
		fmt.Fprintf(&buf, "%T:  %v | %+v | %#v | %s | %q | %x\n", v, v, v, v, v, v, v)
	}
	fmt.Fprintf(&buf, "errors:  %v\n", fmt.Errorf("lookup of %v failed: %w", row.Email, errors.New("timeout")))

	Note(ctx, "wrote one contact to a log buffer in every common form, then checked that no line holds a value")
	out := buf.String()
	for _, secret := range []string{row.FullName.Reveal(), row.Email.Reveal(), row.CreatedBy.Reveal(), row.Extra.Reveal(), row.Stored.Reveal(), sampleClear} {
		if secret != "" && strings.Contains(out, secret) {
			return out, errors.New("a log line holds a personal value")
		}
	}
	if !strings.Contains(out, "***") {
		return out, errors.New("no log line holds the mask")
	}
	return out, nil
}
