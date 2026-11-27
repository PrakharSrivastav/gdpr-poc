package actions

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"math/rand/v2"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

// The two jobs name themselves in the trail, so a conversion shows as what it is.
const (
	actorGap1 = "job:gap1"
	actorGap2 = "job:gap2"
)

// setActor tells the trigger of the trail who acts in this transaction (db/migrations/0006_audit_trail.sql).
func setActor(ctx context.Context, tx pgx.Tx, actor string) error {
	_, err := tx.Exec(ctx, "SELECT set_config('app.actor', $1, true)", actor)
	return err
}

// TrailLine is one line of the trail of changes: who, when, which record, which fields.
type TrailLine struct {
	ID       int64           `json:"id"`
	At       time.Time       `json:"at"`
	TenantID int64           `json:"tenantId"`
	Actor    string          `json:"actor"`
	Action   string          `json:"action"`
	Table    string          `json:"table"`
	RowID    int64           `json:"rowId"`
	Detail   json.RawMessage `json:"detail"`
}

const trailLineColumns = "id, at, tenant_id, actor::text, action, table_name, row_id, detail"

func scanTrailLine(r pgx.Row) (TrailLine, error) {
	var l TrailLine
	err := r.Scan(&l.ID, &l.At, &l.TenantID, &l.Actor, &l.Action, &l.Table, &l.RowID, &l.Detail)
	return l, err
}

// TrailLastLine is the newest line written by the trigger of the trail, or nil when there is none.
func TrailLastLine(ctx context.Context, pool *pgxpool.Pool) (*TrailLine, error) {
	l, err := scanTrailLine(pool.QueryRow(ctx, "SELECT "+trailLineColumns+" FROM audit_log WHERE action IN ('insert', 'update', 'delete') ORDER BY id DESC LIMIT 1"))
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	return &l, err
}

// Copy is what a trigger that copies the whole row would store for one change: the old and the new row.
// Marked lists the fields of the table that the catalogue marks as personal.
type Copy struct {
	Marked []string       `json:"marked"`
	Old    map[string]any `json:"old"`
	New    map[string]any `json:"new"`
}

type ContactChange struct {
	Copy Copy       `json:"copy"`
	Line *TrailLine `json:"line"`
}

func contactMarked(ctx context.Context, q querier) ([]string, error) {
	inv, err := Inventory(ctx, q)
	if err != nil {
		return nil, err
	}
	marked := []string{}
	for _, r := range inv {
		if r.Table == "contact_person" {
			marked = append(marked, r.Column)
		}
	}
	return marked, nil
}

// newPhone is a made-up number that differs from the old one, so the change always shows in the trail.
func newPhone(old string) string {
	for {
		if p := fmt.Sprintf("+00 555 %04d", 1000+rand.IntN(9000)); p != old {
			return p
		}
	}
}

// changeContact changes the phone number and the active flag of the first contact person, as the demo user.
// The copy comes from RETURNING old and new of the same statement, so it is made from the same change and
// stored nowhere; the line is the one the trigger wrote.
func changeContact(ctx context.Context, tx pgx.Tx) (ContactChange, error) {
	var res ContactChange
	if err := setActor(ctx, tx, DemoUser); err != nil {
		return res, err
	}
	var id int64
	var oldPhone string
	if err := tx.QueryRow(ctx, "SELECT id, coalesce(phone::text, '') FROM contact_person ORDER BY id LIMIT 1").Scan(&id, &oldPhone); err != nil {
		return res, fmt.Errorf("find a contact person: %w", err)
	}
	var oldRow, newRow []byte
	err := tx.QueryRow(ctx, `UPDATE contact_person SET phone = $1, active = NOT active
	  WHERE id = $2 RETURNING to_jsonb(old), to_jsonb(new)`, newPhone(oldPhone), id).Scan(&oldRow, &newRow)
	if err != nil {
		return res, fmt.Errorf("change a contact person: %w", err)
	}
	if err := json.Unmarshal(oldRow, &res.Copy.Old); err != nil {
		return res, err
	}
	if err := json.Unmarshal(newRow, &res.Copy.New); err != nil {
		return res, err
	}
	if res.Copy.Marked, err = contactMarked(ctx, tx); err != nil {
		return res, err
	}
	line, err := scanTrailLine(tx.QueryRow(ctx, "SELECT "+trailLineColumns+" FROM audit_log WHERE table_name = 'contact_person' AND row_id = $1 AND action = 'update' ORDER BY id DESC LIMIT 1", id))
	if err != nil {
		return res, fmt.Errorf("the trigger wrote no line for the change: %w", err)
	}
	res.Line = &line
	return res, nil
}

// TrailIllustration builds what a copy-everything trigger would store from a plain SELECT of the row and a new
// phone number made in memory: it writes nothing, so a GET can call it.
func TrailIllustration(ctx context.Context, pool *pgxpool.Pool) (Copy, error) {
	var cp Copy
	var raw []byte
	if err := pool.QueryRow(ctx, "SELECT to_jsonb(c) FROM contact_person c ORDER BY id LIMIT 1").Scan(&raw); err != nil {
		return cp, fmt.Errorf("find a contact person: %w", err)
	}
	if err := json.Unmarshal(raw, &cp.Old); err != nil {
		return cp, err
	}
	cp.New = maps.Clone(cp.Old)
	oldPhone, _ := cp.Old["phone"].(string)
	cp.New["phone"] = newPhone(oldPhone)
	active, _ := cp.Old["active"].(bool)
	cp.New["active"] = !active
	var err error
	cp.Marked, err = contactMarked(ctx, pool)
	return cp, err
}

// ChangeContact makes the change for real and commits it.
func ChangeContact(ctx context.Context, pool *pgxpool.Pool) (ContactChange, error) {
	tx, err := pool.Begin(ctx)
	if err != nil {
		return ContactChange{}, err
	}
	defer tx.Rollback(ctx)
	res, err := changeContact(ctx, tx)
	if err != nil {
		return res, err
	}
	return res, tx.Commit(ctx)
}

// TrailCheck makes the change in a transaction that is rolled back. It does not ask the catalogue what is
// marked: it knows that a phone number is personal, so a mark that is gone makes it fail.
func TrailCheck(ctx context.Context, pool *pgxpool.Pool) (ContactChange, error) {
	tx, err := pool.Begin(ctx)
	if err != nil {
		return ContactChange{}, err
	}
	defer tx.Rollback(ctx)
	res, err := changeContact(ctx, tx)
	if err != nil {
		return res, err
	}
	if len(res.Copy.Marked) == 0 {
		return res, errors.New("no field of contact_person is marked: the trail check has nothing to test")
	}
	var d struct {
		Fields map[string]map[string]any `json:"fields"`
	}
	if err := json.Unmarshal(res.Line.Detail, &d); err != nil {
		return res, fmt.Errorf("read the detail of the trail line: %w", err)
	}
	if personal, _ := d.Fields["phone"]["personal"].(bool); !personal {
		return res, errors.New("the trail line does not list the changed phone field as personal: is the mark on contact_person.phone gone?")
	}
	for _, row := range []map[string]any{res.Copy.Old, res.Copy.New} {
		if v, _ := row["phone"].(string); v != "" && strings.Contains(string(res.Line.Detail), v) {
			return res, errors.New("the trail line holds a phone number")
		}
	}
	return res, nil
}
