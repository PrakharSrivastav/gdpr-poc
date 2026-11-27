// Command demo runs every action once and prints what it found. It exits 0 only when all of it behaved as expected.
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"os"
	"slices"
	"strconv"
	"strings"

	"github.com/jackc/pgx/v5/pgxpool"

	"gdprpoc/internal/actions"
	"gdprpoc/internal/personal"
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
	heading("Gap 1: try to save an e-mail in a who-did-it column (rolled back)")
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
	heading("Gap 1: convert the who-did-it columns")
	if rep.AlreadyDone {
		fmt.Printf("Already done: %s is recorded in schema_migration. Nothing was changed.\n", rep.Version)
		return
	}
	fmt.Printf("%-16s %-12s %6s %8s %7s\n", "table", "column", "ids", "unknown", "stayed")
	for _, c := range rep.Columns {
		fmt.Printf("%-16s %-12s %6d %8d %7d\n", c.Table, c.Column, c.Ids, c.Unknown, c.Stayed)
	}
}

// gap2 runs the example decision (an encrypted identity number), then shows a reveal and a refused purpose.
func gap2() error {
	ctx := context.Background()
	v, err := env("DATABASE_URL", "MIGRATOR_URL", "DB_DIR", "KEY_FILE")
	if err != nil {
		return err
	}
	dbURL, migURL, dbDir, keyPath := v[0], v[1], v[2], v[3]
	heading("Gap 2: one level on one kind")
	fmt.Println("Example decision: the identity number of a technician is kept encrypted. The demo decides nothing for other data.")
	rep, err := actions.EncryptColumns(ctx, migURL, dbDir, keyPath)
	if err != nil {
		return err
	}
	if rep.AlreadyDone {
		fmt.Printf("Already done: %s is recorded in schema_migration. Nothing was changed.\n", rep.Version)
	} else {
		if len(rep.Columns) == 0 {
			fmt.Printf("No column has the type %s: nothing was encrypted. The rule was added and tested on the type alone.\n", rep.Kind)
		} else {
			heading("The type change")
		}
		for _, c := range rep.Columns {
			fmt.Printf("%s.%s: %s -> %s\n", c.Table, c.Column, c.Before, rep.Kind)
		}
		if len(rep.Columns) > 0 {
			heading("Values encrypted per column")
			fmt.Printf("%-24s %9s %14s\n", "column", "encrypted", "already stored")
			for _, c := range rep.Columns {
				fmt.Printf("%-24s %9d %14d\n", c.Table+"."+c.Column, c.Encrypted, c.AlreadyStored)
			}
		}
		if s := rep.Sample; s != nil {
			heading("One stored value")
			fmt.Printf("%s.%s, row %d\nbefore: %s\nafter:  %s\n", s.Table, s.Column, s.RowID, s.Before, s.After)
		}
	}
	pool, err := pgxpool.New(ctx, dbURL)
	if err != nil {
		return err
	}
	defer pool.Close()
	masked, err := actions.Masked(ctx, pool)
	if err != nil {
		return err
	}
	if len(masked) == 0 {
		fmt.Println("\nNo row holds an encrypted value: no reveal to show.")
		return nil
	}
	key, err := personal.LoadKey(keyPath)
	if err != nil {
		return err
	}
	m := masked[0]
	if !rep.AlreadyDone {
		heading("A reveal")
		fmt.Printf("masked list: %s.%s row %d shows %s\n", m.Table, m.Column, m.ID, m.Value)
		got, err := actions.Reveal(ctx, pool, key, m.Table, m.Column, m.ID, actions.Purposes[0])
		if err != nil {
			return err
		}
		a := got.Audit
		fmt.Printf("value returned: %s\naudit line %d: at %s by %s, action %s, purpose %s, %s.%s row %d (no value)\n",
			got.Value, a.ID, a.At.UTC().Format("15:04:05 UTC"), a.Actor, a.Action, a.Purpose, a.Table, a.Column, a.RowID)
	} else {
		fmt.Println("\nNo reveal this time: a reveal writes an audit line, and a run that is already done changes nothing.")
	}
	heading("Gap 2: a purpose that is not on the list")
	var lines int
	count := func() error { return pool.QueryRow(ctx, "SELECT count(*) FROM audit_log").Scan(&lines) }
	if err := count(); err != nil {
		return err
	}
	before := lines
	_, err = actions.Reveal(ctx, pool, key, m.Table, m.Column, m.ID, "curiosity")
	if !errors.Is(err, actions.ErrRefused) {
		return fmt.Errorf("a purpose outside the list was not refused: %v", err)
	}
	fmt.Println(err)
	if err := count(); err != nil {
		return err
	}
	fmt.Printf("audit lines before: %d, after: %d\n", before, lines)
	if before != lines {
		return errors.New("a refused reveal wrote an audit line")
	}
	return nil
}

