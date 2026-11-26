// Package actions holds every demo action as a function that returns its result.
// cmd/demo prints the results; another front end can call the same functions.
package actions

import (
	"bytes"
	"context"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"regexp"
	"strings"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"

	"gdprpoc/internal/db"
	"gdprpoc/internal/keyclient"
	"gdprpoc/internal/personal"
)

// Querier is satisfied by *pgxpool.Pool and by pgx.Tx.
type Querier interface {
	Query(ctx context.Context, sql string, args ...any) (pgx.Rows, error)
	QueryRow(ctx context.Context, sql string, args ...any) pgx.Row
	Exec(ctx context.Context, sql string, args ...any) (pgconn.CommandTag, error)
}

// ---------- 1. inventory, read from the catalogue only ----------

type InventoryRow struct {
	Table, Column, Kind, Subject, Retention string
}

func Inventory(ctx context.Context, q Querier) ([]InventoryRow, error) {
	rows, err := q.Query(ctx, `SELECT table_name, column_name, kind, coalesce(subject,''), coalesce(retention,'')
	                           FROM personal_data_inventory ORDER BY 1, 2`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []InventoryRow
	for rows.Next() {
		var r InventoryRow
		if err := rows.Scan(&r.Table, &r.Column, &r.Kind, &r.Subject, &r.Retention); err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

func InventoryText(rows []InventoryRow) string {
	var b strings.Builder
	fmt.Fprintf(&b, "%-16s %-16s %-32s %-11s %s\n", "table", "column", "kind (domain)", "subject", "retention")
	for _, r := range rows {
		fmt.Fprintf(&b, "%-16s %-16s %-32s %-11s %s\n", r.Table, r.Column, r.Kind, r.Subject, r.Retention)
	}
	fmt.Fprintf(&b, "%d personal-data columns\n", len(rows))
	return b.String()
}

// ---------- 2. insert and read back through the generated code ----------

type RoundTripResult struct {
	Contact        db.ContactPerson
	EmailEqual     bool
	Technician     db.Technician
	NationalIDSame bool
}

// RoundTrip writes and reads in a transaction that is rolled back, so the sample data stays the same.
func RoundTrip(ctx context.Context, pool *pgxpool.Pool, keys keyclient.Client) (RoundTripResult, error) {
	var res RoundTripResult
	tx, err := pool.Begin(ctx)
	if err != nil {
		return res, err
	}
	defer tx.Rollback(ctx)
	q := db.New(tx)

	email := personal.Email("pat.roundtrip@example.invalid")
	emailEnc, err := keys.Encrypt(ctx, "email", []byte(email.Reveal()))
	if err != nil {
		return res, err
	}
	phoneEnc, err := keys.Encrypt(ctx, "phone", []byte("+00 555 0199"))
	if err != nil {
		return res, err
	}
	notes := personal.FreeText("written by the Go demo")
	ins, err := q.InsertContactPerson(ctx, db.InsertContactPersonParams{
		CustomerID: 1, FullName: personal.Name("Pat Roundtrip"), EmailEnc: emailEnc, PhoneEnc: phoneEnc, Notes: &notes,
	})
	if err != nil {
		return res, fmt.Errorf("insert contact_person: %w", err)
	}
	res.Contact, err = q.GetContactPerson(ctx, ins.ID)
	if err != nil {
		return res, fmt.Errorf("read contact_person: %w", err)
	}
	back, err := keys.Decrypt(ctx, "email", res.Contact.EmailEnc)
	if err != nil {
		return res, err
	}
	res.EmailEqual = string(back) == email.Reveal()

	skills := `["demo"]`
	nid, err := keys.Encrypt(ctx, "national_id", []byte("FAKE-ID-0900"))
	if err != nil {
		return res, err
	}
	addr, err := keys.Encrypt(ctx, "address", []byte("3 Fictional Street, Nowhere"))
	if err != nil {
		return res, err
	}
	techIn, err := q.InsertTechnician(ctx, db.InsertTechnicianParams{
		EmployeeCode: "T-900", FullName: personal.Name("Lee Roundtrip"), HomeAddressEnc: addr,
		NationalIDEnc: nid, Skills: &skills,
	})
	if err != nil {
		return res, fmt.Errorf("insert technician (bytea domain): %w", err)
	}
	res.Technician = techIn
	res.NationalIDSame = bytes.Equal(techIn.NationalIDEnc, nid)
	return res, nil
}

func (r RoundTripResult) Text() string {
	return fmt.Sprintf("contact_person read back as %T fields: FullName=%T EmailEnc=%T\n"+
		"  printed with %%v: %v\n"+
		"  email encrypted, stored, read and decrypted to the same value: %v\n"+
		"technician bytea domain column: type %T, bytes survived: %v\n"+
		"(the transaction is rolled back, the sample data is unchanged)\n",
		r.Contact, r.Contact.FullName, r.Contact.EmailEnc, r.Contact.FullName, r.EmailEqual,
		r.Technician.NationalIDEnc, r.NationalIDSame)
}

// ---------- 3. logging, masked by the marks ----------

// Masker knows which table.column pairs are personal. It is built from the catalogue and nothing else.
type Masker map[string]bool

func NewMasker(inv []InventoryRow) Masker {
	m := Masker{}
	for _, r := range inv {
		m[r.Table+"."+r.Column] = true
	}
	return m
}

func (m Masker) Row(table string, row map[string]any) map[string]any {
	out := make(map[string]any, len(row))
	for k, v := range row {
		if m[table+"."+k] && v != nil {
			out[k] = "***"
		} else {
			out[k] = v
		}
	}
	return out
}

// MaskedLogging returns the log lines it wrote, so the caller can show them.
func MaskedLogging(ctx context.Context, pool *pgxpool.Pool) (string, error) {
	inv, err := Inventory(ctx, pool)
	if err != nil {
		return "", err
	}
	masker := NewMasker(inv)

	rows, err := pool.Query(ctx, "SELECT * FROM contact_person ORDER BY id LIMIT 1")
	if err != nil {
		return "", err
	}
	raw, err := pgx.CollectOneRow(rows, pgx.RowToMap)
	if err != nil {
		return "", err
	}

	var buf bytes.Buffer
	opts := &slog.HandlerOptions{ReplaceAttr: func(g []string, a slog.Attr) slog.Attr {
		if a.Key == slog.TimeKey && len(g) == 0 {
			return slog.Attr{}
		}
		return a
	}}
	text := slog.New(slog.NewTextHandler(&buf, opts))
	jsonl := slog.New(slog.NewJSONHandler(&buf, opts))

	buf.WriteString("-- A. catalogue-driven mask: the log code names no column, the marks decide\n")
	jsonl.Info("contact_person row", "row", masker.Row("contact_person", raw))

	buf.WriteString("-- B. typed values from the generated code: the Go type masks itself\n")
	one, err := db.New(pool).GetContactPerson(ctx, raw["id"].(int64))
	if err != nil {
		return "", err
	}
	text.Info("typed attrs", "full_name", one.FullName, "email", one.EmailEnc, "customer_id", one.CustomerID)
	jsonl.Info("typed attrs", "full_name", one.FullName, "email", one.EmailEnc, "customer_id", one.CustomerID)

	buf.WriteString("-- C. whole struct, text handler (fmt calls String() on the fields)\n")
	text.Info("whole struct", "row", one)

	buf.WriteString("-- D. whole struct, JSON handler: KNOWN LIMIT, encoding/json ignores String() and LogValue()\n")
	jsonl.Info("whole struct", "row", one)
	return buf.String(), nil
}

// ---------- 4a. second hook: everything we hold about one person ----------

type Statement struct {
	SQL   string
	Args  []any
	Rows  []map[string]any
	Table string
}

// PersonReport finds the personal columns of rootTable and of every table that has a foreign key to it,
// all from the catalogue, builds one SELECT per table, prints and runs them.
func PersonReport(ctx context.Context, q Querier, rootTable string, id int64) ([]Statement, error) {
	inv, err := Inventory(ctx, q)
	if err != nil {
		return nil, err
	}
	cols := map[string][]string{}
	for _, r := range inv {
		cols[r.Table] = append(cols[r.Table], r.Column)
	}
	type target struct{ table, where string }
	targets := []target{{rootTable, "id"}}
	rows, err := q.Query(ctx, `
		SELECT c.relname::text, a.attname::text
		FROM pg_constraint k
		JOIN pg_class c ON c.oid = k.conrelid
		JOIN pg_class r ON r.oid = k.confrelid AND r.relname = $1
		JOIN pg_namespace n ON n.oid = c.relnamespace AND n.nspname = 'field_service'
		JOIN pg_attribute a ON a.attrelid = k.conrelid AND a.attnum = k.conkey[1]
		WHERE k.contype = 'f' ORDER BY 1`, rootTable)
	if err != nil {
		return nil, err
	}
	for rows.Next() {
		var t, c string
		if err := rows.Scan(&t, &c); err != nil {
			return nil, err
		}
		targets = append(targets, target{t, c})
	}
	rows.Close()

	var out []Statement
	for _, t := range targets {
		if len(cols[t.table]) == 0 {
			continue
		}
		quoted := make([]string, len(cols[t.table]))
		for i, c := range cols[t.table] {
			quoted[i] = pgx.Identifier{c}.Sanitize()
		}
		st := Statement{Table: t.table, Args: []any{id},
			SQL: fmt.Sprintf("SELECT id, %s FROM %s WHERE %s = $1", strings.Join(quoted, ", "),
				pgx.Identifier{t.table}.Sanitize(), pgx.Identifier{t.where}.Sanitize())}
		r, err := q.Query(ctx, st.SQL, st.Args...)
		if err != nil {
			return nil, fmt.Errorf("%s: %w", st.SQL, err)
		}
		st.Rows, err = pgx.CollectRows(r, pgx.RowToMap)
		if err != nil {
			return nil, err
		}
		out = append(out, st)
	}
	return out, nil
}

func PersonReportText(rootTable string, id int64, sts []Statement) string {
	var b strings.Builder
	fmt.Fprintf(&b, "everything we hold about %s id=%d (statements are generated from the catalogue)\n", rootTable, id)
	for _, s := range sts {
		fmt.Fprintf(&b, "  %s   -- $1=%d\n    -> %d row(s)\n", s.SQL, id, len(s.Rows))
	}
	return b.String()
}

// ---------- 4b. second hook: columns due for deletion ----------

type Due struct {
	Table, Column, Subject, Retention string
	Interval                          string
	CountSQL, EraseSQL                string
	Count                             int64
}

var retentionRe = regexp.MustCompile(`^(\d+)([dmy])$`)

func retentionInterval(s string) (string, error) {
	m := retentionRe.FindStringSubmatch(s)
	if m == nil {
		return "", fmt.Errorf("retention %q is not <n>d, <n>m or <n>y", s)
	}
	unit := map[string]string{"d": "days", "m": "months", "y": "years"}[m[2]]
	return m[1] + " " + unit, nil
}

// DeletionDue counts, per personal column, the rows older than the retention in the column's mark.
// Convention of this schema: the age clock is the created_at column of the same table.
// It runs the count and only prints the erase statement.
func DeletionDue(ctx context.Context, q Querier) ([]Due, error) {
	inv, err := Inventory(ctx, q)
	if err != nil {
		return nil, err
	}
	var out []Due
	for _, r := range inv {
		iv, err := retentionInterval(r.Retention)
		if err != nil {
			return nil, fmt.Errorf("%s.%s: %w", r.Table, r.Column, err)
		}
		t, c := pgx.Identifier{r.Table}.Sanitize(), pgx.Identifier{r.Column}.Sanitize()
		d := Due{Table: r.Table, Column: r.Column, Subject: r.Subject, Retention: r.Retention, Interval: iv,
			CountSQL: fmt.Sprintf("SELECT count(*) FROM %s WHERE %s IS NOT NULL AND created_at < now() - interval '%s'", t, c, iv),
			EraseSQL: fmt.Sprintf("UPDATE %s SET %s = NULL WHERE created_at < now() - interval '%s'", t, c, iv)}
		if err := q.QueryRow(ctx, d.CountSQL).Scan(&d.Count); err != nil {
			return nil, fmt.Errorf("%s: %w", d.CountSQL, err)
		}
		out = append(out, d)
	}
	return out, nil
}

func DeletionDueText(ds []Due) string {
	var b strings.Builder
	for _, d := range ds {
		if d.Count == 0 {
			continue
		}
		fmt.Fprintf(&b, "%d row(s) past retention %s: %s.%s\n    count: %s\n    would run: %s\n",
			d.Count, d.Retention, d.Table, d.Column, d.CountSQL, d.EraseSQL)
	}
	if b.Len() == 0 {
		return "nothing is past its retention\n"
	}
	b.WriteString("(only the counts were executed; nothing is erased)\n")
	return b.String()
}

// ---------- 5. the unmarked-column check ----------

type CheckResult struct {
	Offenders []string
}

func (c CheckResult) OK() bool { return len(c.Offenders) == 0 }

func (c CheckResult) Text() string {
	if c.OK() {
		return "CHECK OK: every text, bytea and json column carries a mark.\n"
	}
	return "CHECK FAILED. Columns without a decision:\n  " + strings.Join(c.Offenders, "\n  ") + "\n"
}

// RunCheck runs the same SQL file and allow-list as scripts/check.sh. dbDir holds the check folder.
func RunCheck(ctx context.Context, q Querier, dbDir string) (CheckResult, error) {
	sqlText, err := os.ReadFile(filepath.Join(dbDir, "check", "unmarked.sql"))
	if err != nil {
		return CheckResult{}, err
	}
	list, err := os.ReadFile(filepath.Join(dbDir, "check", "allowlist.txt"))
	if err != nil {
		return CheckResult{}, err
	}
	var allow []string
	for _, line := range strings.Split(string(list), "\n") {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		allow = append(allow, strings.TrimSpace(strings.SplitN(line, "|", 2)[0]))
	}
	stmt := strings.ReplaceAll(string(sqlText), ":'allow'", "$1")
	stmt = strings.TrimRight(strings.TrimSpace(stmt), ";")
	rows, err := q.Query(ctx, stmt, strings.Join(allow, ","))
	if err != nil {
		return CheckResult{}, err
	}
	defer rows.Close()
	var res CheckResult
	for rows.Next() {
		var col, problem string
		if err := rows.Scan(&col, &problem); err != nil {
			return res, err
		}
		res.Offenders = append(res.Offenders, col+" : "+problem)
	}
	return res, rows.Err()
}

// CheckAfterDemoMigration applies db/demo/unmarked_column.sql in a transaction as the migration role,
// runs the check, and rolls the transaction back.
func CheckAfterDemoMigration(ctx context.Context, migratorURL, dbDir string) (CheckResult, error) {
	conn, err := pgx.Connect(ctx, migratorURL)
	if err != nil {
		return CheckResult{}, err
	}
	defer conn.Close(ctx)
	tx, err := conn.Begin(ctx)
	if err != nil {
		return CheckResult{}, err
	}
	defer tx.Rollback(ctx)
	ddl, err := os.ReadFile(filepath.Join(dbDir, "demo", "unmarked_column.sql"))
	if err != nil {
		return CheckResult{}, err
	}
	if _, err := tx.Exec(ctx, string(ddl)); err != nil {
		return CheckResult{}, err
	}
	return RunCheck(ctx, tx, dbDir)
}
