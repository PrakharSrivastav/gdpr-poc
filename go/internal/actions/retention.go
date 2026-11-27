package actions

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"reflect"
	"slices"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
)

// actorRetention names the job in the trail, so a deletion or a strip shows as what it is.
const actorRetention = "job:retention"

// StripPlaceholder fills a personal field that may not be empty (NOT NULL) when a row is stripped.
const StripPlaceholder = "[removed]"

// cutoff is the moment a start event must be older than: $1 is the demo's "as of" date (empty: now), $2 the period.
const cutoff = "coalesce($1::text::date::timestamptz, now()) - $2::interval"

type RetentionRule struct {
	Table       string `json:"table"`
	StartColumn string `json:"startColumn"`
	Period      string `json:"period"`
	Ending      string `json:"ending"`
	Reason      string `json:"reason"`
}

// RetentionRules reads the rules as stored.
func RetentionRules(ctx context.Context, q querier) ([]RetentionRule, error) {
	rows, err := q.Query(ctx, "SELECT table_name, start_column, period::text, ending, reason FROM retention_rule ORDER BY table_name")
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowToStructByPos[RetentionRule])
}

type KeptElsewhere struct {
	Table string `json:"table"`
	How   string `json:"how"`
}

// RetentionGaps lists the tables that hold marked fields and have no rule. A table whose comment says
// retention=<how> is kept by another job and is listed apart: the job does not call that "no decision".
func RetentionGaps(ctx context.Context, q querier) (noDecision []string, kept []KeptElsewhere, err error) {
	rows, err := q.Query(ctx, `SELECT i.table_name, substring(obj_description(to_regclass(quote_ident(i.table_name)), 'pg_class') from 'retention=([^;]+)')
	  FROM (SELECT DISTINCT table_name FROM personal_data_inventory) i
	  WHERE NOT EXISTS (SELECT 1 FROM retention_rule r WHERE r.table_name = i.table_name) ORDER BY 1`)
	if err != nil {
		return nil, nil, err
	}
	defer rows.Close()
	noDecision, kept = []string{}, []KeptElsewhere{}
	for rows.Next() {
		var table string
		var how *string
		if err := rows.Scan(&table, &how); err != nil {
			return nil, nil, err
		}
		if how != nil {
			kept = append(kept, KeptElsewhere{table, *how})
		} else {
			noDecision = append(noDecision, table)
		}
	}
	return noDecision, kept, rows.Err()
}

const (
	shownValue = "a value"
	shownEmpty = "empty"
)

// shown is what a report may say of a marked field: whether it holds a value, never the value. The placeholder of
// a stripped NOT NULL field is not personal and shows as it is.
func shown(v any) any {
	switch x := v.(type) {
	case nil:
		return shownEmpty
	case string:
		if x == "" {
			return shownEmpty
		}
		if x == StripPlaceholder {
			return x
		}
	case map[string]any:
		if len(x) == 0 {
			return shownEmpty
		}
	}
	return shownValue
}

// RetentionSample is one stripped row before and after the statement. A marked field shows only whether it holds a
// value; the other fields show as the database returns them.
type RetentionSample struct {
	RowID  int64          `json:"rowId"`
	Before map[string]any `json:"before"`
	After  map[string]any `json:"after"`
}

type RetentionTable struct {
	RetentionRule
	Due          int              `json:"due"`          // rows whose start event is older than the period
	Deleted      int              `json:"deleted"`      // dry run: would be deleted
	Stripped     int              `json:"stripped"`     // dry run: would be stripped
	HeldBack     int              `json:"heldBack"`     // due, but another table still points at the row
	HeldBy       []string         `json:"heldBy"`       // table (column) of each pointer that points at a due row
	AlreadyEmpty int              `json:"alreadyEmpty"` // due rows whose marked fields are all empty: stripped before, or never held a value
	Fields       []string         `json:"fields"`       // the personal fields a strip empties, from the marks
	Statement    string           `json:"statement"`    // the statement as it ran
	Parameters   string           `json:"parameters"`   // the values of its parameters
	Sample       *RetentionSample `json:"sample"`
}

type RetentionReport struct {
	AsOf          string           `json:"asOf"` // empty: now(). A demo aid so that more rows fall due.
	Applied       bool             `json:"applied"`
	Tables        []RetentionTable `json:"tables"`
	NoDecision    []string         `json:"noDecision"`
	KeptElsewhere []KeptElsewhere  `json:"keptElsewhere"`
	Error         string           `json:"error,omitempty"` // the run stopped at this table; the tables listed are finished
}

