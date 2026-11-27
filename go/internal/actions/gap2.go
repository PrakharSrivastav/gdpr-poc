package actions

import (
	"context"
	"errors"
	"fmt"
	"os"
	"slices"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"

	"gdprpoc/internal/personal"
)

// EncryptedKind is the marking type of a column the application keeps encrypted. The decision of a team is the
// type of a column; the job and the reveal find the columns through the catalogue.
const EncryptedKind = "personal_national_id"

// EncryptedQuery is the work list of the job: the catalogue names every column of the encrypted type.
const EncryptedQuery = "SELECT table_name, column_name\nFROM personal_data_inventory\nWHERE kind = 'personal_national_id'\nORDER BY 1, 2;"

// The job applies three files of db/gap-fixes, each recorded in schema_migration in the transaction that runs it.
// Gap2Version is the last one: when it is recorded, the whole fix is done.
const (
	gap2DecisionVersion = "gap2_record_decision.sql"
	gap2RuleVersion     = "gap2_add_rule.sql"
	Gap2Version         = "gap2_encrypted_validated.sql"
)

// Purposes is the fixed list of reasons for a read event (a reveal or a search). The database holds the same list
// in audit_log_read_purpose; this copy refuses a wrong purpose before any statement runs and feeds the page.
var Purposes = []string{"verify_identity", "access_request", "support_case"}

// DemoUser is the user the demo acts as: it has no sign-in, so every reveal names this one invented id, in the
// form the user store uses.
const DemoUser = "u-1001"

// ErrRefused marks a request the demo refuses on purpose; nothing was written and nothing was returned.
var ErrRefused = errors.New("refused")

type EncryptedColumn struct {
	Table  string `json:"table"`
	Column string `json:"column"`
}

func EncryptedColumns(ctx context.Context, q querier) ([]EncryptedColumn, error) {
	rows, err := q.Query(ctx, EncryptedQuery)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowToStructByPos[EncryptedColumn])
}

// pkColumn finds the primary key of a table in the catalogue. It must be one column.
func pkColumn(ctx context.Context, q querier, table string) (string, error) {
	rows, err := q.Query(ctx, `SELECT a.attname::text FROM pg_index i
	  JOIN pg_attribute a ON a.attrelid = i.indrelid AND a.attnum = ANY (i.indkey)
	  WHERE i.indrelid = to_regclass($1) AND i.indisprimary`, pgx.Identifier{table}.Sanitize())
	if err != nil {
		return "", err
	}
	names, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		return "", err
	}
	if len(names) != 1 {
		return "", fmt.Errorf("%s needs a primary key of one column, it has %d", table, len(names))
	}
	return names[0], nil
}

type EncryptedCount struct {
	EncryptedColumn
	Values int `json:"values"`
	Stored int `json:"stored"` // values in the stored form
}

// EncryptedCounts counts, per column of the encrypted type, the stored values and those in the stored form.
func EncryptedCounts(ctx context.Context, q querier) ([]EncryptedCount, error) {
	cols, err := EncryptedColumns(ctx, q)
	if err != nil {
		return nil, err
	}
	out := make([]EncryptedCount, 0, len(cols))
	for _, c := range cols {
		col := pgx.Identifier{c.Column}.Sanitize()
		rows, err := q.Query(ctx, fmt.Sprintf("SELECT count(%[1]s)::int, (count(%[1]s) FILTER (WHERE %[1]s ~ $1))::int FROM %[2]s",
			col, pgx.Identifier{c.Table}.Sanitize()), personal.StoredPattern)
		if err != nil {
			return nil, err
		}
		n, err := pgx.CollectOneRow(rows, pgx.RowToStructByPos[struct{ Values, Stored int }])
		if err != nil {
			return nil, err
		}
		out = append(out, EncryptedCount{c, n.Values, n.Stored})
	}
	return out, nil
}

type EncryptColumnReport struct {
	Table         string `json:"table"`
	Column        string `json:"column"`
	Before        string `json:"before"` // marking type before the job; the same as the kind when the decision was recorded earlier
	Encrypted     int    `json:"encrypted"`
	AlreadyStored int    `json:"alreadyStored"`
}

