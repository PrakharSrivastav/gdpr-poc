// Command demo runs every action once and prints what it found. It exits 0 only when all of it behaved as expected.
package main

import (
	"context"
	"fmt"
	"os"
	"strings"

	"github.com/jackc/pgx/v5/pgxpool"

	"gdprpoc/internal/actions"
)

func heading(s string) { fmt.Printf("\n===== %s =====\n", s) }

func main() {
	if err := run(); err != nil {
		fmt.Fprintln(os.Stderr, "FAILED:", err)
		os.Exit(1)
	}
}

// env returns the value of each variable, or an error naming the ones that are not set.
func env(keys ...string) ([]string, error) {
	var vals, missing []string
	for _, k := range keys {
		v := os.Getenv(k)
		if v == "" {
			missing = append(missing, k)
		}
		vals = append(vals, v)
	}
	if len(missing) > 0 {
		return nil, fmt.Errorf("set these environment variables: %s", strings.Join(missing, ", "))
	}
	return vals, nil
}

// gap1 runs the conversion of the who-did-it columns and prints the report.
func gap1() error {
	ctx := context.Background()
	v, err := env("MIGRATOR_URL", "DB_DIR", "USER_STORE_URL")
	if err != nil {
		return err
	}
	rep, err := actions.ConvertActors(ctx, v[0], v[1], v[2])
	if err != nil {
		return err
	}
	printReport(rep)
	heading("Try to save an e-mail in a who-did-it column (rolled back)")
	try, err := actions.TryEmail(ctx, v[0])
	if err != nil {
		return err
	}
	if try.Accepted {
		fmt.Printf("%s.%s accepted the e-mail: the rule is not there yet\n", try.Table, try.Column)
	} else {
		fmt.Printf("%s.%s refused it: %s\n", try.Table, try.Column, try.Error)
	}
	return nil
}

func printReport(rep actions.ConvertReport) {
	heading("Conversion of the who-did-it columns")
	if rep.AlreadyDone {
		fmt.Printf("Already done: %s is recorded in schema_migration. Nothing was changed.\n", rep.Version)
		return
	}
	fmt.Printf("%-16s %-12s %6s %8s %7s\n", "table", "column", "ids", "unknown", "stayed")
	for _, c := range rep.Columns {
		fmt.Printf("%-16s %-12s %6d %8d %7d\n", c.Table, c.Column, c.Ids, c.Unknown, c.Stayed)
	}
}

func run() error {
	if len(os.Args) > 1 && os.Args[1] == "gap1" {
		return gap1()
	}
	ctx := context.Background()
	v, err := env("DATABASE_URL", "MIGRATOR_URL", "DB_DIR")
	if err != nil {
		return err
	}
	dbURL, migURL, dbDir := v[0], v[1], v[2]
	pool, err := pgxpool.New(ctx, dbURL)
	if err != nil {
		return err
	}
	defer pool.Close()

	heading("1. Inventory of personal-data columns (from the catalogue)")
	inv, err := actions.Inventory(ctx, pool)
	if err != nil {
		return fmt.Errorf("inventory: %w", err)
	}
	fmt.Printf("%-16s %-16s %-16s %s\n", "table", "column", "kind", "whose data")
	for _, r := range inv {
		fmt.Printf("%-16s %-16s %-16s %s\n", r.Table, r.Column, r.Kind, r.Subject)
	}
	fmt.Printf("%d personal-data columns\n", len(inv))
	if len(inv) == 0 {
		return fmt.Errorf("the inventory is empty: run make migrate")
	}

	heading("2. Round trip through the personal types")
	rt, err := actions.RoundTrip(ctx, pool)
	if err != nil {
		return fmt.Errorf("round trip: %w", err)
	}
	fmt.Print(rt.Text())
	if !rt.Same || !rt.NullKept {
		return fmt.Errorf("the round trip changed a value")
	}

	heading("3. Masked logging")
	logs, err := actions.MaskedLogging(ctx, pool)
	fmt.Print(logs)
	if err != nil {
		return fmt.Errorf("masked logging: %w", err)
	}

	heading("4. The check")
	ck, err := actions.RunCheck(ctx, pool, dbDir)
	if err != nil {
		return fmt.Errorf("check: %w", err)
	}
	fmt.Println("on the schema:", verdict(ck))
	if !ck.Passed {
		return fmt.Errorf("the check fails on the schema")
	}
	after, err := actions.CheckAfterDemoMigration(ctx, migURL, dbDir)
	if err != nil {
		return fmt.Errorf("check after the demo change: %w", err)
	}
	fmt.Println("after the demo change (rolled back):", verdict(after))
	if after.Passed || len(after.Problems) != 1 || after.Problems[0].Column != "contact_person.nickname" {
		return fmt.Errorf("the check did not name contact_person.nickname")
	}
	return nil
}

func verdict(c actions.CheckResult) string {
	if c.Passed {
		return "OK"
	}
	var b strings.Builder
	b.WriteString("FAILED")
	for _, p := range c.Problems {
		fmt.Fprintf(&b, "\n  %s : %s", p.Column, p.Problem)
	}
	return b.String()
}