// Changed is the number of rows the run deleted or stripped (or would, in a dry run).
func (r RetentionReport) Changed() int {
	n := 0
	for _, t := range r.Tables {
		n += t.Deleted + t.Stripped
	}
	return n
}

// Retention applies the rules as the migration role. Each table is one transaction with the actor job:retention,
// and each table is one statement in it: fine for this demo, a large table needs batches (see TODO.md).
// A dry run does the work and rolls it back, so it takes the same locks and the same time as a real run, and its
// counts are the real ones. When a table fails, the tables before it are already committed (apply): the report so
// far comes back with the error.
func Retention(ctx context.Context, migURL, asOf string, apply bool) (RetentionReport, error) {
	rep := RetentionReport{AsOf: asOf, Applied: apply, Tables: []RetentionTable{}}
	if asOf != "" {
		if _, err := time.Parse(time.DateOnly, asOf); err != nil {
			return rep, fmt.Errorf("%w: the as-of date must look like 2030-01-31", ErrRefused)
		}
	}
	conn, err := pgx.Connect(ctx, migURL)
	if err != nil {
		return rep, err
	}
	defer conn.Close(ctx)
	rules, err := RetentionRules(ctx, conn)
	if err != nil {
		return rep, err
	}
	for _, rule := range rules {
		t, err := retainOne(ctx, conn, rule, asOf, apply)
		if err != nil {
			err = fmt.Errorf("%s: %w", rule.Table, err)
			rep.Error = err.Error()
			return rep, err
		}
		rep.Tables = append(rep.Tables, t)
	}
	rep.NoDecision, rep.KeptElsewhere, err = RetentionGaps(ctx, conn)
	return rep, err
}

func retainOne(ctx context.Context, conn *pgx.Conn, rule RetentionRule, asOf string, apply bool) (RetentionTable, error) {
	tx, err := conn.Begin(ctx)
	if err != nil {
		return RetentionTable{}, err
	}
	defer tx.Rollback(ctx)
	// A change that waits behind a long query makes every later query wait too: give up instead.
	if _, err := tx.Exec(ctx, "SET LOCAL lock_timeout = '2s'"); err != nil {
		return RetentionTable{}, err
	}
	if err := setActor(ctx, tx, actorRetention); err != nil {
		return RetentionTable{}, err
	}
	t, err := retain(ctx, tx, rule, asOf, 0)
	if err != nil {
		return t, err
	}
	if !apply {
		return t, nil
	}
	return t, tx.Commit(ctx)
}

type pointer struct {
	table      string
	cols, refs []string
}

// pointers are the foreign keys that point at the table, from the catalogue.
func pointers(ctx context.Context, tx pgx.Tx, table string) ([]pointer, error) {
	rows, err := tx.Query(ctx, `SELECT cl.relname::text, array_agg(fa.attname::text ORDER BY u.n), array_agg(pa.attname::text ORDER BY u.n)
	  FROM pg_constraint c
	  JOIN pg_class cl ON cl.oid = c.conrelid
	  CROSS JOIN LATERAL generate_subscripts(c.conkey, 1) AS u(n)
	  JOIN pg_attribute fa ON fa.attrelid = c.conrelid AND fa.attnum = c.conkey[u.n]
	  JOIN pg_attribute pa ON pa.attrelid = c.confrelid AND pa.attnum = c.confkey[u.n]
	  WHERE c.contype = 'f' AND c.confrelid = to_regclass($1)
	  GROUP BY c.oid, cl.relname ORDER BY 1`, pgx.Identifier{table}.Sanitize())
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, func(r pgx.CollectableRow) (pointer, error) {
		var p pointer
		return p, r.Scan(&p.table, &p.cols, &p.refs)
	})
}

