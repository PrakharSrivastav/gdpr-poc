package actions

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
)

// ActorQuery is the work list of the conversion: the catalogue names every column of the actor type.
const ActorQuery = "SELECT table_name, column_name\nFROM personal_data_inventory\nWHERE kind = 'personal_actor'\nORDER BY 1, 2;"

// The job applies two files of db/gap-fixes, each recorded in schema_migration in the transaction that runs it.
// Gap1Version is the last one: when it is recorded, the whole fix is done.
const (
	gap1RuleVersion = "gap1_add_rule.sql"
	Gap1Version     = "gap1_actor_no_email.sql"
)

// storeBatch is how many e-mails one request to the user store carries.
const storeBatch = 200

type ActorColumn struct {
	Table  string `json:"table"`
	Column string `json:"column"`
}

func ActorColumns(ctx context.Context, q querier) ([]ActorColumn, error) {
	rows, err := q.Query(ctx, ActorQuery)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rows, pgx.RowToStructByPos[ActorColumn])
}

type ActorCount struct {
	ActorColumn
	Values int `json:"values"`
	Emails int `json:"emails"`
}

// ActorCounts counts, per actor column, the stored values and those that hold an @.
func ActorCounts(ctx context.Context, q querier) ([]ActorCount, error) {
	cols, err := ActorColumns(ctx, q)
	if err != nil {
		return nil, err
	}
	out := make([]ActorCount, 0, len(cols))
	for _, c := range cols {
		col := pgx.Identifier{c.Column}.Sanitize()
		rows, err := q.Query(ctx, fmt.Sprintf("SELECT count(%[1]s)::int, (count(%[1]s) FILTER (WHERE %[1]s LIKE '%%@%%'))::int FROM %[2]s",
			col, pgx.Identifier{c.Table}.Sanitize()))
		if err != nil {
			return nil, err
		}
		n, err := pgx.CollectOneRow(rows, pgx.RowToStructByPos[struct{ Values, Emails int }])
		if err != nil {
			return nil, err
		}
		out = append(out, ActorCount{c, n.Values, n.Emails})
	}
	return out, nil
}

type ColumnReport struct {
	Table   string `json:"table"`
	Column  string `json:"column"`
	Ids     int    `json:"ids"`     // rows that now hold the id of the one user with that e-mail
	Unknown int    `json:"unknown"` // rows whose e-mail belongs to no user of the tenant
	Stayed  int    `json:"stayed"`  // rows that held no e-mail, such as 'system'
}

type ConvertReport struct {
	AlreadyDone bool           `json:"alreadyDone"`
	Version     string         `json:"version"`
	Columns     []ColumnReport `json:"columns"`
}

// ConvertActors replaces the e-mail in every actor column by the user's id. The order is the one a team can
// copy onto a live table, each step its own transaction:
//  1. add the rule "no value with an @" NOT VALID, so no new e-mail can be written from then on;
//  2. convert the stored values, one transaction per column;
//  3. VALIDATE the rule, which tests every stored value, and record the fix.
//
// A run that stops at any step can be run again: it skips a recorded file and finds only the e-mails left.
// The rule only refuses new e-mails, so a stop after step 1 leaves a safe state.
func ConvertActors(ctx context.Context, migURL, dbDir, storeURL string) (ConvertReport, error) {
	rep := ConvertReport{Version: Gap1Version}
	conn, err := connect(ctx, migURL)
	if err != nil {
		return rep, err
	}
	defer conn.Close(ctx)
	// A schema change that waits behind a long query makes every later query wait too: give up instead.
	// Session level, because the steps are separate transactions.
	if _, err := conn.Exec(ctx, "SET lock_timeout = '2s'"); err != nil {
		return rep, err
	}
	if rep.AlreadyDone, err = recorded(ctx, conn, Gap1Version); err != nil || rep.AlreadyDone {
		return rep, err
	}

	cols, err := ActorColumns(ctx, conn)
	if err != nil {
		return rep, err
	}
	rows, err := conn.Query(ctx, "SELECT table_name FROM information_schema.columns WHERE table_schema = current_schema() AND column_name = 'tenant_id'")
	if err != nil {
		return rep, err
	}
	withTenant, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		return rep, err
	}
	// A user is found by tenant and e-mail. Without a tenant column an e-mail could belong to another tenant's user.
	for _, c := range cols {
		if !slices.Contains(withTenant, c.Table) {
			return rep, fmt.Errorf("%s.%s is of the actor type but %s has no tenant_id, so its e-mails cannot be matched to a user. Nothing was changed", c.Table, c.Column, c.Table)
		}
	}

	if err := applyFile(ctx, conn, dbDir, gap1RuleVersion); err != nil {
		return rep, fmt.Errorf("the rule was not added. Nothing was changed: %w", err)
	}
	var converted []string
	left := func(cause error) error {
		done := "none yet"
		if len(converted) > 0 {
			done = strings.Join(converted, ", ")
		}
		return fmt.Errorf("%w. State: the rule \"no value with an @\" is in place, which is safe because it only refuses new values; columns converted: %s; every other column is unchanged. Fix the cause and run the job again: it finishes what is left", cause, done)
	}
	for _, c := range cols {
		// A large table is converted in batches of rows, each its own transaction; the demo uses one per column.
		cr, err := convertColumn(ctx, conn, storeURL, c)
		if err != nil {
			return rep, left(fmt.Errorf("%s.%s was not converted: %w", c.Table, c.Column, err))
		}
		rep.Columns = append(rep.Columns, cr)
		converted = append(converted, c.Table+"."+c.Column)
	}
	if err := applyFile(ctx, conn, dbDir, Gap1Version); err != nil {
		return rep, left(fmt.Errorf("the rule could not be validated: %w", err))
	}
	return rep, nil
}

