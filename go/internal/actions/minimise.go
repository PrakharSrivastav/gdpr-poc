package actions

import (
	"context"
	"fmt"
	"strings"

	"github.com/jackc/pgx/v5/pgxpool"
)

// Minimise is the cleanup job for the first gap. It reports what it is about to remove, drops the two
// copy columns and rewrites the table.
func Minimise(ctx context.Context, pool *pgxpool.Pool, migratorURL, dbDir string) (string, error) {
	done, err := Minimised(ctx, pool)
	if err != nil {
		return "", err
	}
	if done {
		return "already done: " + minimiseVersion + " is applied, nothing to do\n", nil
	}
	var emails, same, ips int
	err = pool.QueryRow(ctx, `SELECT count(w.created_by_email),
		count(*) FILTER (WHERE w.created_by_email::text = u.email::text),
		count(w.created_by_ip)
		FROM work_order w JOIN app_user u ON u.id = w.created_by`).Scan(&emails, &same, &ips)
	if err != nil {
		return "", fmt.Errorf("count the copies: %w", err)
	}
	var log strings.Builder
	fmt.Fprintf(&log, "copies of a user's e-mail on work orders: %d, of which %d equal the e-mail on the user's own record\n", emails, same)
	fmt.Fprintf(&log, "IP addresses on work orders: %d (no feature of this app reads them)\n", ips)
	err = applyContract(ctx, migratorURL, dbDir, minimiseVersion, &log, "work_order")
	return log.String(), err
}

// AboutTheUser shows what the system stores about its signed-in users: the columns, taken from the
// marks, and the work orders with every column, as the table holds them.
func AboutTheUser(ctx context.Context, q Querier) (string, error) {
	inv, err := Inventory(ctx, q)
	if err != nil {
		return "", err
	}
	var b strings.Builder
	b.WriteString("columns marked subject=user:\n")
	n := 0
	for _, r := range inv {
		if r.Subject == "user" {
			n++
			fmt.Fprintf(&b, "  %-30s %s\n", r.Table+"."+r.Column, r.Kind)
		}
	}
	fmt.Fprintf(&b, "%d columns\n\nwork_order rows:\n", n)
	rows, err := tableAsJSON(ctx, q, "work_order")
	if err != nil {
		return "", err
	}
	for _, row := range rows {
		b.WriteString("  " + row + "\n")
	}
	return b.String(), nil
}
