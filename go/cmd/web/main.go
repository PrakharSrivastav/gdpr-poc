// Command web serves the page of scenes and the JSON endpoints behind it.
// It has no sign-in, runs schema changes and shows stored personal values in clear, so it is
// published on loopback only.
package main

import (
	"context"
	"embed"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"log"
	"net"
	"net/http"
	"net/url"
	"os"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"gdprpoc/internal/actions"
	"gdprpoc/internal/logcheck"
	"gdprpoc/internal/personal"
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
	storeURL      string
	keyPath       string
	archiveDir    string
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
	dbURL, migURL, dbDir, storeURL := get("DATABASE_URL"), get("MIGRATOR_URL"), get("DB_DIR"), get("USER_STORE_URL")
	keyPath, archiveDir := get("KEY_FILE"), get("ARCHIVE_DIR")
	if len(missing) > 0 {
		log.Fatalf("set these environment variables: %s", strings.Join(missing, ", "))
	}
	poolCfg, err := pgxpool.ParseConfig(dbURL)
	if err != nil {
		log.Fatalf("database pool: %v", err)
	}
	poolCfg.ConnConfig.Tracer = actions.Tracer{}
	pool, err := pgxpool.NewWithConfig(context.Background(), poolCfg)
	if err != nil {
		log.Fatalf("database pool: %v", err)
	}
	a := &app{pool: pool, migURL: migURL, dbDir: dbDir, storeURL: storeURL, keyPath: keyPath, archiveDir: archiveDir}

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
	mux.HandleFunc("POST /api/plain-go", a.asJSON(a.plainGo))
	mux.HandleFunc("GET /api/actors", a.asJSON(a.actors))
	mux.HandleFunc("POST /api/gap1/convert", a.asJSON(a.convert))
	mux.HandleFunc("POST /api/gap1/try-email", a.asJSON(a.tryEmail))
	mux.HandleFunc("GET /api/gap2", a.asJSON(a.gap2))
	mux.HandleFunc("POST /api/gap2/encrypt", a.asJSON(a.encrypt))
	mux.HandleFunc("POST /api/gap2/try-readable", a.asJSON(a.tryReadable))
	mux.HandleFunc("GET /api/trail", a.asJSON(a.trail))
	mux.HandleFunc("POST /api/trail/change", a.asJSON(a.trailChange))
	mux.HandleFunc("GET /api/archive", a.asJSON(a.archive))
	mux.HandleFunc("POST /api/archive/export", func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		a.asJSON(func(ctx context.Context) (any, error) { return a.export(ctx, q) })(w, r)
	})
	mux.HandleFunc("POST /api/archive/leave", func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		a.asJSON(func(ctx context.Context) (any, error) { return a.leave(ctx, q) })(w, r)
	})
	mux.HandleFunc("GET /api/retention", a.asJSON(a.retention))
	mux.HandleFunc("POST /api/retention/run", func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		a.asJSON(func(ctx context.Context) (any, error) { return a.retentionRun(ctx, q) })(w, r)
	})
	mux.HandleFunc("GET /api/gap3", a.asJSON(a.gap3))
	mux.HandleFunc("POST /api/gap3/search", func(w http.ResponseWriter, r *http.Request) {
		var in searchRequest
		if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4096)).Decode(&in); err != nil {
			http.Error(w, "the search is a JSON body with table, column, text and purpose", http.StatusBadRequest)
			return
		}
		a.asJSON(func(ctx context.Context) (any, error) { return a.search(ctx, in) })(w, r)
	})
	mux.HandleFunc("POST /api/gap3/log", a.asJSON(a.maskedLog))
	mux.HandleFunc("POST /api/gap3/check", a.asJSON(a.logCheck))
	mux.HandleFunc("POST /api/gap2/reveal", func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		a.asJSON(func(ctx context.Context) (any, error) { return a.reveal(ctx, q) })(w, r)
	})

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
		ctx := context.WithoutCancel(r.Context())
		var ran *actions.Recorder
		if r.Method == http.MethodPost {
			ctx, ran = actions.WithRecorder(ctx)
		}
		v, err := f(ctx)
		if err != nil {
			http.Error(w, err.Error(), http.StatusInternalServerError)
			return
		}
		if ran != nil {
			if v, err = withRan(v, ran.List()); err != nil {
				http.Error(w, err.Error(), http.StatusInternalServerError)
				return
			}
		}
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(v)
	}
}

// withRan adds what the request ran to its answer, which is always a JSON object.
func withRan(v any, ran []actions.Ran) (any, error) {
	raw, err := json.Marshal(v)
	if err != nil {
		return nil, err
	}
	var obj map[string]json.RawMessage
	if err := json.Unmarshal(raw, &obj); err != nil || obj == nil {
		return nil, fmt.Errorf("the answer of a button must be a JSON object (%v)", err)
	}
	if obj["ran"], err = json.Marshal(ran); err != nil {
		return nil, err
	}
	return obj, nil
}