func recorded(ctx context.Context, conn *pgx.Conn, version string) (bool, error) {
	var done bool
	err := conn.QueryRow(ctx, "SELECT EXISTS (SELECT 1 FROM schema_migration WHERE version = $1)", version).Scan(&done)
	return done, err
}

// applyFile runs one file of db/gap-fixes and records it in one transaction, unless it is recorded already.
func applyFile(ctx context.Context, conn *pgx.Conn, dbDir, version string) error {
	if done, err := recorded(ctx, conn, version); err != nil || done {
		return err
	}
	sql, err := os.ReadFile(filepath.Join(dbDir, "gap-fixes", version))
	if err != nil {
		return err
	}
	tx, err := conn.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)
	if _, err := tx.Exec(ctx, string(sql)); err != nil {
		return err
	}
	if _, err := tx.Exec(ctx, "INSERT INTO schema_migration (version) VALUES ($1)", version); err != nil {
		return err
	}
	return tx.Commit(ctx)
}

// convertColumn reads the e-mails of the column, asks the user store, and only then updates. No lock is held
// during the ask. The rule is in place, so the set of e-mails can only shrink between the read and the update.
func convertColumn(ctx context.Context, conn *pgx.Conn, storeURL string, c ActorColumn) (ColumnReport, error) {
	cr := ColumnReport{Table: c.Table, Column: c.Column}
	tbl, col := pgx.Identifier{c.Table}.Sanitize(), pgx.Identifier{c.Column}.Sanitize()
	var total int
	if err := conn.QueryRow(ctx, fmt.Sprintf("SELECT count(%s) FROM %s", col, tbl)).Scan(&total); err != nil {
		return cr, err
	}
	rows, err := conn.Query(ctx, fmt.Sprintf("SELECT DISTINCT tenant_id, %[1]s FROM %[2]s WHERE %[1]s LIKE '%%@%%' AND tenant_id IS NOT NULL", col, tbl))
	if err != nil {
		return cr, err
	}
	found, err := pgx.CollectRows(rows, pgx.RowToStructByPos[struct {
		Tenant int64
		Email  string
	}])
	if err != nil {
		return cr, err
	}
	byTenant := map[int64][]string{}
	for _, f := range found {
		byTenant[f.Tenant] = append(byTenant[f.Tenant], f.Email)
	}
	idsOf := map[int64]map[string]string{}
	twice := 0
	for tenant, emails := range byTenant {
		ids, n, err := lookupIds(ctx, storeURL, tenant, emails)
		if err != nil {
			return cr, err
		}
		idsOf[tenant], twice = ids, twice+n
	}
	if twice > 0 {
		return cr, fmt.Errorf("e-mails that belong to more than one user of their tenant: %d. Writing 'unknown' would lose the original value, so the column is not changed", twice)
	}

	tx, err := conn.Begin(ctx)
	if err != nil {
		return cr, err
	}
	defer tx.Rollback(ctx)
	if err := setActor(ctx, tx, actorGap1); err != nil {
		return cr, err
	}
	for tenant, emails := range byTenant {
		for _, email := range emails {
			value, n := idsOf[tenant][email], &cr.Ids
			if value == "" {
				value, n = "unknown", &cr.Unknown
			}
			tag, err := tx.Exec(ctx, fmt.Sprintf("UPDATE %s SET %s = $1 WHERE tenant_id = $2 AND %s = $3", tbl, col, col), value, tenant, email)
			if err != nil {
				return cr, err
			}
			*n += int(tag.RowsAffected())
		}
	}
	cr.Stayed = total - cr.Ids - cr.Unknown
	return cr, tx.Commit(ctx)
}

