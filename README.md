# Marking personal data with PostgreSQL domains

A proof of concept with an invented field-service app and made-up data.
The idea is data protection by design: the team marks a column as personal data when it creates the column, with a PostgreSQL domain type such as `personal_text`, and notes whose data it is.
A text or JSON column without personal data carries the note `personal=no`.
Because the marks live in the database, software can read them, and a check reports any column that has no decision.

## What you need

Docker with the `compose` plugin, `make` and a POSIX shell. Nothing else is installed: Go and Kotlin build inside containers.

## Run it

```
make demo            # fresh start: deletes the demo data, builds, creates the database, applies the migrations
make check           # passes: every text, bytea and json column has a decision
make demo-unmarked   # adds a column with no decision, shows the check fail, undoes it
make go-demo         # Go demo: inventory, round trip, masked logging, the check; exits 0 when all behaves as expected
make gap1            # gap 1 job in three steps: add the rule "no value with an @", replace each e-mail in a who-did-it column by the user's id, validate the rule; prints a report
make gap2            # gap 2 example, one level on one kind: the identity number of a technician becomes encrypted; prints the type change, the counts, one value before and after, a reveal with its audit line and a refused purpose
make retention        # deletion in time: reads the rules of `retention_rule` and reports which rows are past their period, which would be deleted or stripped and which are held back; it is a dry run and changes nothing. `make retention APPLY=1` deletes and strips; `ASOF=2030-01-31` is a demo aid that looks ahead so more rows fall due
make audit-export     # the daily export of the trail of changes to the archive volume, run as the migration role; a line stays in the database for KEEP_DAYS days from its own time (default 90, an invented number) and is deleted then only if it is exported; KEEP_DAYS=0 deletes the exported lines at once
make audit-leave TENANT=1  # a customer leaves: delete that customer's folder from the archive
make log-check       # the build check for log calls: builds the image (the build runs the check), then runs it on the Go code (must pass), on a bad example (must give its six findings) and on an ok example (must pass); succeeds only when all three come out so
make kotlin-demo     # the same idea in Kotlin; the first run downloads Gradle and takes a few minutes; after make gap1 it also shows the database refusing an e-mail as createdBy
make check-timing    # time of the check query
```

The web page with fourteen scenes is at http://127.0.0.1:55480 (this computer only). Scenes 7 and 8 run the same conversion as `make gap1`. Scene 10 runs the same job as `make gap2`, and it can also reveal one value and try to save a readable one. Scene 11 changes a contact person and shows the line the trail writes. Scene 12 runs the same export as `make audit-export KEEP_DAYS=0` and the same folder deletion as `make audit-leave`. Scene 13 searches for a person, logs a marked value in every common form and runs the build check on the bad example; `make go-demo` shows the search event in its step 6. Scene 14 runs the same job as `make retention APPLY=1`, with an as-of date to choose; `make go-demo` shows a strip in its step 7.
The conversion asks a small stand-in for a user store (the `userstore` service) for the id of each e-mail. It is reachable only from inside the compose network.
Each step of `make gap1` is its own transaction. If the user store is stopped, or an e-mail belongs to two users, the job stops after the first step: the rule is in place (it only refuses new e-mails) and no stored value has changed. Start the store or fix the cause and run `make gap1` again: it finishes what is left. A run after the last step says it is already done.

Gap 2 shows how one decision is recorded and acted on. It decides nothing for other data: the level (readable, masked, encrypted) is the team's choice per kind of data.
The application encrypts with AES-256-GCM and the database never sees the key. The key is a file in the Docker volume `gdpr_poc_keys`, mounted only in the `web` and `go-demo` services: it is a stand-in for a managed key service. Docker puts the compose project name in front of the volume name, so in a folder named `gdpr-poc` the volume is `gdpr-poc_gdpr_poc_keys`; `docker volume ls` shows the name on your computer. Only `make gap2` makes the key, and never when encrypted values already exist. A reveal with no key file stops with a message: a lost key is never replaced. `make down` deletes the volume with the data, and `make demo` makes a new key.
Each encrypted value is bound to its table, column and row key: a stored value copied to another row or column does not decrypt there. A row whose key changes, or a renamed table or column, needs its values encrypted again.
Each step of `make gap2` is its own transaction, so a run that stops can be run again. A run after the last step says it is already done and writes no audit line.
The demo user of every reveal is `u-1001`, an id of the user store; the demo has no sign-in.