// auditExport runs the daily export of the trail as the migration role, the only role that may record an export.
// The first argument is the keep period in days.
func auditExport(args []string) error {
	ctx := context.Background()
	v, err := env("MIGRATOR_URL", "ARCHIVE_DIR")
	if err != nil {
		return err
	}
	days := actions.DefaultKeepDays
	if len(args) > 0 {
		if days, err = strconv.Atoi(args[0]); err != nil {
			return fmt.Errorf("the keep period must be a number of days: %w", err)
		}
	}
	heading("Gap 4: the daily export of the trail")
	const keep = "A line stays in the database for %d days from its own time, and is deleted then only if it is exported."
	if days == actions.DefaultKeepDays {
		fmt.Printf(keep+" This default is invented: the real period is the team's and the customer's decision.\n", days)
	} else {
		fmt.Printf(keep+"\n", days)
	}
	rep, err := actions.ExportTrail(ctx, v[0], v[1], days)
	if err != nil {
		return err
	}
	if rep.Busy {
		// Exit 0: a second start while the first still runs is expected, and the first run does the work.
		fmt.Println("another export is running: this run did nothing")
		return nil
	}
	if len(rep.Files) == 0 {
		fmt.Println("No line is waiting for an export: no file was written.")
	}
	for _, f := range rep.Files {
		fmt.Printf("wrote %s: %d lines, ids %d to %d, checksum %s (read back: same count and checksum, recorded)\n", f.File, f.Lines, f.FirstID, f.LastID, f.Checksum)
	}
	fmt.Printf("deleted from the database: %d, remaining: %d\n", rep.Deleted, rep.Remaining)
	if len(rep.Head) > 0 {
		fmt.Println("first lines of the first file:")
		for _, r := range rep.Head {
			fmt.Println("  " + strings.Join(r, ","))
		}
	}
	return nil
}

// auditLeave deletes the folder of one customer and shows that the files of the others did not change.
func auditLeave(args []string) error {
	v, err := env("ARCHIVE_DIR")
	if err != nil {
		return err
	}
	if len(args) != 1 {
		return errors.New("give the customer number: make audit-leave TENANT=1")
	}
	tenant, err := strconv.ParseInt(args[0], 10, 64)
	if err != nil {
		return fmt.Errorf("the customer must be a number: %w", err)
	}
	rep, err := actions.LeaveArchive(context.Background(), v[0], tenant)
	if err != nil {
		return err
	}
	heading(fmt.Sprintf("Customer %d leaves: the folder is deleted", tenant))
	show := func(label string, files []actions.ArchiveFile) {
		fmt.Println(label)
		for _, f := range files {
			fmt.Printf("  %d/%s/%s  %s\n", f.Tenant, f.Month, f.Name, f.Checksum)
		}
	}
	show("before:", rep.Before)
	show("after:", rep.After)
	var others []actions.ArchiveFile
	for _, f := range rep.Before {
		if f.Tenant != tenant {
			others = append(others, f)
		}
	}
	if !slices.Equal(others, rep.After) {
		return errors.New("the files of another customer changed")
	}
	fmt.Println("the files of the other customers have the same checksums")
	return nil
}