// lookupIds asks the user store, storeBatch e-mails at a time, for the id of each e-mail. It answers an id only
// for an e-mail that belongs to one user; the second result counts the e-mails that belong to two or more.
func lookupIds(ctx context.Context, storeURL string, tenant int64, emails []string) (map[string]string, int, error) {
	ids, twice := map[string]string{}, 0
	for batch := range slices.Chunk(emails, storeBatch) {
		out, err := askStore(ctx, storeURL, tenant, batch)
		if err != nil {
			return nil, 0, err
		}
		maps.Copy(ids, out.Ids)
		twice += len(out.Duplicates)
	}
	return ids, twice, nil
}

type storeAnswer struct {
	Ids        map[string]string `json:"ids"`
	Duplicates []string          `json:"duplicates"`
}

func askStore(ctx context.Context, storeURL string, tenant int64, emails []string) (storeAnswer, error) {
	var out storeAnswer
	body, err := json.Marshal(map[string]any{"tenant": tenant, "emails": emails})
	if err != nil {
		return out, err
	}
	ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, storeURL+"/ids", bytes.NewReader(body))
	if err != nil {
		return out, err
	}
	req.Header.Set("Content-Type", "application/json")
	fail := func(why any) error {
		return fmt.Errorf("the user store at %s did not answer (%v)", storeURL, why)
	}
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		return out, fail(err)
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		return out, fail(res.Status)
	}
	if err := json.NewDecoder(res.Body).Decode(&out); err != nil {
		return out, fail(err)
	}
	Note(ctx, fmt.Sprintf("asked the user store about %d e-mails of customer %d: %d ids back, %d with more than one user", len(emails), tenant, len(out.Ids), len(out.Duplicates)))
	return out, nil
}

type TryResult struct {
	Table    string `json:"table"`
	Column   string `json:"column"`
	Accepted bool   `json:"accepted"`
	Error    string `json:"error"` // the database's refusal
}

// TryEmail tries to save an e-mail in the first column of the actor type that the rule can answer for, in a
// transaction that is rolled back. A column of a table that refuses every update (the audit trail) is skipped:
// it says nothing about the rule.
func TryEmail(ctx context.Context, migURL string) (TryResult, error) {
	var res TryResult
	err := inRolledBackTx(ctx, migURL, func(tx pgx.Tx) error {
		cols, err := ActorColumns(ctx, tx)
		if err != nil {
			return err
		}
		for _, c := range cols {
			res = TryResult{Table: c.Table, Column: c.Column}
			tbl, col := pgx.Identifier{c.Table}.Sanitize(), pgx.Identifier{c.Column}.Sanitize()
			// A failed statement aborts the transaction, so each try runs in a savepoint.
			sp, err := tx.Begin(ctx)
			if err != nil {
				return err
			}
			tag, err := sp.Exec(ctx, fmt.Sprintf("UPDATE %[1]s SET %[2]s = 'someone@example.invalid' WHERE ctid = (SELECT ctid FROM %[1]s LIMIT 1)", tbl, col))
			sp.Rollback(ctx)
			if pgErr, ok := errors.AsType[*pgconn.PgError](err); ok && pgErr.Code == AppendOnlyCode {
				continue
			} else if ok && pgErr.Code == "23514" {
				res.Error = pgErr.Message
				return nil
			}
			if err != nil {
				return err
			}
			if tag.RowsAffected() == 0 {
				return fmt.Errorf("%s.%s has no row to try on", c.Table, c.Column)
			}
			res.Accepted = true
			return nil
		}
		return errors.New("no column of the actor type that accepts updates")
	})
	return res, err
}