// stripFields reads the fields to empty from the marks: every marked field except the who-did-it ones. Those
// are ids of the users who acted, not data about the person the record is about, so they stay.
// A NOT NULL field gets a fixed placeholder: StripPlaceholder for text, an empty object for JSON.
// A field the statement cannot set (generated, part of a key) or whose type carries a rule a placeholder could
// break (NOT NULL) refuses the strip of the whole table, before any change.
func stripFields(ctx context.Context, tx pgx.Tx, table string) (names, assign, empty []string, err error) {
	rows, err := tx.Query(ctx, `SELECT i.column_name, a.attnotnull OR ty.notnull, ty.base, ty.ruled, a.attgenerated <> '',
	    EXISTS (SELECT 1 FROM pg_index x WHERE x.indrelid = a.attrelid AND x.indisunique AND a.attnum = ANY (x.indkey::int2[]))
	  FROM personal_data_inventory i
	  JOIN pg_attribute a ON a.attrelid = to_regclass(quote_ident(i.table_name)) AND a.attname = i.column_name
	  CROSS JOIN LATERAL (
	    WITH RECURSIVE d AS (
	      SELECT t.oid, t.typname, t.typtype, t.typbasetype, t.typnotnull FROM pg_type t WHERE t.oid = a.atttypid
	      UNION ALL
	      SELECT p.oid, p.typname, p.typtype, p.typbasetype, p.typnotnull FROM pg_type p JOIN d ON d.typtype = 'd' AND p.oid = d.typbasetype)
	    SELECT (SELECT typname FROM d WHERE typtype <> 'd')::text AS base,
	           coalesce((SELECT bool_or(typnotnull) FROM d WHERE typtype = 'd'), false) AS notnull,
	           EXISTS (SELECT 1 FROM pg_constraint c JOIN d ON c.contypid = d.oid WHERE c.contype = 'c') AS ruled) ty
	  WHERE i.table_name = $1 AND i.kind <> 'personal_actor' ORDER BY a.attnum`, table)
	if err != nil {
		return nil, nil, nil, err
	}
	type field struct {
		name, base                     string
		notNull, ruled, generated, key bool
	}
	fields, err := pgx.CollectRows(rows, func(r pgx.CollectableRow) (field, error) {
		var f field
		return f, r.Scan(&f.name, &f.notNull, &f.base, &f.ruled, &f.generated, &f.key)
	})
	if err != nil {
		return nil, nil, nil, err
	}
	for _, f := range fields {
		why := ""
		switch {
		case f.generated:
			why = "a generated column"
		case f.key:
			why = "part of a key"
		case f.notNull && f.ruled:
			why = "NOT NULL and its type carries a rule that a placeholder could break"
		}
		if why != "" {
			return nil, nil, nil, fmt.Errorf("the strip of %s is refused before any change: the marked field %s is %s", table, f.name, why)
		}
		col, value := pgx.Identifier{f.name}.Sanitize(), "NULL"
		if f.notNull {
			switch f.base {
			case "text":
				value = "'" + StripPlaceholder + "'"
			case "jsonb":
				value = "'{}'"
			default:
				return nil, nil, nil, fmt.Errorf("the strip of %s is refused before any change: the marked field %s is NOT NULL and has no placeholder for its type %s", table, f.name, f.base)
			}
		}
		names = append(names, f.name)
		assign = append(assign, col+" = "+value)
		if value == "NULL" {
			empty = append(empty, col+" IS NOT NULL")
		} else {
			empty = append(empty, col+" IS DISTINCT FROM "+value)
		}
	}
	if len(names) == 0 {
		return nil, nil, nil, errors.New("no personal field to strip")
	}
	return names, assign, empty, nil
}

// guardRule re-asks the catalogue what the rule trigger asked when the rule was written: a mark may be gone since.
func guardRule(ctx context.Context, tx pgx.Tx, table string) (marked []string, err error) {
	var kept *string
	if err := tx.QueryRow(ctx, `SELECT substring(obj_description(to_regclass(quote_ident($1)), 'pg_class') from 'retention=([^;]+)')`, table).Scan(&kept); err != nil {
		return nil, err
	}
	if kept != nil {
		return nil, fmt.Errorf("the period of %s is kept by another job (%s): nothing is changed", table, *kept)
	}
	rows, err := tx.Query(ctx, "SELECT column_name, kind FROM personal_data_inventory WHERE table_name = $1", table)
	if err != nil {
		return nil, err
	}
	all, err := pgx.CollectRows(rows, func(r pgx.CollectableRow) ([2]string, error) {
		var c [2]string
		return c, r.Scan(&c[0], &c[1])
	})
	if err != nil {
		return nil, err
	}
	personal := false
	for _, c := range all {
		marked = append(marked, c[0])
		personal = personal || c[1] != "personal_actor"
	}
	if !personal {
		return nil, fmt.Errorf("%s has no marked field for the person the record is about: nothing is changed", table)
	}
	return marked, nil
}

// rowJSON reads one row as JSON; a marked field is reduced by shown to whether it holds a value.
func rowJSON(ctx context.Context, tx pgx.Tx, marked []string, query string, args ...any) (map[string]any, error) {
	var raw []byte
	if err := tx.QueryRow(ctx, query, args...).Scan(&raw); err != nil {
		return nil, err
	}
	var m map[string]any
	if err := json.Unmarshal(raw, &m); err != nil {
		return nil, err
	}
	for _, c := range marked {
		if v, ok := m[c]; ok {
			m[c] = shown(v)
		}
	}
	return m, nil
}

