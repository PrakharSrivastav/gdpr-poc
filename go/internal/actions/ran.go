package actions

import (
	"context"
	"errors"
	"strings"
	"sync"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
)

// Ran is one thing a request did, in the order it did it: a statement with the database's reply, or a plain line
// for work that is not SQL. A statement keeps its placeholders and never holds an argument or a returned value;
// the one exception is a made-up test value written in the statement text itself (TryEmail, TryReadable).
type Ran struct {
	SQL   string `json:"sql,omitempty"`
	Line  string `json:"line,omitempty"`
	Reply string `json:"reply"`
	Error string `json:"error,omitempty"`
	Times int    `json:"times,omitempty"`
}

// Recorder collects what one request ran. It is carried in the context, so a job that opens its own connection
// is recorded too.
type Recorder struct {
	mu   sync.Mutex
	list []Ran
}

type (
	recorderKey struct{}
	entryKey    struct{}
)

func WithRecorder(ctx context.Context) (context.Context, *Recorder) {
	r := &Recorder{}
	return context.WithValue(ctx, recorderKey{}, r), r
}

func recorderOf(ctx context.Context) *Recorder {
	r, _ := ctx.Value(recorderKey{}).(*Recorder)
	return r
}

func (r *Recorder) add(e Ran) int {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.list = append(r.list, e)
	return len(r.list) - 1
}

// List answers the entries in order. An identical statement repeated in a row is one entry with its count.
func (r *Recorder) List() []Ran {
	r.mu.Lock()
	defer r.mu.Unlock()
	out := make([]Ran, 0, len(r.list))
	for _, e := range r.list {
		if n := len(out) - 1; n >= 0 && out[n].SQL == e.SQL && out[n].Line == e.Line && out[n].Error == e.Error {
			if out[n].Times == 0 {
				out[n].Times = 1
			}
			out[n].Times++
			if out[n].Reply != e.Reply {
				out[n].Reply = "differs per run"
			}
			continue
		}
		out = append(out, e)
	}
	return out
}

// Note records work that is not SQL, as one plain line. A line holds counts and names of things, never a value.
func Note(ctx context.Context, line string) {
	if r := recorderOf(ctx); r != nil {
		r.add(Ran{Line: line})
	}
}

// Tracer records every statement that a connection sends while the request asks for it. It sits on the
// connection, so it sees what the database receives, not a copy of it.
type Tracer struct{}

func (Tracer) TraceQueryStart(ctx context.Context, _ *pgx.Conn, d pgx.TraceQueryStartData) context.Context {
	r := recorderOf(ctx)
	if r == nil {
		return ctx
	}
	return context.WithValue(ctx, entryKey{}, r.add(Ran{SQL: strings.TrimSpace(d.SQL)}))
}

func (Tracer) TraceQueryEnd(ctx context.Context, _ *pgx.Conn, d pgx.TraceQueryEndData) {
	r := recorderOf(ctx)
	i, ok := ctx.Value(entryKey{}).(int)
	if r == nil || !ok {
		return
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	r.list[i].Reply = d.CommandTag.String()
	if d.Err != nil {
		r.list[i].Error = failure(d.Err)
	}
}

// failure names the error by its code and constraint only: the text of a database error can quote the value.
func failure(err error) string {
	if pgErr, ok := errors.AsType[*pgconn.PgError](err); ok {
		s := "SQLSTATE " + pgErr.Code
		if pgErr.ConstraintName != "" {
			s += ", constraint " + pgErr.ConstraintName
		}
		return s
	}
	return "failed with no answer from the database"
}

// connect opens a connection that the Tracer sees.
func connect(ctx context.Context, url string) (*pgx.Conn, error) {
	cfg, err := pgx.ParseConfig(url)
	if err != nil {
		return nil, err
	}
	cfg.Tracer = Tracer{}
	return pgx.ConnectConfig(ctx, cfg)
}
