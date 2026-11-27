# CLAUDE.md

A proof of concept for data protection by design: PostgreSQL domain types mark personal data in an invented field-service app, and software reads the marks.
PostgreSQL, a Go demo with a web page, a stand-in user store, a stand-in key volume, a stand-in archive volume and a Kotlin demo, all run in Docker.

## Commands

```bash
make demo            # fresh start, deletes the data
make up              # rebuild and restart, keeps data
make migrate         # apply new migrations
make check           # fail on a column with no decision
make demo-unmarked   # watch the check fail on a new column
make go-demo         # Go demo, exits 0 when all behaves
make gap1            # gap 1 job: add the rule, convert e-mails in who-did-it columns to user ids, validate the rule
make gap2            # gap 2 example: record the decision, encrypt the identity number, reveal, refuse
make retention        # deletion in time: a dry run (reports, changes nothing); APPLY=1 deletes and strips; ASOF=YYYY-MM-DD looks ahead (demo aid)
make audit-export     # daily export of the trail to the archive volume as the migration role; KEEP_DAYS=0 also deletes the exported lines at once
make audit-leave TENANT=1  # delete one customer's folder from the archive
make log-check       # build check for log calls: passes on the Go code and the ok example, gives exactly the known findings on the bad example
make kotlin-demo     # Kotlin demo
make check-timing    # time the check query
make down            # stop and delete the data
(cd go && go vet ./...)   # needs a local Go toolchain; or run it in a golang container
```

## Rules and traps