// Sample is one value before and after. Before is clear on purpose: it shows what the job changed, and the
// data is invented.
type Sample struct {
	Table  string `json:"table"`
	Column string `json:"column"`
	RowID  int64  `json:"rowId"`
	Before string `json:"before"`
	After  string `json:"after"` // shortened
}

type EncryptReport struct {
	AlreadyDone bool                  `json:"alreadyDone"`
	Version     string                `json:"version"`
	Kind        string                `json:"kind"`
	Columns     []EncryptColumnReport `json:"columns"`
	Sample      *Sample               `json:"sample"`
}

// kinds reads the marking type of every personal column, keyed by table.column.
func kinds(ctx context.Context, q querier) (map[string]string, error) {
	rows, err := q.Query(ctx, "SELECT table_name, column_name, kind FROM personal_data_inventory")
	if err != nil {
		return nil, err
	}
	all, err := pgx.CollectRows(rows, pgx.RowToStructByPos[struct{ Table, Column, Kind string }])
	if err != nil {
		return nil, err
	}
	out := make(map[string]string, len(all))
	for _, a := range all {
		out[a.Table+"."+a.Column] = a.Kind
	}
	return out, nil
}

// EncryptColumns records the decision and encrypts every column of the encrypted type. The order is the one a
// team can copy onto a live table, each step its own transaction:
//  1. record the decision: the type, and the column's change to it (no rewrite);
//  2. add the rule "stored form" NOT VALID, so no readable value can be written from then on;
//  3. encrypt the stored values, one transaction per column;
//  4. VALIDATE the rule, which tests the shape of every stored value, and record the fix.
//
// A run that stops at any step can be run again: it skips a recorded file and finds only the values left.
// The rule only refuses new readable values, so a stop after step 2 leaves a safe state.
func EncryptColumns(ctx context.Context, migURL, dbDir, keyPath string) (EncryptReport, error) {
	rep := EncryptReport{Version: Gap2Version, Kind: EncryptedKind}
	conn, err := connect(ctx, migURL)
	if err != nil {
		return rep, err
	}
	defer conn.Close(ctx)
	// A schema change that waits behind a long query makes every later query wait too: give up instead.
	if _, err := conn.Exec(ctx, "SET lock_timeout = '2s'"); err != nil {
		return rep, err
	}
	if rep.AlreadyDone, err = recorded(ctx, conn, Gap2Version); err != nil || rep.AlreadyDone {
		return rep, err
	}
	// The decision file is recorded but the type is gone: the next file would fail with a raw error, so stop first.
	if done, err := recorded(ctx, conn, gap2DecisionVersion); err != nil {
		return rep, err
	} else if done {
		var typeID *string
		if err := conn.QueryRow(ctx, "SELECT to_regtype($1)::text", EncryptedKind).Scan(&typeID); err != nil {
			return rep, err
		}
		if typeID == nil {
			return rep, fmt.Errorf("%s is recorded in schema_migration but the type %s does not exist. Nothing was changed. Remove the record or restore the type, then run the job again", gap2DecisionVersion, EncryptedKind)
		}
	}
	key, err := personal.LoadKey(keyPath)
	if errors.Is(err, os.ErrNotExist) {
		// Only the job makes a key, and never when values are already in the stored form: a new key cannot open them.
		counts, cerr := EncryptedCounts(ctx, conn)
		if cerr != nil {
			return rep, cerr
		}
		for _, c := range counts {
			if c.Stored > 0 {
				return rep, fmt.Errorf("the key file is missing but %s.%s already holds %d encrypted values: a new key cannot open them. Restore the key file; none was made", c.Table, c.Column, c.Stored)
			}
		}
		key, err = personal.CreateKey(keyPath)
	}
	if err != nil {
		return rep, err
	}
	Note(ctx, "opened the key file in the key volume (a missing one was made first); the values are encrypted in the program, the database gets only the result")
	before, err := kinds(ctx, conn)
	if err != nil {
		return rep, err
	}
	for _, v := range []string{gap2DecisionVersion, gap2RuleVersion} {
		if err := applyFile(ctx, conn, dbDir, v); err != nil {
			return rep, fmt.Errorf("%s was not applied: %w", v, err)
		}
	}
	cols, err := EncryptedColumns(ctx, conn)
	if err != nil {
		return rep, err
	}
	var done []string
	left := func(cause error) error {
		state := "none yet"
		if len(done) > 0 {
			state = strings.Join(done, ", ")
		}
		return fmt.Errorf("%w. State: the rule \"stored form\" is in place, which is safe because it only refuses new readable values; columns encrypted: %s; every other column is unchanged. Fix the cause and run the job again: it finishes what is left", cause, state)
	}
	for _, c := range cols {
		name := c.Table + "." + c.Column
		cr := EncryptColumnReport{Table: c.Table, Column: c.Column, Before: before[name]}
		// A large table is encrypted in batches of rows, each its own transaction; the demo uses one per column.
		if err := encryptColumn(ctx, conn, key, c, &cr, &rep.Sample); err != nil {
			return rep, left(fmt.Errorf("%s was not encrypted: %w", name, err))
		}
		rep.Columns = append(rep.Columns, cr)
		done = append(done, name)
	}
	if err := applyFile(ctx, conn, dbDir, Gap2Version); err != nil {
		return rep, left(fmt.Errorf("the rule could not be validated: %w", err))
	}
	return rep, nil
}