// retain runs the rule inside the caller's transaction. With stripID set (the demo check) the sample is that
// row; otherwise it is the first row the strip changes.
func retain(ctx context.Context, tx pgx.Tx, rule RetentionRule, asOf string, stripID int64) (RetentionTable, error) {
	res := RetentionTable{RetentionRule: rule, HeldBy: []string{}, Fields: []string{}}
	marked, err := guardRule(ctx, tx, rule.Table)
	if err != nil {
		return res, err
	}
	tbl, start := pgx.Identifier{rule.Table}.Sanitize(), pgx.Identifier{rule.StartColumn}.Sanitize()
	due := "t." + start + " < " + cutoff
	args := []any{nullable(asOf), rule.Period}
	res.Parameters = fmt.Sprintf("$1 = %q (empty means now), $2 = %q", asOf, rule.Period)
	if err := tx.QueryRow(ctx, fmt.Sprintf("SELECT count(*)::int FROM %s t WHERE %s", tbl, due), args...).Scan(&res.Due); err != nil {
		return res, err
	}

	switch rule.Ending {
	case "delete":
		ps, err := pointers(ctx, tx, rule.Table)
		if err != nil {
			return res, err
		}
		pointed := make([]string, 0, len(ps))
		for _, p := range ps {
			var on []string
			for i := range p.cols {
				on = append(on, "r."+pgx.Identifier{p.cols[i]}.Sanitize()+" = t."+pgx.Identifier{p.refs[i]}.Sanitize())
			}
			exists := fmt.Sprintf("EXISTS (SELECT 1 FROM %s r WHERE %s)", pgx.Identifier{p.table}.Sanitize(), strings.Join(on, " AND "))
			pointed = append(pointed, exists)
			var n int
			if err := tx.QueryRow(ctx, fmt.Sprintf("SELECT count(*)::int FROM %s t WHERE %s AND %s", tbl, due, exists), args...).Scan(&n); err != nil {
				return res, err
			}
			if n > 0 {
				res.HeldBy = append(res.HeldBy, p.table+" ("+strings.Join(p.cols, ", ")+")")
			}
		}
		anyPointer := "false"
		if len(pointed) > 0 {
			anyPointer = strings.Join(pointed, " OR ")
		}
		// A row that another table still points at is held back, whatever the foreign key would do on delete:
		// the job never cascades.
		if err := tx.QueryRow(ctx, fmt.Sprintf("SELECT count(*)::int FROM %s t WHERE %s AND (%s)", tbl, due, anyPointer), args...).Scan(&res.HeldBack); err != nil {
			return res, err
		}
		res.Statement = fmt.Sprintf("DELETE FROM %s t WHERE %s AND NOT (%s)", tbl, due, anyPointer)
		tag, err := tx.Exec(ctx, res.Statement, args...)
		if err != nil {
			return res, err
		}
		res.Deleted = int(tag.RowsAffected())
	case "strip":
		names, assign, empty, err := stripFields(ctx, tx, rule.Table)
		if err != nil {
			return res, err
		}
		res.Fields = names
		pk, err := pkColumn(ctx, tx, rule.Table)
		if err != nil {
			return res, err
		}
		id := pgx.Identifier{pk}.Sanitize()
		candidate := due + " AND (" + strings.Join(empty, " OR ") + ")"
		// One statement: every personal field of a row changes together, or the row does not change.
		res.Statement = fmt.Sprintf("UPDATE %s t SET %s WHERE %s", tbl, strings.Join(assign, ", "), candidate)
		var s RetentionSample
		if stripID == 0 {
			err = tx.QueryRow(ctx, fmt.Sprintf("SELECT t.%s FROM %s t WHERE %s ORDER BY 1 LIMIT 1", id, tbl, candidate), args...).Scan(&s.RowID)
			if errors.Is(err, pgx.ErrNoRows) {
				err = nil
			}
		} else {
			err = tx.QueryRow(ctx, fmt.Sprintf("SELECT t.%s FROM %s t WHERE t.%s = $1", id, tbl, id), stripID).Scan(&s.RowID)
		}
		if err != nil {
			return res, err
		}
		if s.RowID != 0 {
			if s.Before, err = rowJSON(ctx, tx, marked, fmt.Sprintf("SELECT to_jsonb(t) FROM %s t WHERE t.%s = $1", tbl, id), s.RowID); err != nil {
				return res, err
			}
		}
		tag, err := tx.Exec(ctx, res.Statement, args...)
		if err != nil {
			return res, err
		}
		res.Stripped = int(tag.RowsAffected())
		res.AlreadyEmpty = res.Due - res.Stripped
		if s.RowID != 0 {
			if s.After, err = rowJSON(ctx, tx, marked, fmt.Sprintf("SELECT to_jsonb(t) FROM %s t WHERE t.%s = $1", tbl, id), s.RowID); err != nil {
				return res, err
			}
			res.Sample = &s
		}
	default:
		return res, fmt.Errorf("the ending %q is not delete or strip", rule.Ending)
	}
	return res, nil
}

