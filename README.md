# Marking personal data with PostgreSQL domain types

A proof of concept for data protection by design, with an invented field-service app and made-up data.
The team marks a column as personal when it creates the column, with a PostgreSQL domain type such as `personal_text`. A text or JSON column with no personal data says so with the note `personal=no`.
The marks live in the database, so software can read them: a check reports any column with no decision, and jobs act on the marked fields without naming a table or column.

## What you need

Docker with the `compose` plugin, `make` and a POSIX shell. Nothing else: Go and Kotlin build in containers. No account, secret or network service is needed beyond pulling the images. The only passwords are the local dummies in `docker-compose.yml` and `db/provision.sql`, for a throw-away database.

## Run it

```
git clone <this repository> && cd gdpr-poc
make demo
```

Then open http://127.0.0.1:55480. The page answers on this computer only. Use the **Next** button or the arrow keys.

## What you will see

The page has 24 scenes. Each scene gives what to press and look for, the result in plain words, a "What just ran" card for the buttons, and what the result means. The last column says which buttons change data; `make demo` puts the data back.

The database can be marked first. Code that writes its own SQL keeps working with plain strings (`make go-demo`, step 2). Code that checks its classes against the database at start-up needs one `@Column(columnDefinition = "personal_text")` per marked field in the same release, and the field may stay a String (`make kotlin-demo`, steps b and b2). A length limit on the old type stays with a rule on the column, and a rule on a type needs its conversion first: validating a rule on a type makes writes wait on every table that uses the type, while a rule on a column validates with writes going on.

| Scenes | Show | Buttons |
|---|---|---|
| 1 and 2 | The idea, the five gaps, and a table with no marks | none |
| 3 to 7 | The mark in five steps: the marking types, the same table with marks, what Go code needs, what Kotlin code needs, the caveats | **Try plain Go code on a marked field** (scene 5) runs in a transaction that is rolled back |
| 8 to 10 | One list of marked fields, the check on a new column, marking a table that holds rows | the check and the marking run on made-up changes and are rolled back or removed again |
| 11 to 13 | Gap 1, who did it: e-mails in who-did-it columns become user ids, and the rule refuses a new e-mail | **Convert the e-mails to ids** (scene 12) changes data |
| 14 to 16 | Gap 2, contact data of other people: three levels, then one level on one kind (an encrypted identity number) and its use | **Record the decision and encrypt** (scene 15) changes data; **Reveal one value** (scene 16) writes an audit line |
| 17 and 18 | The trail of changes and its archive | **Change a contact person**, **Run the daily export** and **A customer leaves** change data |
| 19 to 21 | Gap 3, logs: a recorded read, a marked value in a log line, the build check on log calls | **Search** (scene 19) writes an event |
| 22 and 23 | Gap 4, deletion in time: a period on the record, and the job | **Run the deletion job** (scene 23) deletes and strips rows |
| 24 | Where each gap stands, and what a mark cannot do | none |

## Commands

| Command | What it does | Data |
|---|---|---|
| `make demo` | fresh start: stops, deletes the data and the key, builds, creates the database, applies the migrations | deletes, then creates |
| `make up` | rebuilds and starts the containers; needed after an edit of the page or the Go code | keeps |
| `make provision` | creates the database, roles and schema (`make demo` runs it) | creates |
| `make migrate` | applies the migrations not applied yet | changes |
| `make check` | fails when a text, bytea or JSON column has no decision | none |
| `make demo-unmarked` | adds a column with no decision, shows the check fail, undoes it | none |
| `make check-timing` | times the check query | none |
| `make go-demo` | Go demo of the marks, seven steps; exits 0 when all behaves | none (rolled back) |
| `make kotlin-demo` | the same idea in Kotlin; the first run downloads Gradle and takes minutes | none (rolled back) |
| `make gap1` | gap 1 job: adds the rule, converts the e-mails in who-did-it columns to user ids, validates the rule | changes |
| `make gap2` | gap 2 example: encrypts the identity number of a technician, reveals one value, refuses a purpose not on the list | changes, makes the key |
| `make audit-export [KEEP_DAYS=n]` | exports the trail to CSV files in the archive; deletes the exported lines older than `n` days (`0` deletes them now) | writes files, deletes lines |
| `make audit-leave TENANT=n` | deletes the archive folder of customer `n` | deletes files |
| `make log-check` | the build check for log calls: passes on the Go code, finds six calls in the bad example | none |
| `make retention [APPLY=1] [ASOF=YYYY-MM-DD]` | deletion in time; a dry run unless `APPLY=1`; `ASOF` looks ahead so more rows fall due | `APPLY=1` deletes and strips |
| `make down` | stops the containers and deletes the data, the key and the archive | deletes |