The trail of changes: a trigger writes one line for every change of a contact person, technician or work order into `audit_log`. The trigger asks the catalogue which fields are marked and lists those by name only; a table it is attached to needs a `tenant_id` column and a single-column bigint primary key. The application says who acts with `set_config('app.actor', '<user id>', true)` in the transaction; unset gives `unknown`.
The export writes each customer's new lines for each month (UTC) to a new CSV file under `<customer>/<yyyy-mm>/` in the Docker volume `gdpr_poc_archive` (mounted in `web` and `go-demo`, at `/archive`), reads the file back, compares the line count and the checksum, and only then records it in `audit_export`. The database refuses to delete a line of `audit_log` that no recorded export covers, and refuses every update and truncate. Only the role that owns `audit_export` can record an export, so the application role cannot make a line deletable; that role could still record a false one, and a real system gives the export its own role and keeps the archive where the application cannot write. A run with nothing new writes no file. A second export started while one runs says so and does nothing. If a run stops after it wrote a file and before it recorded it, the next run records that file when its checksum is the same as what it would write, and stops when it differs. If a file fails the read-back, no line is deleted, and the file stays for a person to look at: the next run stops at it.

A search of a marked field writes one line of `audit_log` (action `search`) in the transaction of the read: the user id, the customer, the table and column, the purpose (from a fixed list), the ids of the records found, their count and whether the search stopped at its cap of 100 rows (`truncated`). The search text and the values are not in it. A search of a field that is not marked writes nothing, and when the line cannot be written no row is returned. The line is in the same trail, so `make audit-export` exports and deletes it with the rest.
The build check (`go/cmd/logcheck`, standard library only) refuses a logging or printing call whose arguments call `Reveal()` or `Open(...)`. It runs in the image build, so `docker compose build` fails on a hit. It matches the method name, not the type, so it misses some calls and can flag an unrelated `Reveal()`; the package comment of `go/internal/logcheck` lists both. The search text travels in the body of the request, never in a URL.

Deletion in time: the period belongs to the record, not to a field. A row of `retention_rule` names a table, the column that holds the event that starts the clock (a timestamp; empty means the clock has not started), the period, and one ending: `delete` the row, or `strip` it, which empties every personal field in one statement and keeps the rest. All periods in the demo are invented. The job runs as the migration role with the actor `job:retention`, one transaction per table. The fields to strip come from the marks (every marked field except the who-did-it fields, which are ids of users who acted); a NOT NULL text field gets `[removed]`, a NOT NULL JSON field `{}`. A row that another table still points at is held back and reported, never cascaded. A row that is already stripped is not changed again, so a second run changes nothing. A table with marked fields and no rule is reported as "no decision yet" and left alone; the trail has no rule because its export keeps it. A strip keeps the record's pointers to other records, so a contact person still pointed at by a stripped work order stays held back until the team decides what releases it. Only the owner of `retention_rule` may change a rule, and a rule on a table with no marked field for the person the record is about, or on a table whose period another job keeps (such as the trail), is refused: a rule is a decision of the team, changed by a migration, not by the running application. A strip of a table with a marked field it cannot empty (generated, part of a key, NOT NULL with a rule on its type) is refused before any change. Each table is one statement in one transaction, fine here and not for a large table, which needs batches. A step that stops (a lock that is not released in 2 seconds, for example) rolls back its table, and the tables before it stay finished: the report so far and the error are printed, no row is half stripped, and the next run finishes what is left. `make retention` alone is a dry run: it does the work and rolls it back, so it takes the same locks and the same time as a real run. The report and the web answer say only whether a marked field holds a value, never the value.

## Other commands

| Command | What it does |
|---|---|
| `make up` | build and start the containers again, keeps the data; needed after an edit of the page or the Go code |
| `make provision` | create the database, roles and schema (once) |
| `make migrate` | apply the migrations that are not applied yet; a migration that fails is not applied at all |

## Stop

```
make down    # stop and remove the containers, the data and the key
```
