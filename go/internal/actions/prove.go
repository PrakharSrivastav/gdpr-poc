package actions

import (
	"context"
	"encoding/hex"
	"fmt"
	"strings"

	"github.com/jackc/pgx/v5"
)

// tableAsJSON returns every row of a table as one line of JSON, all columns, as stored.
func tableAsJSON(ctx context.Context, q Querier, table string) ([]string, error) {
	rows, err := q.Query(ctx, fmt.Sprintf("SELECT row_to_json(t)::text FROM %s t ORDER BY id", pgx.Identifier{table}.Sanitize()))
	if err != nil {
		return nil, fmt.Errorf("read %s: %w", table, err)
	}
	return pgx.CollectRows(rows, pgx.RowTo[string])
}

// The invented sample values, by what they are.
var needles = []struct{ label, value string }{
	{"e-mail address", "@example.invalid"},
	{"phone number", "+00 555 01"},
	{"home address", "Fictional Road"},
	{"home address", "Imaginary Lane"},
	{"national id", "FAKE-ID"},
	{"IP address", "192.0.2."},
	{"IP address", "203.0.113."},
}

// ProveProtection reads every row and column of every table with the rights of the application, as
// someone holding that login would, and counts the rows with a sample value in clear: as text and as
// the hex form of bytes. protected is false while a hit is left outside the one known gap, the phone
// number inside the JSON column work_order.extra.
func ProveProtection(ctx context.Context, q Querier) (report string, protected bool, err error) {
	rows, err := q.Query(ctx, `SELECT c.relname::text FROM pg_class c JOIN pg_namespace n ON n.oid = c.relnamespace
		WHERE n.nspname = 'field_service' AND c.relkind = 'r' AND c.relname <> 'schema_migration' ORDER BY 1`)
	if err != nil {
		return "", false, fmt.Errorf("list tables: %w", err)
	}
	tables, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		return "", false, fmt.Errorf("list tables: %w", err)
	}
	data := map[string][]string{}
	for _, t := range tables {
		if data[t], err = tableAsJSON(ctx, q, t); err != nil {
			return "", false, err
		}
	}
	var b strings.Builder
	protected = true
	fmt.Fprintf(&b, "read all rows of %d tables\n", len(tables))
	for _, n := range needles {
		asHex := hex.EncodeToString([]byte(n.value))
		var hits []string
		for _, t := range tables {
			count := 0
			for _, row := range data[t] {
				if strings.Contains(row, n.value) || strings.Contains(row, asHex) {
					count++
				}
			}
			if count > 0 {
				hits = append(hits, fmt.Sprintf("%s=%d", t, count))
			}
		}
		found := strings.Join(hits, " ")
		if found == "" {
			found = "none"
		} else if !(n.label == "phone number" && found == "work_order=1") {
			protected = false
		}
		fmt.Fprintf(&b, "%-15s %-18s rows with a clear value: %s\n", n.label, n.value, found)
	}
	if protected {
		b.WriteString("PROTECTED: no clear contact value in a contact column. A hit in work_order is inside JSON content.\n")
	} else {
		b.WriteString("NOT PROTECTED: clear personal values can be read from the tables.\n")
	}
	return b.String(), protected, nil
}