func nullable(s string) *string {
	if s == "" {
		return nil
	}
	return &s
}

// StripProof is what StripCheck shows: one overdue row before and after the strip statement. A marked field shows
// only whether it holds a value.
type StripProof struct {
	Table      string         `json:"table"`
	RowID      int64          `json:"rowId"`
	Statement  string         `json:"statement"`
	Parameters string         `json:"parameters"`
	Before     map[string]any `json:"before"`
	After      map[string]any `json:"after"`
	Emptied    []string       `json:"emptied"`
	Kept       []string       `json:"kept"`
}

// stripCheckField is the field StripCheck expects the strip to empty. It names work_order.access_notes on purpose,
// like TrailCheck names phone: the check fails when the mark of that field is gone.
const stripCheckField = "access_notes"

// StripCheck makes a work order that is past its period and strips it with the statement of the job, in a
// transaction that is rolled back, so it works in every state of the data. It names work_order on purpose: it
// fails when the rule or the marks of that table are gone. Which other fields must be empty afterwards comes from
// the catalogue.
func StripCheck(ctx context.Context, migURL string) (StripProof, error) {
	var p StripProof
	err := inRolledBackTx(ctx, migURL, func(tx pgx.Tx) error {
		if err := setActor(ctx, tx, actorRetention); err != nil {
			return err
		}
		rules, err := RetentionRules(ctx, tx)
		if err != nil {
			return err
		}
		i := slices.IndexFunc(rules, func(r RetentionRule) bool { return r.Table == "work_order" && r.Ending == "strip" })
		if i < 0 {
			return errors.New("no rule strips work_order: the check has nothing to test")
		}
		rule := rules[i]
		var contact, order int64
		if err := tx.QueryRow(ctx, `INSERT INTO contact_person (tenant_id, full_name, email, created_by)
		  VALUES (1, 'Pat Overdue', 'pat.overdue@example.invalid', 'u-1001') RETURNING id`).Scan(&contact); err != nil {
			return fmt.Errorf("insert contact_person: %w", err)
		}
		if err := tx.QueryRow(ctx, `INSERT INTO work_order (tenant_id, contact_person_id, title, status, access_notes, extra, created_by, closed_by, performed_by, closed_at)
		  VALUES (1, $1, 'Overdue check', 'closed', 'Gate code 0000', '{"floor": 9}', 'u-1001', 'u-1002', 'Jo Testperson', now() - $2::interval * 2) RETURNING id`,
			contact, rule.Period).Scan(&order); err != nil {
			return fmt.Errorf("insert work_order: %w", err)
		}
		t, err := retain(ctx, tx, rule, "", order)
		if err != nil {
			return err
		}
		if t.Sample == nil || t.Stripped == 0 {
			return errors.New("the strip changed no row")
		}
		inv, err := Inventory(ctx, tx)
		if err != nil {
			return err
		}
		isPersonal := func(col string) bool {
			return slices.ContainsFunc(inv, func(r InventoryRow) bool {
				return r.Table == rule.Table && r.Column == col && r.Kind != "personal_actor"
			})
		}
		p = StripProof{Table: rule.Table, RowID: t.Sample.RowID, Statement: t.Statement, Parameters: t.Parameters, Before: t.Sample.Before, After: t.Sample.After}
		for col, before := range t.Sample.Before {
			after := t.Sample.After[col]
			if !isPersonal(col) {
				if !reflect.DeepEqual(before, after) {
					return fmt.Errorf("%s is not a personal field and changed", col)
				}
				p.Kept = append(p.Kept, col)
				continue
			}
			if after != shownEmpty && after != StripPlaceholder {
				return fmt.Errorf("%s is a personal field and still holds a value", col)
			}
			if before == shownValue {
				p.Emptied = append(p.Emptied, col)
			}
		}
		slices.Sort(p.Emptied)
		slices.Sort(p.Kept)
		if !slices.Contains(p.Emptied, stripCheckField) {
			return fmt.Errorf("%s.%s was expected to be emptied by the strip, and it was not: its mark is gone", rule.Table, stripCheckField)
		}
		return nil
	})
	return p, err
}