`make gap1` and `make gap2` work in either order and can be run again: a run after the last step says it is already done.

## Try it yourself: take a mark away

Paste after `make demo`. The phone number of a contact person becomes plain text with the note `personal=no`, which says "this is not personal data":

```
scripts/psql.sh poc_migrator gdpr_poc -c "ALTER TABLE contact_person ALTER COLUMN phone TYPE text; COMMENT ON COLUMN contact_person.phone IS 'personal=no';"
scripts/psql.sh poc_app gdpr_poc -c "SELECT column_name FROM personal_data_inventory WHERE table_name = 'contact_person' ORDER BY 1"
make check
make go-demo
```

Expected:

1. The first command prints `ALTER TABLE` and `COMMENT`.
2. The list has seven columns and no `phone`: the list is read from the marks.
3. `make check` still passes: the note is a decision.
4. `make go-demo` stops in step 5 with `FAILED: trail: the trail line does not list the changed phone field as personal: is the mark on contact_person.phone gone?` The trail now copies the phone value, because nothing marks it. Gap 1 and the search, encryption and deletion jobs leave an unmarked field alone in the same way.

Run `make demo` to put the mark back.

## Reset and stop

`make demo` resets. `make down` stops everything. Both delete the demo's data, the encryption key and the archive: do not run either while someone else uses the demo.

## What it does not show

- A mark does not see values inside JSON or free text, does not prove that it is right (a person decides; the check only demands a decision), and does not reach logs, exports or backups by itself: software has to read it.
- Rows that already exist need a conversion job. A mark is a type in one database: another store needs its own way.
- Gap 2 shows one level on one kind; which level fits which data is the team's decision. Gaps 3 and 4 show one slice each; how one logging rule and one decision rule apply across all products is not shown.
- The data, the user store and the key service are invented stand-ins. Every period of deletion in time is invented: the real ones are not decided.
- The page has no sign-in, can reveal stored values, and is published on 127.0.0.1 only. Do not expose it.
- The Kotlin demo covers marks and the gap 1 rule only.

## For an AI assistant asked to run this

Run these from the repository folder, in this order. Each command exits 0 on success.

| Step | Command | Success looks like |
|---|---|---|
| 1 | `make demo` (deletes the demo data) | last line `Open http://127.0.0.1:55480   (make down stops everything)` |
| 2 | `curl -s http://127.0.0.1:55480/api/state` | JSON with `"ready":true` |
| 3 | `make check` | `CHECK OK: every text, bytea and json column has a personal type with a subject, or the note personal=no.` |
| 4 | `make go-demo` | last line starts `the other fields are the same as before` |
| 5 | `make gap1` (changes data) | last line `contact_person.created_by refused it: value for domain personal_actor violates check constraint "personal_actor_no_at"` |
| 6 | `make gap2` (changes data, makes a key) | last line `audit lines before: N, after: N` with the same N |
| 7 | `make retention APPLY=1` (changes data) | `Changed N rows. A second run changes nothing.` |
| 8 | `make down` (deletes everything) | exit 0, no container of the project left in `docker ps` |

Steps 5 to 7 are optional and work in any order. To show the page, tell the user the address and do not press its buttons for them: they change the demo's data. Deleting commands: `make demo`, `make down`, `make audit-export KEEP_DAYS=0`, `make audit-leave`, `make retention APPLY=1`. Nothing needs a secret or a network service beyond pulling the images; the first `make kotlin-demo` downloads Gradle.

## Layout

| Path | Holds |
|---|---|
| `db/provision.sql` | database, roles and grants |
| `db/migrations/` | schema, applied by `make migrate` |
| `db/gap-fixes/` | schema changes applied by the gap jobs |
| `db/check/` | the column check and its list of exceptions |
| `db/demo/` | the change used to try the check |
| `go/cmd/web/` | the page (24 scenes) and its server |
| `go/cmd/demo/` | the command-line demo and the jobs |
| `go/cmd/userstore/` | stand-in for the user store |
| `go/cmd/logcheck/`, `go/internal/logcheck/` | the build check for log calls |
| `go/internal/actions/` | the jobs and checks |
| `go/internal/personal/` | Go types for marked values, the key file, the stored form of an encrypted value |
| `kotlin/` | Kotlin demo |
| `scripts/` | shell scripts behind the `make` targets |
