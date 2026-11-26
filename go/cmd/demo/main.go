package main

import (
	"context"
	"fmt"
	"os"

	"github.com/jackc/pgx/v5/pgxpool"

	"gdprpoc/internal/actions"
	"gdprpoc/internal/keyclient"
)

func env(k, def string) string {
	if v := os.Getenv(k); v != "" {
		return v
	}
	return def
}

func must(err error) {
	if err != nil {
		fmt.Fprintln(os.Stderr, "ERROR:", err)
		os.Exit(1)
	}
}

func heading(s string) { fmt.Printf("\n===== %s =====\n", s) }

func main() {
	ctx := context.Background()
	appURL := env("DATABASE_URL", "postgres://poc_app:local_dummy_app@db:5432/gdpr_poc")
	migURL := env("MIGRATOR_URL", "postgres://poc_migrator:local_dummy_migrator@db:5432/gdpr_poc")
	dbDir := env("DB_DIR", "../db")
	keys := keyclient.New(env("KEYS_URL", "http://keys:8200"))

	pool, err := pgxpool.New(ctx, appURL)
	must(err)
	defer pool.Close()

	if len(os.Args) > 1 {
		switch os.Args[1] {
		case "minimise":
			heading("The cleanup job")
			out, err := actions.Minimise(ctx, pool, migURL, dbDir)
			fmt.Print(out)
			must(err)
		case "protect":
			heading("The encryption job")
			out, err := actions.Protect(ctx, pool, migURL, dbDir, keys)
			fmt.Print(out)
			must(err)
		case "prove":
			heading("Can the sample values be read in clear?")
			out, ok, err := actions.ProveProtection(ctx, pool)
			must(err)
			fmt.Print(out)
			if !ok {
				os.Exit(1)
			}
		default:
			must(fmt.Errorf("unknown command %q: use no argument, minimise, protect or prove", os.Args[1]))
		}
		return
	}
	protected, err := actions.Protected(ctx, pool)
	must(err)
	if !protected {
		must(fmt.Errorf("the contact data is still in clear: run make protect first"))
	}

	heading("1. Inventory of personal-data columns (from the catalogue)")
	inv, err := actions.Inventory(ctx, pool)
	must(err)
	fmt.Print(actions.InventoryText(inv))

	heading("2. Insert and read back through the generated code")
	rt, err := actions.RoundTrip(ctx, pool, keys)
	must(err)
	fmt.Print(rt.Text())

	heading("3. Hook driven by the marks: masked logging")
	logs, err := actions.MaskedLogging(ctx, pool)
	must(err)
	fmt.Print(logs)

	heading("4a. Hook driven by the catalogue: everything we hold about one person")
	rep, err := actions.PersonReport(ctx, pool, "contact_person", 1)
	must(err)
	fmt.Print(actions.PersonReportText("contact_person", 1, rep))

	heading("4b. Hook driven by the catalogue: columns past their retention")
	due, err := actions.DeletionDue(ctx, pool)
	must(err)
	fmt.Print(actions.DeletionDueText(due))

	heading("5. Unmarked-column check")
	ck, err := actions.RunCheck(ctx, pool, dbDir)
	must(err)
	fmt.Print("on the real schema:  ", ck.Text())
	ck2, err := actions.CheckAfterDemoMigration(ctx, migURL, dbDir)
	must(err)
	fmt.Print("after the demo migration (rolled back): ", ck2.Text())

	heading("6. What the database and the key service refuse")
	refused, err := actions.Refusals(ctx, pool)
	must(err)
	fmt.Print(actions.RefusalsText(refused))
	wrong, err := actions.WrongKey(ctx, pool, keys)
	must(err)
	fmt.Print("the wrong key\n  ", wrong)

	heading("7. Masked read: contact persons without a single decryption")
	masked, err := actions.MaskedRead(ctx, pool, keys)
	must(err)
	fmt.Print(masked)

	heading("8. Reveal: one clear value, one audit line")
	req := actions.RevealRequest{ActorID: 9001, Table: "contact_person", Column: "phone_enc", RowID: 1, Purpose: "call_customer"}
	clear, err := actions.Reveal(ctx, pool, keys, req)
	must(err)
	fmt.Printf("user %d reveals %s.%s row %d: %s\n", req.ActorID, req.Table, req.Column, req.RowID, clear)
	req.Purpose = "just curious"
	_, err = actions.Reveal(ctx, pool, keys, req)
	if err == nil {
		must(fmt.Errorf("a reveal with a purpose outside the list returned a value"))
	}
	fmt.Println("with the purpose \"just curious\":", err)
	audit, err := actions.AuditText(ctx, pool, 1)
	must(err)
	fmt.Print(audit)
}
