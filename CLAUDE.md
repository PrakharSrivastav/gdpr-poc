# CLAUDE.md

A proof of concept for data protection by design: PostgreSQL domain types mark personal data in an invented field-service app, and software reads the marks.
PostgreSQL, a Go demo with a page of 24 scenes, a user store, key and archive stand-ins and a Kotlin demo, all in Docker. How to run it: `README.md`.

## Commands

```bash
make demo            # fresh start, deletes the data
make up              # rebuild and restart, keeps data
make migrate         # apply new migrations
make check           # fail on a column with no decision
make demo-unmarked   # watch the check fail on a new column
make go-demo         # Go demo, exits 0 when all behaves
make kotlin-demo     # Kotlin demo
make gap1            # gap 1 job
make gap2            # gap 2 example
make audit-export    # export the trail to the archive volume; KEEP_DAYS=0 also deletes exported lines now
make audit-leave TENANT=1   # delete one customer's archive folder
make retention       # deletion in time; dry run unless APPLY=1; ASOF=YYYY-MM-DD looks ahead (demo aid)
make log-check       # build check for log calls
make check-timing    # time the check query
make down            # stop, deletes the data
(cd go && go vet ./...)   # needs a local Go toolchain; or run it in a golang container
```

## Rules and traps

- Public repository: no company, product, customer or person name, no real personal data, no secrets. No decision record, plan page or scene number cited in code or comments.
- `make demo` and `make down` delete the data, the key and the archive: ask before running one while someone uses the demo.
- An applied migration does not run again, so a changed migration needs `make demo`. A migration holds only objects inside its own schema; `db/provision.sql` holds the database, roles and grants.
- A file in `db/gap-fixes/` is not run by `make migrate`: the job applies it and records it in `schema_migration`. Its steps are separate transactions and a rerun finishes what is left.
- `ALTER DOMAIN ... VALIDATE CONSTRAINT` blocks writes on every table that uses the domain while it scans: see `TODO.md`.
- The page and Bootstrap are embedded in the web binary: an edit needs `make up`.
- Every scene must stop working when its mark is taken away: code names no table or column of the app where the catalogue could say it. The named exceptions are deliberate: the checks `TrailCheck`, `SearchCheck` and `StripCheck`, the team's decision `db/gap-fixes/gap2_record_decision.sql`, and the page reads `actors` and `gap2` in `go/cmd/web/main.go`, which show work orders and first rows.
- `CHECK_RULE` in `go/cmd/web/page.html` is a hand-written copy of `db/check/unmarked.sql`.
- The web demo has no sign-in and `/api/actors` and the reveal show stored values: keep it on loopback. The server refuses another Host, and a cross-site POST. No GET endpoint writes.
- The user store has no published port and logs counts only. Two of its users share one address on purpose: the gap 1 job must stop on it.
- The key is a file in the volume `gdpr_poc_keys`, mounted only in `web` and `go-demo`: never in the repo, the database or an environment variable. Only the gap 2 job makes it; a lost key is never replaced.
- An encrypted value is bound to table, column and row key: a renamed table or column, or a changed key, needs re-encryption. The database tests the shape of a stored value, not that it is ciphertext. The type change must come before the rule.
- `audit_log` refuses UPDATE and TRUNCATE by trigger, and a DELETE of a line no row of `audit_export` covers (error code `AU001`). Only the owner role records an export, so the export runs as `MIGRATOR_URL`.
- `Purposes` in `go/internal/actions/gap2.go` and the rules of `0007_read_events.sql` hold the same three purposes: change both together.
- A reveal writes its audit line before it decrypts, in one transaction. `TryEmail` skips a column that refuses with `AU001` (`audit_log.actor` is in the gap 1 work list).
- The actor of a trail line is `app.actor` (`setActor` in `go/internal/actions/trail.go`); unset gives `unknown`. The trigger `audit_row_change` needs a `tenant_id` column and a one-column bigint key, and is attached by hand to a new table.
- The archive volume `gdpr_poc_archive` is mounted only in `web` and `go-demo`. The export never rewrites a file, reads it back before it records it, and stops at a file with no record that differs from what it would write.
- `0007` adds the read rules NOT VALID and `0008_validate_read_rules.sql` validates them (writes go on). A search stops at 100 rows and says `truncated`. A read event is a line of `audit_log`: it holds record ids and a count, never the search text or a value. The search text travels in the request body, never in a URL.
- The log check matches method names, not types; its misses are in the package comment of `go/internal/logcheck`. The image build runs it, so a hit fails `docker compose build`.
- A table comment `retention=<how>` (on `audit_log`) lists a table as kept by another job. `0009_retention.sql` switches the trail trigger off while it makes the sample rows (demo only: needs table ownership).
- The gap jobs set the actors `job:gap1` and `job:gap2`, the deletion job `job:retention`. The Kotlin demo sets none.
- A retention rule is a row of `retention_rule`, changed only by its owner role. The job strips the marked fields except who-did-it ones, one transaction per table, holds back a row that another table points at, and shows a marked field only as "a value" or "empty". A NOT NULL text field gets `[removed]`, a NOT NULL JSON field `{}`; another NOT NULL type, a generated or key field is refused. A stripped row has no flag: one whose personal fields are all empty is not a candidate. Every period is invented.
- Every POST answer carries `ran`: the statements the request sent, recorded by `Tracer` on the connection (`go/internal/actions/ran.go`), with the database's reply and, for a refusal, only the SQLSTATE code and constraint name. It holds placeholders, never a stored value or an argument; a made-up test value written in a statement itself is shown (see the doc comment on `Ran` in `go/internal/actions/ran.go`); work that is not SQL is a plain line from `Note`. The page draws it as "What just ran" (`ranCard`) inside the frame of each scene that has a button, under the result. A job that opens a connection must use `connect` in that file, or its statements are not recorded.
- Wording on the page stays soft, never suggests careless design, and uses "customer" for what the database calls `tenant`.
- It is a prototype: no test suite, the proof is the commands above.

## Layout

| Path | Holds |
|---|---|
| `db/provision.sql`, `db/migrations/`, `db/gap-fixes/` | database and roles; schema; changes applied by the gap jobs |
| `db/check/`, `db/demo/` | the column check and its exceptions; the change used to try it |
| `go/cmd/web/` | the page (`page.html`, 24 scenes), its server, vendored Bootstrap in `static/` |
| `go/cmd/demo/` | command-line demo and the job commands |
| `go/cmd/userstore/` | stand-in for the user store |
| `go/cmd/logcheck/`, `go/internal/logcheck/` | the build check for log calls; `testdata/bad` is its bad example |
| `go/internal/actions/` | the jobs and checks: gap1, gap2, trail, archive, reads, retention |
| `go/internal/personal/` | marked value types, the key file, the stored form of an encrypted value |
| `kotlin/` | Kotlin demo |
| `scripts/` | shell scripts behind the `make` targets |
| `docker-compose.yml` | database, web, user store, key and archive volumes, demo programs |