// encryptColumn reads the values of the column and replaces each one that is not in the stored form. The row
// is found by its primary key, and the update only goes through when the row still holds the value that was read.
func encryptColumn(ctx context.Context, conn *pgx.Conn, key personal.Key, c EncryptedColumn, cr *EncryptColumnReport, sample **Sample) error {
	pk, err := pkColumn(ctx, conn, c.Table)
	if err != nil {
		return err
	}
	tbl, col, id := pgx.Identifier{c.Table}.Sanitize(), pgx.Identifier{c.Column}.Sanitize(), pgx.Identifier{pk}.Sanitize()
	rows, err := conn.Query(ctx, fmt.Sprintf("SELECT %[1]s, %[2]s FROM %[3]s WHERE %[2]s IS NOT NULL ORDER BY 1", id, col, tbl))
	if err != nil {
		return err
	}
	stored, err := pgx.CollectRows(rows, pgx.RowToStructByPos[struct {
		ID    int64
		Value string
	}])
	if err != nil {
		return err
	}
	tx, err := conn.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	if err := setActor(ctx, tx, actorGap2); err != nil {
		return err
	}
	for _, s := range stored {
		if personal.IsStored(s.Value) {
			cr.AlreadyStored++
			continue
		}
		enc, err := personal.NewEncrypted(key, s.Value, c.Table, c.Column, s.ID)
		if err != nil {
			return err
		}
		tag, err := tx.Exec(ctx, fmt.Sprintf("UPDATE %s SET %s = $1 WHERE %s = $2 AND %s = $3", tbl, col, id, col), enc, s.ID, s.Value)
		if err != nil {
			return err
		}
		if tag.RowsAffected() != 1 {
			return fmt.Errorf("row %d changed while the job ran", s.ID)
		}
		cr.Encrypted++
		if *sample == nil {
			*sample = &Sample{c.Table, c.Column, s.ID, s.Value, personal.Shorten(enc.Reveal())}
		}
	}
	return tx.Commit(ctx)
}

type MaskedValue struct {
	Table  string `json:"table"`
	Column string `json:"column"`
	ID     int64  `json:"id"`
	Value  string `json:"value"` // always ***; the value is never decrypted
}