// retention applies the deletion rules. Without -apply it only reports: the same statements run and roll back.
func retention(args []string) error {
	fs := flag.NewFlagSet("retention", flag.ContinueOnError)
	apply := fs.Bool("apply", false, "delete and strip for real; without it the job only reports")
	asOf := fs.String("as-of", "", "demo aid: look ahead to this date (YYYY-MM-DD) so more rows fall due; empty is today")
	if err := fs.Parse(args); err != nil {
		return err
	}
	v, err := env("MIGRATOR_URL")
	if err != nil {
		return err
	}
	heading("Gap 4: deletion in time")
	fmt.Println("Every period below is invented for the demo: the law and the customer agreement set the real ones.")
	if *asOf != "" {
		fmt.Printf("As of %s: a demo aid so that more rows fall due. A real run counts from today.\n", *asOf)
	}
	if *apply {
		fmt.Println("Mode: apply (rows are deleted and stripped).")
	} else {
		fmt.Println("Mode: dry run (the work is done and rolled back, so it takes the same locks and time as a real run; nothing is changed; add APPLY=1 to apply).")
	}
	rep, runErr := actions.Retention(context.Background(), v[0], *asOf, *apply)
	if len(rep.Tables) == 0 && runErr != nil {
		return runErr
	}
	fmt.Printf("\n%-16s %-20s %-9s %-7s %4s %8s %9s %9s %13s\n", "table", "starts at", "period", "ending", "due", "deleted", "stripped", "held back", "already empty")
	for _, t := range rep.Tables {
		fmt.Printf("%-16s %-20s %-9s %-7s %4d %8d %9d %9d %13d\n", t.Table, t.StartColumn, t.Period, t.Ending, t.Due, t.Deleted, t.Stripped, t.HeldBack, t.AlreadyEmpty)
	}
	for _, t := range rep.Tables {
		if t.HeldBack > 0 {
			fmt.Printf("%s: %d held back, still pointed at through %s; the job never cascades\n", t.Table, t.HeldBack, strings.Join(t.HeldBy, ", "))
		}
		if t.AlreadyEmpty > 0 {
			fmt.Printf("%s: %d rows past the period hold no personal value (stripped before, or never held one): not touched\n", t.Table, t.AlreadyEmpty)
		}
		if t.Sample != nil {
			fmt.Printf("%s: personal fields from the marks: %s (NOT NULL fields get %q)\n", t.Table, strings.Join(t.Fields, ", "), actions.StripPlaceholder)
			fmt.Printf("  the statement: %s\n  parameters: %s\n", t.Statement, t.Parameters)
		}
	}
	for _, t := range rep.NoDecision {
		fmt.Printf("no decision yet: %s holds marked fields and has no rule; nothing was touched there\n", t)
	}
	for _, k := range rep.KeptElsewhere {
		fmt.Printf("%s has no rule here: %s\n", k.Table, k.How)
	}
	if runErr != nil {
		if *apply {
			fmt.Println("The run stopped. The tables listed above are finished and committed; the table in the error is unchanged. Run it again to finish.")
		}
		return runErr
	}
	switch {
	case rep.Changed() == 0:
		fmt.Println("Nothing was changed.")
	case rep.Applied:
		fmt.Printf("Changed %d rows. A second run changes nothing.\n", rep.Changed())
	default:
		fmt.Printf("Dry run: %d rows would change. Nothing was changed.\n", rep.Changed())
	}
	return nil
}

