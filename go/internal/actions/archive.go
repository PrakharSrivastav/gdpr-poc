package actions

import (
	"bytes"
	"cmp"
	"context"
	"crypto/sha256"
	"encoding/csv"
	"encoding/hex"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

// DefaultKeepDays is an INVENTED keep period. A line stays in the database for this many days from its own
// time, and is deleted then only if an export also covers it. The real period is a decision of the team and
// the customer.
const DefaultKeepDays = 90

var archiveHeader = []string{"id", "at", "tenant_id", "actor", "action", "table_name", "column_name", "row_id", "purpose", "detail"}

type trailRow struct {
	id, tenant                  int64
	at                          time.Time
	actor, action, table, month string
	column, rowID, purpose      string
	detail                      string
}

func (r trailRow) record() []string {
	return []string{strconv.FormatInt(r.id, 10), r.at.UTC().Format(time.RFC3339Nano), strconv.FormatInt(r.tenant, 10),
		r.actor, r.action, r.table, r.column, r.rowID, r.purpose, r.detail}
}

// ExportedFile is one file of the archive that was written, read back and recorded.
type ExportedFile struct {
	Tenant   int64  `json:"tenant"`
	Month    string `json:"month"`
	File     string `json:"file"` // path under the archive folder
	FirstID  int64  `json:"firstId"`
	LastID   int64  `json:"lastId"`
	Lines    int    `json:"lines"`
	Checksum string `json:"checksum"` // SHA-256 of the file, the same as of the bytes selected from the database
}

type ExportReport struct {
	KeepDays  int            `json:"keepDays"`
	Busy      bool           `json:"busy"` // another export holds the lock: this run did nothing
	Files     []ExportedFile `json:"files"`
	Deleted   int            `json:"deleted"`
	Remaining int            `json:"remaining"`
	Head      [][]string     `json:"head"` // header and first lines of the first file written
}

func sum(b []byte) string {
	h := sha256.Sum256(b)
	return hex.EncodeToString(h[:])
}

// ExportTrail is the daily export of the trail of changes, standing in for an upload to a storage bucket.
// It runs as the role that owns audit_export, which is the only role the database lets record an export.
//  1. a session advisory lock keeps two exports apart: a run that does not get it reports Busy and does
//     nothing. That is not a failure (a second start while the first still runs is expected), so it ends with
//     exit code 0 and the first run does the work;
//  2. every line that no confirmed export covers is selected, under a lock that waits for open writers, so a
//     later line can never get an id below one that was exported;
//  3. per customer and month the lines are written to a new file, never to an existing one that differs;
//  4. the file is read back and its checksum and line count are compared with what was selected;
//  5. only then the export is recorded, which is what the database requires before it lets a line go;
//  6. lines that are covered and older than keepDays are deleted.
//
// A failure stops the run: the files confirmed before it stay recorded, and nothing is deleted.
func ExportTrail(ctx context.Context, migURL, dir string, keepDays int) (ExportReport, error) {
	rep := ExportReport{KeepDays: keepDays, Files: []ExportedFile{}}
	if keepDays < 0 {
		return rep, errors.New("the keep period cannot be negative")
	}
	// One connection for the whole run: a session lock belongs to the connection that took it, and closing the
	// connection releases it.
	conn, err := connect(ctx, migURL)
	if err != nil {
		return rep, fmt.Errorf("connect to the database: %w", err)
	}
	defer conn.Close(ctx)
	var got bool
	if err := conn.QueryRow(ctx, "SELECT pg_try_advisory_lock(hashtext('audit_export'))").Scan(&got); err != nil {
		return rep, err
	}
	if !got {
		rep.Busy = true
		return rep, nil
	}
	rows, err := selectUnexported(ctx, conn)
	if err != nil {
		return rep, err
	}
	for group := range groups(rows) {
		f, err := exportGroup(ctx, conn, dir, group)
		if err != nil {
			return rep, err
		}
		if len(rep.Files) == 0 {
			rep.Head = [][]string{archiveHeader}
			for _, r := range group[:min(len(group), 3)] {
				rep.Head = append(rep.Head, r.record())
			}
		}
		rep.Files = append(rep.Files, f)
	}
	tag, err := conn.Exec(ctx, "DELETE FROM audit_log WHERE at <= now() - make_interval(days => $1) AND audit_line_exported(tenant_id, at, id)", keepDays)
	if err != nil {
		return rep, fmt.Errorf("delete the exported lines: %w", err)
	}
	rep.Deleted = int(tag.RowsAffected())
	err = conn.QueryRow(ctx, "SELECT count(*)::int FROM audit_log").Scan(&rep.Remaining)
	return rep, err
}

// selectUnexported reads the lines no export covers. The table lock keeps every insert into audit_log, so every
// write to a trailed table, waiting for as long as the select runs; a watermark that needs no lock, and
// exporting in batches, are in TODO.md.
// The month is the month in UTC, the same as the month folder.
func selectUnexported(ctx context.Context, conn *pgx.Conn) ([]trailRow, error) {
	tx, err := conn.Begin(ctx)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback(ctx)
	if _, err := tx.Exec(ctx, "LOCK TABLE audit_log IN SHARE ROW EXCLUSIVE MODE"); err != nil {
		return nil, err
	}
	rs, err := tx.Query(ctx, `SELECT id, tenant_id, coalesce(row_id::text, ''), at, actor::text, action, table_name,
	    to_char(at AT TIME ZONE 'UTC', 'YYYY-MM'), coalesce(column_name, ''), coalesce(purpose, ''), coalesce(detail::text, '')
	  FROM audit_log WHERE NOT audit_line_exported(tenant_id, at, id) ORDER BY tenant_id, 8, id`)
	if err != nil {
		return nil, err
	}
	return pgx.CollectRows(rs, func(r pgx.CollectableRow) (trailRow, error) {
		var t trailRow
		err := r.Scan(&t.id, &t.tenant, &t.rowID, &t.at, &t.actor, &t.action, &t.table, &t.month, &t.column, &t.purpose, &t.detail)
		return t, err
	})
}

// groups splits rows that are ordered by customer, month and id into one slice per customer and month.
func groups(rows []trailRow) func(yield func([]trailRow) bool) {
	return func(yield func([]trailRow) bool) {
		for len(rows) > 0 {
			n := 1
			for n < len(rows) && rows[n].tenant == rows[0].tenant && rows[n].month == rows[0].month {
				n++
			}
			if !yield(rows[:n]) {
				return
			}
			rows = rows[n:]
		}
	}
}

// exportGroup writes, confirms and records the file of one customer and month.
func exportGroup(ctx context.Context, conn *pgx.Conn, dir string, g []trailRow) (ExportedFile, error) {
	first, last := g[0], g[len(g)-1]
	f := ExportedFile{Tenant: first.tenant, Month: first.month, FirstID: first.id, LastID: last.id, Lines: len(g),
		File: fmt.Sprintf("%d/%s/%d-%d.csv", first.tenant, first.month, first.id, last.id)}
	var buf bytes.Buffer
	w := csv.NewWriter(&buf)
	w.Write(archiveHeader)
	for _, r := range g {
		w.Write(r.record())
	}
	w.Flush()
	if err := w.Error(); err != nil {
		return f, err
	}
	f.Checksum = sum(buf.Bytes())

	path := filepath.Join(dir, filepath.FromSlash(f.File))
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return f, fmt.Errorf("make the folder of %s: %w", f.File, err)
	}
	// A file with no record is what a run that stopped after the write leaves behind. The run that comes
	// after it may select more lines and so name a different file; that second file would repeat lines, so
	// it stops here instead.
	entries, err := os.ReadDir(filepath.Dir(path))
	if err != nil {
		return f, err
	}
	for _, e := range entries {
		rel := fmt.Sprintf("%d/%s/%s", first.tenant, first.month, e.Name())
		var recorded bool
		if err := conn.QueryRow(ctx, "SELECT EXISTS (SELECT 1 FROM audit_export WHERE file = $1)", rel).Scan(&recorded); err != nil {
			return f, err
		}
		if !recorded && rel != f.File {
			return f, fmt.Errorf("%s is in the archive and no export is recorded for it. No line was deleted. A person has to look at it", rel)
		}
	}
	// O_EXCL: a file is never rewritten.
	out, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o644)
	switch {
	case errors.Is(err, fs.ErrExist):
		// The same file as this run would write means the last run stopped between the write and the record:
		// go on to the read-back and the record. A different file is not ours to judge.
		have, rerr := os.ReadFile(path)
		if rerr != nil {
			return f, fmt.Errorf("read %s: %w", f.File, rerr)
		}
		if got := sum(have); got != f.Checksum {
			return f, fmt.Errorf("%s exists with other content (checksum %s, this run would write %s). No line was deleted. A person has to look at it", f.File, got, f.Checksum)
		}
	case err != nil:
		return f, fmt.Errorf("write %s: %w", f.File, err)
	default:
		_, werr := out.Write(buf.Bytes())
		if serr := out.Sync(); werr == nil {
			werr = serr
		}
		if cerr := out.Close(); werr == nil {
			werr = cerr
		}
		if werr != nil {
			return f, fmt.Errorf("write %s: %w", f.File, werr)
		}
	}

	back, err := os.ReadFile(path)
	if err != nil {
		return f, fmt.Errorf("read back %s: %w", f.File, err)
	}
	records, err := csv.NewReader(bytes.NewReader(back)).ReadAll()
	if got := sum(back); err != nil || got != f.Checksum || len(records)-1 != len(g) {
		return f, fmt.Errorf("%s was written but is not confirmed (checksum %s, expected %s; %d lines, expected %d). No line was deleted. The file stays for a person to look at", f.File, got, f.Checksum, len(records)-1, len(g))
	}
	Note(ctx, fmt.Sprintf("wrote the archive file %s with %d lines, read it back and checked its checksum", f.File, len(g)))
	_, err = conn.Exec(ctx, "INSERT INTO audit_export (file, tenant_id, month, first_id, last_id, line_count, checksum) VALUES ($1, $2, $3, $4, $5, $6, $7)",
		f.File, f.Tenant, f.Month, f.FirstID, f.LastID, f.Lines, f.Checksum)
	if err != nil {
		return f, fmt.Errorf("record the export of %s: %w", f.File, err)
	}
	return f, nil
}