// Masked lists the rows that hold a value in every column of the encrypted type, shown as ***, without the key.
func Masked(ctx context.Context, q querier) ([]MaskedValue, error) {
	cols, err := EncryptedColumns(ctx, q)
	if err != nil {
		return nil, err
	}
	out := []MaskedValue{}
	for _, c := range cols {
		pk, err := pkColumn(ctx, q, c.Table)
		if err != nil {
			return nil, err
		}
		rows, err := q.Query(ctx, fmt.Sprintf("SELECT %s, %s FROM %s WHERE %[2]s IS NOT NULL ORDER BY 1", pgx.Identifier{pk}.Sanitize(), pgx.Identifier{c.Column}.Sanitize(), pgx.Identifier{c.Table}.Sanitize()))
		if err != nil {
			return nil, err
		}
		got, err := pgx.CollectRows(rows, func(r pgx.CollectableRow) (MaskedValue, error) {
			m := MaskedValue{Table: c.Table, Column: c.Column}
			var v personal.Encrypted
			if err := r.Scan(&m.ID, &v); err != nil {
				return m, err
			}
			m.Value = v.String()
			return m, nil
		})
		if err != nil {
			return nil, err
		}
		out = append(out, got...)
	}
	return out, nil
}

type AuditLine struct {
	ID       int64     `json:"id"`
	At       time.Time `json:"at"`
	TenantID int64     `json:"tenantId"`
	Actor    string    `json:"actor"`
	Action   string    `json:"action"`
	Table    string    `json:"table"`
	Column   string    `json:"column"`
	RowID    int64     `json:"rowId"`
	Purpose  string    `json:"purpose"`
}

type Revealed struct {
	Value string    `json:"value"`
	Audit AuditLine `json:"audit"`
}

// Reveal writes the audit line first and decrypts second, in one transaction: when the line cannot be written,
// or the value cannot be read or decrypted, nothing is committed and nothing is returned. The table and the column
// are taken from the catalogue, so request text never reaches SQL as an identifier. A request the demo refuses on
// purpose wraps ErrRefused. A refused request (bad purpose, wrong column, missing row, no stored value) writes no line.
func Reveal(ctx context.Context, pool *pgxpool.Pool, key personal.Key, table, column string, rowID int64, purpose string) (Revealed, error) {
	var res Revealed
	if !slices.Contains(Purposes, purpose) {
		return res, fmt.Errorf("%w: the purpose %q is not on the list (%s)", ErrRefused, purpose, strings.Join(Purposes, ", "))
	}
	cols, err := EncryptedColumns(ctx, pool)
	if err != nil {
		return res, err
	}
	if !slices.Contains(cols, EncryptedColumn{table, column}) {
		return res, fmt.Errorf("%w: %s.%s is not a column of an encrypted type", ErrRefused, table, column)
	}
	pk, err := pkColumn(ctx, pool, table)
	if err != nil {
		return res, err
	}
	tbl, col, id := pgx.Identifier{table}.Sanitize(), pgx.Identifier{column}.Sanitize(), pgx.Identifier{pk}.Sanitize()
	tx, err := pool.Begin(ctx)
	if err != nil {
		return res, err
	}
	defer tx.Rollback(ctx)
	var stored personal.Encrypted
	err = tx.QueryRow(ctx, fmt.Sprintf("SELECT %s FROM %s WHERE %s = $1", col, tbl, id), rowID).Scan(&stored)
	if errors.Is(err, pgx.ErrNoRows) {
		return Revealed{}, fmt.Errorf("%w: %s has no row %d", ErrRefused, table, rowID)
	}
	if err != nil {
		return Revealed{}, err
	}
	if stored.IsNull() {
		return Revealed{}, fmt.Errorf("%w: no value is stored in this row", ErrRefused)
	}
	a := &res.Audit
	err = tx.QueryRow(ctx, fmt.Sprintf(`INSERT INTO audit_log (tenant_id, actor, action, table_name, column_name, row_id, purpose)
	  SELECT tenant_id, $1::text, 'reveal', $2::text, $3::text, $4::bigint, $5::text FROM %s WHERE %s = $4
	  RETURNING id, at, tenant_id, actor::text, action, table_name, column_name, row_id, purpose`, tbl, id),
		DemoUser, table, column, rowID, purpose).
		Scan(&a.ID, &a.At, &a.TenantID, &a.Actor, &a.Action, &a.Table, &a.Column, &a.RowID, &a.Purpose)
	if errors.Is(err, pgx.ErrNoRows) {
		return Revealed{}, fmt.Errorf("%w: %s has no row %d", ErrRefused, table, rowID)
	}
	if err != nil {
		return Revealed{}, fmt.Errorf("the audit line was not written, so nothing is returned: %w", err)
	}
	if res.Value, err = stored.Open(key, table, column, rowID); err != nil {
		return Revealed{}, err
	}
	if err := tx.Commit(ctx); err != nil {
		return Revealed{}, fmt.Errorf("the audit line was not committed, so nothing is returned: %w", err)
	}
	return res, nil
}

