package actions

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

// DemoTenant is the customer of the demo user: a search returns only rows of the customer of whoever acts.
const DemoTenant int64 = 1

// searchLimit caps what one search returns and records: a longer list means the text is too short to find a person.
// Shortcut: the search scans the table. A large table needs an exact match or an index built for part-matching.
const searchLimit = 100

// SearchDemo is the choice of the demo: one field the team marked and one it did not. The search itself reads
// the mark from the catalogue and names neither; SearchCheck names the marked one on purpose, like TrailCheck.
var SearchDemo = []SearchChoice{
	{Table: "contact_person", Column: "full_name"},
	{Table: "work_order", Column: "title"},
}

// SearchText is a part of an invented name that is also a part of an invented work order title.
const SearchText = "lace"

// SearchPurpose is the reason the demo gives for a search.
const SearchPurpose = "support_case"

type SearchChoice struct {
	Table  string `json:"table"`
	Column string `json:"column"`
	Marked bool   `json:"marked"` // read from the catalogue at each request
}

// SearchChoices answers the demo choices with the mark the catalogue gives them now.
func SearchChoices(ctx context.Context, q querier) ([]SearchChoice, error) {
	inv, err := Inventory(ctx, q)
	if err != nil {
		return nil, err
	}
	out := slices.Clone(SearchDemo)
	for i, c := range out {
		out[i].Marked = slices.ContainsFunc(inv, func(r InventoryRow) bool { return r.Table == c.Table && r.Column == c.Column })
	}
	return out, nil
}

type SearchRow struct {
	ID    int64  `json:"id"`
	Value string `json:"value"` // the searched field of the row, so the caller can pick the person
}

// SearchEvent is the audit line a search of a marked field writes. It holds ids and a count, never the text or a value.
type SearchEvent struct {
	ID       int64           `json:"id"`
	At       time.Time       `json:"at"`
	TenantID int64           `json:"tenantId"`
	Actor    string          `json:"actor"`
	Action   string          `json:"action"`
	Table    string          `json:"table"`
	Column   string          `json:"column"`
	Purpose  string          `json:"purpose"`
	Detail   json.RawMessage `json:"detail"`
}

type SearchResult struct {
	Table  string      `json:"table"`
	Column string      `json:"column"`
	Marked bool        `json:"marked"`
	Rows   []SearchRow `json:"rows"`
	// Truncated is true when more rows matched than searchLimit: Rows and the event hold the first ones only.
	Truncated bool         `json:"truncated"`
	Event     *SearchEvent `json:"event"` // nil when the field is not marked: nothing is written
}

// Search looks for a part of a field's value among the rows of one tenant. The mark decides: a marked field
// writes exactly one audit line in the same transaction as the read, an unmarked field writes nothing. When the
// line cannot be written, no row is returned. The table and the field are checked against the catalogue and
// reach SQL only as quoted identifiers; the text and the tenant are parameters.
func Search(ctx context.Context, pool *pgxpool.Pool, tenant int64, actor, table, column, text, purpose string) (SearchResult, error) {
	tx, err := pool.Begin(ctx)
	if err != nil {
		return SearchResult{}, err
	}
	defer tx.Rollback(ctx)
	res, err := searchIn(ctx, tx, tenant, actor, table, column, text, purpose)
	if err != nil {
		return SearchResult{}, err
	}
	if err := tx.Commit(ctx); err != nil {
		return SearchResult{}, fmt.Errorf("the search was not committed, so nothing is returned: %w", err)
	}
	return res, nil
}

