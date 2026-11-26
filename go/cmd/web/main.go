// Command web serves a one-page demo that runs the actions on request.
// It has no sign-in and can reveal data, so it is meant to be published on loopback only.
package main

import (
	"context"
	_ "embed"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"os"
	"sync"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"gdprpoc/internal/actions"
	"gdprpoc/internal/keyclient"
)

//go:embed page.html
var page []byte

const addr = ":8080"

// errNotYet marks a step whose earlier step has not run.
var errNotYet = errors.New("not allowed yet")

func env(k, def string) string {
	if v := os.Getenv(k); v != "" {
		return v
	}
	return def
}

type app struct {
	pool          *pgxpool.Pool
	keys          keyclient.Client
	migURL, dbDir string
	// One run at a time: a double click must not run a job twice.
	mu sync.Mutex
}

func main() {
	health := flag.Bool("health", false, "ask the running service whether it is up, then exit")
	flag.Parse()
	if *health {
		c := http.Client{Timeout: 2 * time.Second}
		res, err := c.Get("http://127.0.0.1" + addr + "/health")
		if err != nil || res.StatusCode != http.StatusOK {
			os.Exit(1)
		}
		return
	}

	pool, err := pgxpool.New(context.Background(), env("DATABASE_URL", "postgres://poc_app:local_dummy_app@db:5432/gdpr_poc"))
	if err != nil {
		log.Fatalf("database pool: %v", err)
	}
	a := &app{
		pool:   pool,
		keys:   keyclient.New(env("KEYS_URL", "http://keys:8200")),
		migURL: env("MIGRATOR_URL", "postgres://poc_migrator:local_dummy_migrator@db:5432/gdpr_poc"),
		dbDir:  env("DB_DIR", "../db"),
	}

	mux := http.NewServeMux()
	mux.HandleFunc("GET /health", func(http.ResponseWriter, *http.Request) {})
	mux.HandleFunc("GET /{$}", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.Write(page)
	})
	mux.HandleFunc("GET /state", a.state)
	mux.HandleFunc("POST /run/{action}", a.run)

	srv := &http.Server{Addr: addr, Handler: guard(http.NewCrossOriginProtection().Handler(mux)), ReadHeaderTimeout: 5 * time.Second}
	log.Printf("web demo on %s", addr)
	log.Fatal(srv.ListenAndServe())
}

// guard refuses every other Host, so a name that is made to resolve to loopback cannot reach the demo.
func guard(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Host != "127.0.0.1:55480" && r.Host != "localhost:55480" && !(r.URL.Path == "/health" && fromLoopback(r)) {
			http.Error(w, "host not allowed", http.StatusForbidden)
			return
		}
		w.Header().Set("Cache-Control", "no-store")
		// A framed page could trick a click into a reveal, and that request would be same-origin.
		w.Header().Set("Content-Security-Policy", "frame-ancestors 'none'")
		w.Header().Set("X-Content-Type-Options", "nosniff")
		next.ServeHTTP(w, r)
	})
}

func fromLoopback(r *http.Request) bool {
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	return err == nil && net.ParseIP(host).IsLoopback()
}

func (a *app) state(w http.ResponseWriter, r *http.Request) {
	var s struct {
		Minimised bool `json:"minimised"`
		Protected bool `json:"protected"`
	}
	var err error
	if s.Minimised, err = actions.Minimised(r.Context(), a.pool); err == nil {
		s.Protected, err = actions.Protected(r.Context(), a.pool)
	}
	if err != nil {
		http.Error(w, err.Error(), http.StatusServiceUnavailable)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	json.NewEncoder(w).Encode(s)
}

func (a *app) run(w http.ResponseWriter, r *http.Request) {
	run, ok := a.actions()[r.PathValue("action")]
	if !ok {
		http.NotFound(w, r)
		return
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	// A reload must not stop a job between its migration and the table rewrite.
	out, err := run(context.WithoutCancel(r.Context()))

	w.Header().Set("Content-Type", "text/plain; charset=utf-8")
	if err != nil {
		status := http.StatusInternalServerError
		if errors.Is(err, errNotYet) {
			status = http.StatusConflict
		}
		w.WriteHeader(status)
		if out != "" {
			out += "\n"
		}
		out += err.Error() + "\n"
	}
	io.WriteString(w, out)
}

type action func(context.Context) (string, error)

// after runs next only when the earlier step is done.
func (a *app) after(done func(context.Context, actions.Querier) (bool, error), first string, next action) action {
	return func(ctx context.Context) (string, error) {
		ok, err := done(ctx, a.pool)
		if err != nil {
			return "", fmt.Errorf("read the step state: %w", err)
		}
		if !ok {
			return "", fmt.Errorf("%w: run the %s first", errNotYet, first)
		}
		return next(ctx)
	}
}

func (a *app) actions() map[string]action {
	minimised := func(next action) action { return a.after(actions.Minimised, "cleanup job", next) }
	protected := func(next action) action { return a.after(actions.Protected, "encryption job", next) }
	return map[string]action{
		"about": func(ctx context.Context) (string, error) { return actions.AboutTheUser(ctx, a.pool) },
		"minimise": func(ctx context.Context) (string, error) {
			return actions.Minimise(ctx, a.pool, a.migURL, a.dbDir)
		},
		"userref": minimised(func(ctx context.Context) (string, error) {
			refused, err := actions.Refusals(ctx, a.pool)
			if err != nil {
				return "", fmt.Errorf("refusals: %w", err)
			}
			// The first two tries are the ones about the user reference.
			return actions.RefusalsText(refused[:2]), nil
		}),
		"prove": func(ctx context.Context) (string, error) {
			report, _, err := actions.ProveProtection(ctx, a.pool)
			return report, err
		},
		"protect": minimised(func(ctx context.Context) (string, error) {
			return actions.Protect(ctx, a.pool, a.migURL, a.dbDir, a.keys)
		}),
		"masked": protected(func(ctx context.Context) (string, error) {
			return actions.MaskedRead(ctx, a.pool, a.keys)
		}),
		"reveal": protected(a.reveal),
		"refusals": protected(func(ctx context.Context) (string, error) {
			refused, err := actions.Refusals(ctx, a.pool)
			if err != nil {
				return "", fmt.Errorf("refusals: %w", err)
			}
			out := actions.RefusalsText(refused)
			wrong, err := actions.WrongKey(ctx, a.pool, a.keys)
			if err != nil {
				return out, fmt.Errorf("wrong key: %w", err)
			}
			return out + wrong, nil
		}),
	}
}

func (a *app) reveal(ctx context.Context) (string, error) {
	req := actions.RevealRequest{ActorID: 9001, Table: "contact_person", Column: "phone_enc", RowID: 1, Purpose: "call_customer"}
	clear, err := actions.Reveal(ctx, a.pool, a.keys, req)
	if err != nil {
		return "", fmt.Errorf("reveal: %w", err)
	}
	out := fmt.Sprintf("user %d reveals %s.%s row %d: %s\n", req.ActorID, req.Table, req.Column, req.RowID, clear)
	audit, err := actions.AuditText(ctx, a.pool, 3)
	if err != nil {
		return out, fmt.Errorf("audit lines: %w", err)
	}
	return out + audit, nil
}