// TryReadable tries to save a readable value in the first column of the encrypted type, in a transaction that is
// rolled back.
func TryReadable(ctx context.Context, migURL string) (TryResult, error) {
	var res TryResult
	err := inRolledBackTx(ctx, migURL, func(tx pgx.Tx) error {
		cols, err := EncryptedColumns(ctx, tx)
		if err != nil {
			return err
		}
		if len(cols) == 0 {
			return errors.New("no column of an encrypted type: record the decision first")
		}
		res.Table, res.Column = cols[0].Table, cols[0].Column
		tbl, col := pgx.Identifier{res.Table}.Sanitize(), pgx.Identifier{res.Column}.Sanitize()
		// A failed statement aborts the transaction, so the try runs in a savepoint.
		sp, err := tx.Begin(ctx)
		if err != nil {
			return err
		}
		defer sp.Rollback(ctx)
		tag, err := sp.Exec(ctx, fmt.Sprintf("UPDATE %[1]s SET %[2]s = '000000-99999' WHERE ctid = (SELECT ctid FROM %[1]s LIMIT 1)", tbl, col))
		if pgErr, ok := errors.AsType[*pgconn.PgError](err); ok && pgErr.Code == "23514" {
			res.Error = pgErr.Message
			return nil
		}
		if err != nil {
			return err
		}
		if tag.RowsAffected() == 0 {
			return fmt.Errorf("%s.%s has no row to try on", res.Table, res.Column)
		}
		res.Accepted = true
		return nil
	})
	return res, err
}

type StoredTable struct {
	Table   string    `json:"table"`
	Columns []string  `json:"columns"`
	Row     []*string `json:"row"` // the first row, as stored
}

// StoredRows reads, for every table with a personal column whose data is about someone other than the user, the
// first row of those columns exactly as stored. The tables and columns come from the catalogue.
func StoredRows(ctx context.Context, q querier) ([]StoredTable, error) {
	inv, err := Inventory(ctx, q)
	if err != nil {
		return nil, err
	}
	var out []StoredTable
	idx := map[string]int{}
	for _, r := range inv {
		if r.Subject == "user" || r.Subject == "" {
			continue
		}
		i, ok := idx[r.Table]
		if !ok {
			i = len(out)
			idx[r.Table] = i
			out = append(out, StoredTable{Table: r.Table})
		}
		out[i].Columns = append(out[i].Columns, r.Column)
	}
	for i, t := range out {
		quoted := make([]string, len(t.Columns))
		for j, c := range t.Columns {
			quoted[j] = pgx.Identifier{c}.Sanitize() + "::text"
		}
		rows, err := q.Query(ctx, fmt.Sprintf("SELECT %s FROM %s ORDER BY ctid LIMIT 1", strings.Join(quoted, ", "), pgx.Identifier{t.Table}.Sanitize()))
		if err != nil {
			return nil, err
		}
		defer rows.Close() // the explicit Close below frees the connection per table; this one covers the early returns
		row := make([]*string, len(t.Columns))
		dest := make([]any, len(row))
		for j := range row {
			dest[j] = &row[j]
		}
		if rows.Next() {
			if err := rows.Scan(dest...); err != nil {
				return nil, err
			}
			out[i].Row = row
		}
		rows.Close()
		if err := rows.Err(); err != nil {
			return nil, err
		}
	}
	return out, nil
}