func run() error {
	if len(os.Args) > 1 && os.Args[1] == "retention" {
		return retention(os.Args[2:])
	}
	if len(os.Args) > 1 && os.Args[1] == "audit-export" {
		return auditExport(os.Args[2:])
	}
	if len(os.Args) > 1 && os.Args[1] == "audit-leave" {
		return auditLeave(os.Args[2:])
	}
	if len(os.Args) > 1 && os.Args[1] == "gap1" {
		return gap1()
	}
	if len(os.Args) > 1 && os.Args[1] == "gap2" {
		return gap2()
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

	heading("1. One list of marked fields (read from the catalogue)")
	inv, err := actions.Inventory(ctx, pool)
	if err != nil {
		return fmt.Errorf("inventory: %w", err)
	}
	fmt.Printf("%-16s %-16s %-16s %s\n", "table", "column", "kind", "whose data")
	for _, r := range inv {
		fmt.Printf("%-16s %-16s %-16s %s\n", r.Table, r.Column, r.Kind, r.Subject)
	}
	fmt.Printf("%d marked fields\n", len(inv))
	if len(inv) == 0 {
		return fmt.Errorf("the list of marked fields is empty: run make migrate")
	}

	heading("2. A marked value goes in and comes out the same")
	rt, err := actions.RoundTrip(ctx, pool)
	if err != nil {
		return fmt.Errorf("round trip: %w", err)
	}
	fmt.Print(rt.Text())
	if !rt.Same || !rt.NullKept {
		return fmt.Errorf("the round trip changed a value")
	}
	plain, err := actions.PlainStrings(ctx, pool)
	if err != nil {
		return fmt.Errorf("plain strings: %w", err)
	}
	fmt.Println("\nthe same with plain Go strings and hand-written SQL, no type of package personal (rolled back):")
	for _, p := range plain {
		fmt.Printf("  %s: insert, read, update and read of personal_json as a string: %v\n    read back: %s\n    after update: %s, extra: %s\n", p.Mode, p.Same, p.Read, p.AfterUpdate, p.Extra)
		if !p.Same {
			return fmt.Errorf("plain strings changed a value in mode %s", p.Mode)
		}
	}

	heading("3. Log a marked value")
	logs, err := actions.MaskedLogging(ctx, pool)
	fmt.Print(logs)
	if err != nil {
		return fmt.Errorf("masked logging: %w", err)
	}

	heading("4. The check on a new column")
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

	heading("5. A trail of changes: one change")
	ch, err := actions.TrailCheck(ctx, pool)
	if err != nil {
		return fmt.Errorf("trail: %w", err)
	}
	l := ch.Line
	fmt.Printf("a change of a phone number and of the active flag (rolled back) wrote one line:\n  actor %s, customer %d, %s of %s row %d\n  detail %s\n", l.Actor, l.TenantID, l.Action, l.Table, l.RowID, l.Detail)
	fmt.Println("the changed phone field is listed as personal, by name only; the line holds neither the old nor the new phone number")

	heading("6. Search for a person: the event")
	sp, err := actions.SearchCheck(ctx, pool)
	if err != nil {
		return fmt.Errorf("search: %w", err)
	}
	e := sp.Marked.Event
	fmt.Printf("a search of %s.%s (marked) found %d rows and wrote one line (rolled back):\n  actor %s, customer %d, %s, purpose %s\n  detail %s\n",
		sp.Marked.Table, sp.Marked.Column, len(sp.Marked.Rows), e.Actor, e.TenantID, e.Action, e.Purpose, e.Detail)
	fmt.Println("the line holds neither the search text nor a returned value")
	fmt.Printf("a search of %s.%s (not marked) found %d rows and wrote no line\n", sp.Unmarked.Table, sp.Unmarked.Column, len(sp.Unmarked.Rows))
	fmt.Printf("the same search for the other customer found %d other rows: a search never crosses the customer\n", sp.OtherTenantRows)

	heading("7. Deletion in time: one row past its period is stripped")
	sr, err := actions.StripCheck(ctx, migURL)
	if err != nil {
		return fmt.Errorf("strip: %w", err)
	}
	fmt.Printf("a %s row %d was made with its start event twice the period back, then stripped (rolled back):\n  %s\n  parameters: %s\n", sr.Table, sr.RowID, sr.Statement, sr.Parameters)
	fmt.Printf("one statement emptied: %s\n", strings.Join(sr.Emptied, ", "))
	fmt.Printf("the other fields are the same as before: %s\n", strings.Join(sr.Kept, ", "))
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