- Public repository: no company, product, customer or person name, no real personal data, no secrets.
- `make demo` and `make down` delete the data and the key: ask before running one while someone uses the demo.
- An applied migration does not run again, so a changed migration needs `make demo`.
- A file in `db/gap-fixes/` is not run by `make migrate`: the job applies it and records it in `schema_migration`. The job's steps are separate transactions and a rerun finishes what is left.
- `ALTER DOMAIN ... VALIDATE CONSTRAINT` blocks writes on every table that uses the domain while it scans: see `TODO.md`.
- The page and Bootstrap are embedded in the web binary: an edit needs `make up`.
- The slide pseudocode (`CHECK_RULE` in `go/cmd/web/page.html`) is a hand-written copy of `db/check/unmarked.sql`.
- The job in `go/internal/actions/gap1.go` names `tenant_id`, `schema_migration` and the inventory view, and no table or column of the app: the catalogue lists them. Keep it so.
- `/api/actors` reveals stored values and the web demo has no sign-in: keep it on loopback.
- The user store has no published port and logs counts only, never an e-mail. Two of its users share one address on purpose: the job must stop on it.
- The job in `go/internal/actions/gap2.go` names no table or column of the app: the catalogue lists the columns of the type `personal_national_id`, and the primary key comes from the catalogue. It names `tenant_id` (audit line) like gap 1. `db/gap-fixes/gap2_record_decision.sql` names the table and column on purpose: it is the team's decision.
- The deletion rules are rows of `retention_rule` (`0009_retention.sql`): table, start column (timestamptz), period, ending `delete` or `strip`, reason. A trigger refuses a rule whose table or start column does not exist, a table with no marked field for the person the record is about, a table with a `retention=` comment, and every change by a role that is not the table owner. Every period is invented: the law and the customer agreement set the real ones.
- The job `Retention` (`go/internal/actions/retention.go`) runs as `MIGRATOR_URL` with actor `job:retention`, one transaction per table, `lock_timeout` 2 s. It names no table or column of the app: fields to strip come from the inventory (all marked fields except `personal_actor`, which are ids of users who acted), pointers from the catalogue. A dry run does the work and rolls it back (same locks and time); the web button applies. A failed table leaves the tables before it committed: the report so far comes back with the error. The report and the web answer show a marked field only as "a value" or "empty". `StripCheck` names `work_order` on purpose, like `TrailCheck`.
- A stripped row has no flag: a row whose personal fields are all empty is not a candidate, so a second run changes nothing. A NOT NULL text field gets `[removed]`, a NOT NULL JSON field `{}`; another NOT NULL type, a generated or key field, or a NOT NULL field whose type has a rule refuses the strip of that table before any change. A row that another table points at is held back, never cascaded; a strip keeps its own pointers.
- A table with marked fields and no rule is reported as "no decision yet" and left alone; a table comment `retention=<how>` (on `audit_log`) lists it as kept by another job. `0009_retention.sql` switches the trail trigger off while it makes the sample rows (demo only: it needs table ownership and holds back writes until the migration ends).
- The key is a file in the volume `gdpr_poc_keys` (the compose project name is in front of it), mounted only in `web` and `go-demo`: never in the repo, the database or an environment variable. Only the gap 2 job makes it (`personal.CreateKey`); the reveal reads it (`personal.LoadKey`) and fails when it is missing.
- An encrypted value is bound to table, column and row key (AES-GCM additional data): a renamed table or column, or a changed key, needs re-encryption.
- The database tests the shape of a stored encrypted value, not that it is ciphertext. The type change in step a must come before the rule: a rule on the target type makes the change read every row.
- `audit_log` refuses UPDATE and TRUNCATE by trigger, and a DELETE of a line that no row of `audit_export` covers (error code `AU001`). Only the owner role can insert into `audit_export`, so the export runs as `MIGRATOR_URL`; the owner role and a superuser can disable the triggers, and the owner can record an export no file stands behind. Every actor column of the app is in the gap 1 work list, so `TryEmail` skips a column with that code. A reveal writes the audit line before it decrypts, in one transaction.
- The trigger function `audit_row_change` (`0006_audit_trail.sql`) is on `contact_person`, `technician` and `work_order`. It asks `personal_data_inventory` which fields are marked (for a partition, the top parent): those are listed by name only, the others with old and new value. It names no table or column of the app except `tenant_id`. A new table needs the trigger attached; TRUNCATE of an app table writes no line. Its limits are in the comment above it. `TrailCheck` names `phone` on purpose, so it fails when that mark is gone.
- The actor of a trail line is the transaction-local setting `app.actor` (`setActor` in `go/internal/actions/trail.go`); unset gives `unknown`. The gap jobs set `job:gap1` and `job:gap2`. The Kotlin demo sets none.
- The archive volume `gdpr_poc_archive` (`/archive`) is mounted only in `web` and `go-demo`. The export job (`ExportTrail`) never rewrites a file, reads each file back before it records it, and takes a session advisory lock (a second run does nothing and exits 0). The keep period is invented and counts from the line's own time; the month folder is UTC. A file with no record that differs from what the run would write stays in the archive and stops the next run until a person has looked at it.
- A read event is a line of `audit_log` in the same trail, so it is exported and deleted with it. `Search` (`reads.go`) writes one in the transaction of the read when the catalogue marks the field, none when it does not, and returns no row when the line cannot be written. The line holds record ids and a count, never the text or a value. It names no table or column of the app: the catalogue decides. `SearchCheck` names `full_name` on purpose, so it fails when that mark is gone. The purpose list (`Purposes`) and the rules of `0007_read_events.sql` hold the same three purposes; a rule is false, not NULL, on an empty purpose or detail. 0007 adds the rules NOT VALID and `0008_validate_read_rules.sql` validates them (SHARE UPDATE EXCLUSIVE, writes go on); `row_id` is empty only for a search. A search stops at 100 rows and says `truncated` in the answer and the event. The search text travels in the request body, never in a URL.
- The log check refuses a logging or printing call whose arguments call `Reveal()` or `Open(...)`. It matches method names, not types: its misses and false alarms are in the package comment of `go/internal/logcheck` (`TODO.md` has the fix). The image build runs it, so a hit fails `docker compose build`; `make log-check` also runs the bad example (exact count) and the ok example; the web page runs it on the embedded bad example.
- No GET endpoint writes to the database (`/api/trail` builds its illustration in memory).
- Wording on the slides stays soft and never suggests careless design.
- No decision record or plan page cited in code or comments.
- A migration holds only objects inside its own schema; `db/provision.sql` holds the database, roles and grants.
- It is a prototype: no test suite, the proof is the commands above.

## Layout

| Path | Holds |
|---|---|
| `db/provision.sql` | database, roles and grants |
| `db/migrations/` | schema, applied by `make migrate` |
| `db/gap-fixes/` | schema changes applied by the gap jobs |
| `db/check/` | the column check and its list of exceptions |
| `db/demo/` | the change used to try the check |
| `go/cmd/web/` | slide page (14 scenes), its server and Bootstrap |
| `go/cmd/demo/` | command-line demo; `gap1`, `gap2`, `retention`, `audit-export` and `audit-leave` run the jobs |
| `go/cmd/userstore/` | local stand-in for the user store |
| `go/internal/actions/` | the jobs and checks; `trail.go` the trail of changes, `archive.go` the export and the archive, `reads.go` the search event, `retention.go` the deletion job |
| `go/internal/logcheck/`, `go/cmd/logcheck/` | the build check for log calls and its command; the bad example is in `testdata/bad`, which the Go build ignores |
| `go/internal/personal/` | Go personal data types, the key file and the stored form of an encrypted value |
| `kotlin/` | Kotlin demo |
| `scripts/` | shell scripts behind the `make` targets |
| `docker-compose.yml` | database, web demo, user store, key and archive volumes and demo programs |