// state is ready only when the migrations have run, so the page can tell "database not ready" from an error.
func (a *app) state(ctx context.Context) (any, error) {
	inv, err := actions.Inventory(ctx, a.pool)
	if err != nil {
		return nil, err
	}
	rows, err := a.pool.Query(ctx, "SELECT version FROM schema_migration ORDER BY version")
	if err != nil {
		return nil, err
	}
	applied, err := pgx.CollectRows(rows, pgx.RowTo[string])
	if err != nil {
		return nil, err
	}
	return map[string]any{"ready": true, "personalColumns": len(inv), "applied": applied}, nil
}

func (a *app) inventory(ctx context.Context) (any, error) {
	rows, err := actions.Inventory(ctx, a.pool)
	if err != nil {
		return nil, err
	}
	// Read from the catalogue each time, so the page shows the view as installed.
	var view string
	if err := a.pool.QueryRow(ctx, "SELECT pg_get_viewdef('personal_data_inventory'::regclass, true)").Scan(&view); err != nil {
		return nil, err
	}
	return map[string]any{"query": actions.InventoryQuery, "view": view, "rows": rows}, nil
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

func (a *app) plainGo(ctx context.Context) (any, error) {
	modes, err := actions.PlainStrings(ctx, a.pool)
	return map[string]any{"modes": modes}, err
}

type workOrderWho struct {
	ID          int64   `json:"id"`
	CreatedBy   *string `json:"createdBy"`
	ClosedBy    *string `json:"closedBy"`
	PerformedBy *string `json:"performedBy"`
}

func revealed(s interface {
	IsNull() bool
	Reveal() string
}) *string {
	if s.IsNull() {
		return nil
	}
	v := s.Reveal()
	return &v
}

// actors answers the work list from the catalogue, the count of values with an @ per actor column, and the
// stored values of the work orders: the actor columns created_by and closed_by AND the typed performed_by.
// The values are read with Reveal() so the scene can show what is stored: that is acceptable here because the
// data is invented and the page is on loopback only. The work order columns are named here because the
// scene contrasts a typed name with an actor; the conversion itself names none.
func (a *app) actors(ctx context.Context) (any, error) {
	counts, err := actions.ActorCounts(ctx, a.pool)
	if err != nil {
		return nil, err
	}
	rows, err := a.pool.Query(ctx, "SELECT id, created_by, closed_by, performed_by FROM work_order ORDER BY id")
	if err != nil {
		return nil, err
	}
	orders, err := pgx.CollectRows(rows, func(r pgx.CollectableRow) (workOrderWho, error) {
		var o workOrderWho
		var c, cl personal.Actor
		var p personal.Text
		if err := r.Scan(&o.ID, &c, &cl, &p); err != nil {
			return o, err
		}
		o.CreatedBy, o.ClosedBy, o.PerformedBy = revealed(c), revealed(cl), revealed(p)
		return o, nil
	})
	if err != nil {
		return nil, err
	}
	return map[string]any{"query": actions.ActorQuery, "columns": counts, "workOrders": orders}, nil
}

func (a *app) convert(ctx context.Context) (any, error) {
	return actions.ConvertActors(ctx, a.migURL, a.dbDir, a.storeURL)
}

func (a *app) tryEmail(ctx context.Context) (any, error) {
	return actions.TryEmail(ctx, a.migURL)
}

// gap2 answers what the gap 2 scenes read: the first row of every table with data about someone other than the
// user, the columns of the encrypted type with their counts, the masked list and the purposes.
func (a *app) gap2(ctx context.Context) (any, error) {
	stored, err := actions.StoredRows(ctx, a.pool)
	if err != nil {
		return nil, err
	}
	counts, err := actions.EncryptedCounts(ctx, a.pool)
	if err != nil {
		return nil, err
	}
	masked, err := actions.Masked(ctx, a.pool)
	if err != nil {
		return nil, err
	}
	return map[string]any{"query": actions.EncryptedQuery, "stored": stored, "columns": counts, "masked": masked, "purposes": actions.Purposes}, nil
}

func (a *app) encrypt(ctx context.Context) (any, error) {
	return actions.EncryptColumns(ctx, a.migURL, a.dbDir, a.keyPath)
}

func (a *app) tryReadable(ctx context.Context) (any, error) {
	return actions.TryReadable(ctx, a.migURL)
}

// reveal answers a refusal as 200 with a "refused" text: it is an expected answer, not a failure.
func (a *app) reveal(ctx context.Context, q url.Values) (any, error) {
	row, err := strconv.ParseInt(q.Get("row"), 10, 64)
	if err != nil {
		return map[string]string{"refused": "the row must be a number"}, nil
	}
	key, err := personal.LoadKey(a.keyPath)
	if err != nil {
		return nil, err
	}
	actions.Note(ctx, "read the key file in the key volume; the value is opened in the program, the database never sees the key")
	res, err := actions.Reveal(ctx, a.pool, key, q.Get("table"), q.Get("column"), row, q.Get("purpose"))
	if errors.Is(err, actions.ErrRefused) {
		return map[string]string{"refused": err.Error()}, nil
	}
	return res, err
}

// retention answers the rules as stored and the tables with marked fields and no rule. It reads only.
func (a *app) retention(ctx context.Context) (any, error) {
	rules, err := actions.RetentionRules(ctx, a.pool)
	if err != nil {
		return nil, err
	}
	none, kept, err := actions.RetentionGaps(ctx, a.pool)
	if err != nil {
		return nil, err
	}
	return map[string]any{"rules": rules, "noDecision": none, "keptElsewhere": kept, "placeholder": actions.StripPlaceholder}, nil
}

// retentionRun applies the rules for real. asOf is the demo aid; a bad date is answered as 200 with "refused", like reveal.
// The answer holds no value of a marked field: a run is no read event, and the page must not make one.
func (a *app) retentionRun(ctx context.Context, q url.Values) (any, error) {
	rep, err := actions.Retention(ctx, a.migURL, q.Get("asOf"), true)
	if errors.Is(err, actions.ErrRefused) {
		return map[string]string{"refused": err.Error()}, nil
	}
	// A table that failed leaves the tables before it committed: the page gets that report with the error.
	if err != nil && rep.Error != "" {
		return rep, nil
	}
	return rep, err
}

// gap3 answers what the page of the reads needs: the two fields of the demo with the mark the catalogue gives them
// now, the purposes and the user who acts.
func (a *app) gap3(ctx context.Context) (any, error) {
	fields, err := actions.SearchChoices(ctx, a.pool)
	if err != nil {
		return nil, err
	}
	return map[string]any{"fields": fields, "text": actions.SearchText, "purposes": actions.Purposes, "user": actions.DemoUser, "tenant": actions.DemoTenant}, nil
}

// searchRequest travels in the body: the text is personal data, and a URL reaches access logs and browser history.
type searchRequest struct {
	Table   string `json:"table"`
	Column  string `json:"column"`
	Text    string `json:"text"`
	Purpose string `json:"purpose"`
}

// search answers a refusal as 200 with a "refused" text, like reveal. The customer is the one of the demo user: a
// request cannot name another.
func (a *app) search(ctx context.Context, in searchRequest) (any, error) {
	res, err := actions.Search(ctx, a.pool, actions.DemoTenant, actions.DemoUser, in.Table, in.Column, in.Text, in.Purpose)
	if errors.Is(err, actions.ErrRefused) {
		return map[string]string{"refused": err.Error()}, nil
	}
	return res, err
}

func (a *app) maskedLog(ctx context.Context) (any, error) {
	lines, err := actions.MaskedLogging(ctx, a.pool)
	if err != nil {
		return nil, err
	}
	return map[string]string{"code": actions.MaskedLoggingCode, "lines": lines}, nil
}

// logCheck runs the build check on its bad example, which the binary carries.
func (a *app) logCheck(ctx context.Context) (any, error) {
	found, err := logcheck.CheckSource("bad.go", logcheck.BadExample)
	if err != nil {
		return nil, err
	}
	actions.Note(ctx, fmt.Sprintf("ran the log check on the example file bad.go: %d log calls flagged", len(found)))
	return map[string]any{"file": "bad.go", "source": string(logcheck.BadExample), "findings": found}, nil
}

// trail answers what the trail page reads: what a copy-everything trigger would store for one change (built in
// memory from a SELECT, nothing is written) and the newest line of the real trail.
func (a *app) trail(ctx context.Context) (any, error) {
	cp, err := actions.TrailIllustration(ctx, a.pool)
	if err != nil {
		return nil, err
	}
	last, err := actions.TrailLastLine(ctx, a.pool)
	if err != nil {
		return nil, err
	}
	return map[string]any{"copy": cp, "last": last}, nil
}

func (a *app) trailChange(ctx context.Context) (any, error) {
	return actions.ChangeContact(ctx, a.pool)
}

func (a *app) archive(ctx context.Context) (any, error) {
	return actions.ReadArchive(ctx, a.pool, a.archiveDir)
}

// export answers a bad keepDays as 200 with a "refused" text, like reveal.
func (a *app) export(ctx context.Context, q url.Values) (any, error) {
	days, err := strconv.Atoi(q.Get("keepDays"))
	if err != nil || days < 0 {
		return map[string]string{"refused": "keepDays must be a number of days, zero or more"}, nil
	}
	return actions.ExportTrail(ctx, a.migURL, a.archiveDir, days)
}

func (a *app) leave(ctx context.Context, q url.Values) (any, error) {
	tenant, err := strconv.ParseInt(q.Get("tenant"), 10, 64)
	if err != nil {
		return map[string]string{"refused": "the customer must be a number"}, nil
	}
	res, err := actions.LeaveArchive(ctx, a.archiveDir, tenant)
	if errors.Is(err, actions.ErrRefused) {
		return map[string]string{"refused": err.Error()}, nil
	}
	return res, err
}
