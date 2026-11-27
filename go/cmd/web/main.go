// Command web serves the slide page and the JSON endpoints behind it.
// It has no sign-in and runs schema changes (in transactions it rolls back), so it is meant to be
// published on loopback only. It reveals no personal value today.
package main

import (
	"context"
	"embed"
	"encoding/json"
	"flag"
	"log"
	"net"
	"net/http"
	"os"
	"strings"
	"sync"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"gdprpoc/internal/actions"
)

//go:embed page.html
var page []byte

// static holds the vendored Bootstrap files, so the page needs no network.
//
//go:embed static
var static embed.FS

const addr = ":8080"

type app struct {
	pool          *pgxpool.Pool
	migURL, dbDir string
	// Jobs run one at a time: a second click waits for the first and then runs too.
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

	var missing []string
	get := func(k string) string {
		v := os.Getenv(k)
		if v == "" {
			missing = append(missing, k)
		}
		return v
	}
	dbURL, migURL, dbDir := get("DATABASE_URL"), get("MIGRATOR_URL"), get("DB_DIR")
	if len(missing) > 0 {
		log.Fatalf("set these environment variables: %s", strings.Join(missing, ", "))
	}
	pool, err := pgxpool.New(context.Background(), dbURL)
	if err != nil {
		log.Fatalf("database pool: %v", err)
	}
	a := &app{pool: pool, migURL: migURL, dbDir: dbDir}

	mux := http.NewServeMux()
	mux.HandleFunc("GET /health", func(http.ResponseWriter, *http.Request) {})
	mux.HandleFunc("GET /{$}", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.Write(page)
	})
	// One file at a time: a pattern for the folder would also list it.
	mux.Handle("GET /static/{file}", http.FileServerFS(static))
	mux.HandleFunc("GET /api/state", a.asJSON(a.state))
	mux.HandleFunc("GET /api/inventory", a.asJSON(a.inventory))
	mux.HandleFunc("GET /api/check/change", a.asJSON(a.change))
	mux.HandleFunc("POST /api/check/demo", a.asJSON(a.checkDemo))
	mux.HandleFunc("POST /api/mark-existing", a.asJSON(a.markExisting))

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
		w.Header().Set("Content-Security-Policy", "frame-ancestors 'none'")
		w.Header().Set("X-Content-Type-Options", "nosniff")
		next.ServeHTTP(w, r)
	})
}

func fromLoopback(r *http.Request) bool {
	host, _, err := net.SplitHostPort(r.RemoteAddr)
	return err == nil && net.ParseIP(host).IsLoopback()
}

// asJSON answers with the value as JSON, or with the error as text and status 500.
func (a *app) asJSON(f func(context.Context) (any, error)) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPost {
			a.mu.Lock()
			defer a.mu.Unlock()
		}
		// A reload must not stop a run between its steps.
		v, err := f(context.WithoutCancel(r.Context()))
		if err != nil {
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(v)
	}
}

// state is ready only when the migrations have run, so the page can tell "database not ready" from an error.
func (a *app) state(ctx context.Context) (any, error) {
	inv, err := actions.Inventory(ctx, a.pool)
	if err != nil {
		return nil, err
	}
	return map[string]any{"ready": true, "personalColumns": len(inv)}, nil
}

func (a *app) inventory(ctx context.Context) (any, error) {
	rows, err := actions.Inventory(ctx, a.pool)
	if err != nil {
		return nil, err
	}
	return map[string]any{"query": actions.InventoryQuery, "rows": rows}, nil
}

func (a *app) change(context.Context) (any, error) {
	sql, err := actions.DemoChange(a.dbDir)
	return map[string]string{"sql": sql}, err
}

func (a *app) checkDemo(ctx context.Context) (any, error) {
	return actions.CheckAfterDemoMigration(ctx, a.migURL, a.dbDir)
}

func (a *app) markExisting(ctx context.Context) (any, error) {
	return actions.MarkExisting(ctx, a.migURL)
}