type ArchiveFile struct {
	Tenant   int64  `json:"tenant"`
	Month    string `json:"month"`
	Name     string `json:"name"`
	Bytes    int    `json:"bytes"`
	Checksum string `json:"checksum"`
}

// ListArchive lists every file under <customer>/<month>/ with its checksum.
func ListArchive(dir string) ([]ArchiveFile, error) {
	out := []ArchiveFile{}
	err := filepath.WalkDir(dir, func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		rel, err := filepath.Rel(dir, path)
		if err != nil {
			return err
		}
		seg := strings.Split(filepath.ToSlash(rel), "/")
		if len(seg) != 3 {
			return nil
		}
		tenant, err := strconv.ParseInt(seg[0], 10, 64)
		if err != nil {
			return nil
		}
		body, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		out = append(out, ArchiveFile{tenant, seg[1], seg[2], len(body), sum(body)})
		return nil
	})
	slices.SortFunc(out, func(a, b ArchiveFile) int {
		return cmp.Or(cmp.Compare(a.Tenant, b.Tenant), cmp.Compare(a.Month, b.Month), cmp.Compare(a.Name, b.Name))
	})
	return out, err
}

type LeaveReport struct {
	Tenant int64         `json:"tenant"`
	Before []ArchiveFile `json:"before"`
	After  []ArchiveFile `json:"after"`
}