func searchIn(ctx context.Context, tx pgx.Tx, tenant int64, actor, table, column, text, purpose string) (SearchResult, error) {
	res := SearchResult{Table: table, Column: column, Rows: []SearchRow{}}
	if !slices.Contains(Purposes, purpose) {
		return res, fmt.Errorf("%w: the purpose %q is not on the list (%s)", ErrRefused, purpose, strings.Join(Purposes, ", "))
	}
	if text = strings.TrimSpace(text); text == "" || utf8.RuneCountInString(text) > 100 {
		return res, fmt.Errorf("%w: the search text must have 1 to 100 characters", ErrRefused)
	}
	// The field must exist in this schema, in a table with a tenant_id to limit the search to; the kind is the mark.
	var kind *string
	err := tx.QueryRow(ctx, `SELECT (SELECT i.kind FROM personal_data_inventory i
	      WHERE i.table_name = c.relname::text AND i.column_name = a.attname::text)
	  FROM pg_attribute a
	  JOIN pg_class c ON c.oid = a.attrelid AND c.relkind IN ('r', 'p') AND NOT c.relispartition
	  JOIN pg_namespace n ON n.oid = c.relnamespace AND n.nspname = current_schema()
	  WHERE c.relname::text = $1 AND a.attname::text = $2 AND a.attnum > 0 AND NOT a.attisdropped
	    AND EXISTS (SELECT 1 FROM pg_attribute t WHERE t.attrelid = c.oid AND t.attname = 'tenant_id' AND NOT t.attisdropped)`,
		table, column).Scan(&kind)
	if errors.Is(err, pgx.ErrNoRows) {
		return res, fmt.Errorf("%w: %s.%s is not a field of a table with a tenant_id", ErrRefused, table, column)
	}
	if err != nil {
		return res, err
	}
	res.Marked = kind != nil
	if kind != nil && *kind == EncryptedKind {
		return res, fmt.Errorf("%w: %s.%s is encrypted: a part of a ciphertext finds nothing", ErrRefused, table, column)
	}
	pk, err := pkColumn(ctx, tx, table)
	if err != nil {
		return res, err
	}
	tbl, col, id := pgx.Identifier{table}.Sanitize(), pgx.Identifier{column}.Sanitize(), pgx.Identifier{pk}.Sanitize()
	rows, err := tx.Query(ctx, fmt.Sprintf("SELECT %[1]s, %[2]s::text FROM %[3]s WHERE tenant_id = $1 AND position(lower($2) in lower(%[2]s::text)) > 0 ORDER BY 1 LIMIT %[4]d",
		id, col, tbl, searchLimit+1), tenant, text)
	if err != nil {
		return res, err
	}
	if res.Rows, err = pgx.CollectRows(rows, pgx.RowToStructByPos[SearchRow]); err != nil {
		return res, err
	}
	if res.Truncated = len(res.Rows) > searchLimit; res.Truncated {
		res.Rows = res.Rows[:searchLimit]
	}
	if !res.Marked {
		return res, nil
	}
	ids := make([]int64, len(res.Rows))
	for i, r := range res.Rows {
		ids[i] = r.ID
	}
	detail, err := json.Marshal(map[string]any{"records": ids, "count": len(ids), "truncated": res.Truncated})
	if err != nil {
		return res, err
	}
	var e SearchEvent
	err = tx.QueryRow(ctx, `INSERT INTO audit_log (tenant_id, actor, action, table_name, column_name, purpose, detail)
	  VALUES ($1, $2::text, 'search', $3, $4, $5, $6::jsonb)
	  RETURNING id, at, tenant_id, actor::text, action, table_name, column_name, purpose, detail`,
		tenant, actor, table, column, purpose, string(detail)).
		Scan(&e.ID, &e.At, &e.TenantID, &e.Actor, &e.Action, &e.Table, &e.Column, &e.Purpose, &e.Detail)
	if err != nil {
		return SearchResult{Table: table, Column: column, Marked: true, Rows: []SearchRow{}}, fmt.Errorf("the audit line was not written, so nothing is returned: %w", err)
	}
	res.Event = &e
	return res, nil
}

type SearchProof struct {
	Marked          SearchResult
	Unmarked        SearchResult
	OtherTenantRows int
}

// SearchCheck runs the demo searches in a transaction that is rolled back. It names contact_person.full_name on
// purpose: it knows that a name is personal, so it fails when that mark is gone.
func SearchCheck(ctx context.Context, pool *pgxpool.Pool) (SearchProof, error) {
	var p SearchProof
	tx, err := pool.Begin(ctx)
	if err != nil {
		return p, err
	}
	defer tx.Rollback(ctx)
	count := func() (n int, err error) {
		err = tx.QueryRow(ctx, "SELECT count(*)::int FROM audit_log WHERE action = 'search'").Scan(&n)
		return
	}
	before, err := count()
	if err != nil {
		return p, err
	}
	m, u := SearchDemo[0], SearchDemo[1]
	if p.Marked, err = searchIn(ctx, tx, DemoTenant, DemoUser, m.Table, m.Column, SearchText, SearchPurpose); err != nil {
		return p, err
	}
	afterMarked, err := count()
	if err != nil {
		return p, err
	}
	if afterMarked != before+1 || p.Marked.Event == nil {
		return p, fmt.Errorf("a search of %s.%s wrote %d lines, not one: is the mark gone?", m.Table, m.Column, afterMarked-before)
	}
	if len(p.Marked.Rows) == 0 {
		return p, errors.New("the marked search found no row to prove it on")
	}
	e := p.Marked.Event
	line := strings.ToLower(string(e.Detail) + e.Table + e.Column + e.Actor + e.Purpose)
	if strings.Contains(line, SearchText) {
		return p, errors.New("the audit line holds the search text")
	}
	for _, r := range p.Marked.Rows {
		if strings.Contains(line, strings.ToLower(r.Value)) {
			return p, errors.New("the audit line holds a returned value")
		}
	}
	if p.Unmarked, err = searchIn(ctx, tx, DemoTenant, DemoUser, u.Table, u.Column, SearchText, SearchPurpose); err != nil {
		return p, err
	}
	afterUnmarked, err := count()
	if err != nil {
		return p, err
	}
	if afterUnmarked != afterMarked || p.Unmarked.Event != nil {
		return p, fmt.Errorf("a search of %s.%s wrote a line although the field is not marked", u.Table, u.Column)
	}
	// The same one-letter text for the other customer finds other rows: a search never crosses the customer.
	mine, err := searchIn(ctx, tx, DemoTenant, DemoUser, m.Table, m.Column, "a", SearchPurpose)
	if err != nil {
		return p, err
	}
	other, err := searchIn(ctx, tx, DemoTenant+1, DemoUser, m.Table, m.Column, "a", SearchPurpose)
	if err != nil {
		return p, err
	}
	for _, o := range other.Rows {
		if slices.ContainsFunc(mine.Rows, func(r SearchRow) bool { return r.ID == o.ID }) {
			return p, errors.New("a search of one customer returned a row of another")
		}
	}
	p.OtherTenantRows = len(other.Rows)
	return p, nil
}