// LeaveArchive deletes the folder of one customer who leaves. The folder is found from the number alone, so
// no request text becomes part of a path, and no other customer's folder is touched.
func LeaveArchive(ctx context.Context, dir string, tenant int64) (LeaveReport, error) {
	rep := LeaveReport{Tenant: tenant}
	if tenant <= 0 {
		return rep, errors.New("the customer must be a number above zero")
	}
	var err error
	if rep.Before, err = ListArchive(dir); err != nil {
		return rep, err
	}
	if !slices.ContainsFunc(rep.Before, func(f ArchiveFile) bool { return f.Tenant == tenant }) {
		return rep, fmt.Errorf("%w: the archive has no folder for customer %d", ErrRefused, tenant)
	}
	if err := os.RemoveAll(filepath.Join(dir, strconv.FormatInt(tenant, 10))); err != nil {
		return rep, err
	}
	rep.After, err = ListArchive(dir)
	Note(ctx, fmt.Sprintf("deleted the archive folder of customer %d: %d files gone", tenant, len(rep.Before)-len(rep.After)))
	return rep, err
}

type ArchiveState struct {
	KeepDays int           `json:"keepDays"`
	Lines    int           `json:"lines"`   // lines in the database
	Exports  int           `json:"exports"` // confirmed export records
	Files    []ArchiveFile `json:"files"`
}

// ReadArchive answers what the archive page shows before and after a run: the database and the folder side by side.
func ReadArchive(ctx context.Context, pool *pgxpool.Pool, dir string) (ArchiveState, error) {
	st := ArchiveState{KeepDays: DefaultKeepDays}
	err := pool.QueryRow(ctx, "SELECT (SELECT count(*) FROM audit_log)::int, (SELECT count(*) FROM audit_export)::int").Scan(&st.Lines, &st.Exports)
	if err != nil {
		return st, err
	}
	st.Files, err = ListArchive(dir)
	return st, err
}
