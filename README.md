# Marking personal data with PostgreSQL domains

A proof of concept for one question:

> Can a PostgreSQL domain mark every column that holds personal data when the table is designed, so that
> (1) one catalogue query lists all personal-data columns,
> (2) a check fails the build when a column is unmarked, and
> (3) Go and Kotlin code can read the marks and act on them?

The answer from this prototype is yes for all three, with limits. See "What we learned".
On top of the marks it builds a cleanup of data that should not be stored, and protection: contact data encrypted with keys outside the database, a masked read, and a reveal that leaves an audit line.
A local web page walks through it. See "Run it", "Data minimisation" and "Protection".

The sample app is an invented field-service system: customers, contact persons, technicians and work orders.
All data is made up. All e-mail addresses end in `example.invalid`.

## The idea

GDPR Article 25 asks for data protection by design. The cheapest moment to say "this column holds personal data" is when the column is created.
A PostgreSQL domain is a named type on top of a base type. `personal_email` is a `text` that must look like an e-mail address.
The name is the mark. It lives in the database catalogue, so every tool can read it.

Naming rules:

- `personal_<kind>` for personal data: `personal_name`, `personal_free_text`, `personal_json`, `personal_actor_ref` (over `bigint`, the acting user as an id only),
  and one `bytea` domain per kind of contact or identity data: `personal_email_encrypted`, `personal_phone_encrypted`, `personal_address_encrypted`, `personal_national_id_encrypted`.
  The clear domains `personal_email`, `personal_phone` and `personal_address` exist only until the encryption job has run.
- `not_personal_<type>` for a column someone looked at and decided holds no personal data: `not_personal_text`, `not_personal_json`.
- A plain `text`, `varchar`, `bytea` or `jsonb` column means nobody decided. The check fails on it.

The type name says the kind of data. It does not say whose data it is or how long it is kept.
For that, every personal column carries a comment with two fields, written in the same migration:
`COMMENT ON COLUMN contact_person.email_enc IS 'subject=contact;retention=24m'` (`d` days, `m` months, `y` years).
A view, `personal_data_inventory`, parses the comments once, so Go and Kotlin run one simple query.

Cleaner option, not built: keep `subject` on the column and put the retention in a small `retention_policy(subject, period)` table.
Retention is then set once per subject instead of once per column, and cannot drift between columns. The comment is kept here because it was asked for, it needs no extra table, and the migration role may write it (answer 1).

## Layout

```
docker-compose.yml        PostgreSQL 18, the key service, plus go-demo and kotlin-demo (profile "demo")
Makefile                  one target per step below
db/provision.sql          database, roles, schema, grants. Run as the postgres superuser. Nowhere else.
db/migrations/            0001 domains, 0002 tables and sample rows, 0003 text to domain, 0004 inventory view,
                          0005 protected shape: encrypted domains and columns, app_user, audit_log,
                          0006 copies of the user's e-mail and IP address: a deliberate mistake for the demo
db/contract/              0007 drops the copies, 0008 drops the clear columns. Applied by the jobs, never by make migrate.
db/check/                 unmarked.sql (the check) and allowlist.txt (exceptions, with a reason each)
db/demo/                  unmarked_column.sql: a bad migration, kept outside db/migrations
scripts/                  psql wrapper, provision, migrate, check, demo-unmarked, leftovers, check-timing
go/                       Go module: cmd/demo, cmd/web (the page), cmd/keys (key service stand-in), internal/actions (one function per action)
kotlin/                   Gradle project, wrapper included, plain JDBC
```

Roles: `poc_migrator` is not the database owner and not a superuser. It may create objects only inside schema `field_service`.
`poc_app` reads and writes the tables. The passwords are local dummies.

## Run it

Needs only Docker (with the `compose` plugin) and a POSIX shell. `make` is optional: each target is one command from `Makefile`.
The database listens on `127.0.0.1:55439`, the page on `127.0.0.1:55480`. The key service has no published port.

### The page

```
make demo                # fresh start: removes old data and keys, then up, provision, migrate
```

Open <http://127.0.0.1:55480>. It shows five gaps one at a time, each with an excerpt from the law. Gaps 1 and 2 have buttons that run the real jobs against the database; gaps 3 to 5 are not built yet.
To start again, run `make demo`. To stop, run `make down`.

### The same steps in a terminal

```
make up                  # docker compose up -d --wait --build: database, key service, page
make provision           # as postgres: database, roles, schema, grants
make migrate             # as poc_migrator: db/migrations/*.sql in order
make prove               # fails (make prints Error 1): sample values can be read in clear
make minimise            # the cleanup job, then db/contract/0007
make protect             # the encryption job, then db/contract/0008. Refuses to run before make minimise.
make prove               # passes
make check               # green
make demo-unmarked       # green, then red after a bad migration, then green again
make go-demo             # needs make protect first
make kotlin-demo         # needs make protect first
make leftovers           # where clear e-mail addresses still lie on disk and in the server log
make check-timing        # cost of the check query
make down                # docker compose down -v: removes containers, the data volume and the keys
```

To regenerate the Go code after a schema change (development only, needs Go 1.26 or newer): `cd go && go tool sqlc generate`.

## Data minimisation

0006 makes every work order copy the e-mail and the IP address of the user who created it, although `created_by` already names the user by id.
The columns are marked correctly and `make check` is green: a mark says what a column holds, not whether it should exist. The inventory, filtered on `subject=user`, is where a person sees it.
`make minimise` reports what it is about to remove, applies 0007 and rewrites the table:

```
copies of a user's e-mail on work orders: 2, of which 2 equal the e-mail on the user's own record
IP addresses on work orders: 2 (no feature of this app reads them)
```

## Protection

**A record names a user by id only.** `work_order.created_by` and `audit_log.actor_id` are `personal_actor_ref` (over `bigint`) with a foreign key to `app_user`.
`make go-demo`, part 6, shows the refusals as the database words them:

```
an e-mail where a record names the user    -> invalid input syntax for type bigint: "dana.dispatcher@example.invalid"
an id that is no user                      -> insert or update on table "work_order" violates foreign key constraint "work_order_created_by_user"
a clear e-mail in an encrypted column      -> value for domain personal_email_encrypted violates check constraint "personal_email_encrypted_envelope"
an e-mail ciphertext in a phone column     -> value for domain personal_phone_encrypted violates check constraint "personal_phone_encrypted_envelope"
a change of an audit line                  -> audit_log is append-only: UPDATE refused
a removal of audit lines                   -> audit_log is append-only: DELETE refused
```

**Keys outside the database.** `go/cmd/keys` is a local stand-in for a cloud key service. It holds one AES-256-GCM key per kind (e-mail, phone, address, national id) in its own volume, creates them on the first start, and only encrypts and decrypts.
An e-mail ciphertext whose header is changed to "phone" does not open with the phone key: `cipher: message authentication failed`. After `docker compose restart keys` the stored values still decrypt.

**The encryption job** (`make protect`). A migration cannot encrypt, because the key is outside the database. So the change has three steps: 0005 adds the encrypted columns, the job fills them and empties the clear ones, and 0008 drops the clear columns and domains.
The job finds the columns through the inventory. 0008 refuses to run while a clear value is left. The job also refuses to start before `make minimise`: the clear e-mail domain cannot be dropped while a copy column uses it. The job ends with `VACUUM (FULL)`, because an update leaves the old row version in the table file.

**Proof.** `make prove` reads every row and column of every table with the application's database login, and looks for the sample values as text and as hex. It does not read the table files, the write-ahead log or backups; see `make leftovers`. On a fresh database:

```
e-mail address  @example.invalid   rows with a clear value: app_user=2 contact_person=3 technician=2 work_order=2
phone number    +00 555 01         rows with a clear value: contact_person=2 work_order=1
home address    Fictional Road     rows with a clear value: technician=1
home address    Imaginary Lane     rows with a clear value: technician=1
national id     FAKE-ID            rows with a clear value: technician=2
IP address      192.0.2.           rows with a clear value: work_order=1
IP address      203.0.113.         rows with a clear value: work_order=1
```

After both jobs only `phone number ... work_order=1` is left: a number inside the JSON column `work_order.extra`.
The national ids were in clear before the job although their domain was already named "encrypted": a name alone enforces nothing.

**Masked read.** Part 7 (Kotlin: 5) lists contact persons as `***` or `-`. It selects only whether a value is on file. The decrypt counter of the key service is the same before and after.

**Reveal.** Part 8 (Kotlin: 6) writes and commits the audit line, then decrypts. If the line cannot be written, no value comes back. The purpose comes from a fixed list; "just curious" is refused by the database. A line looks like this, and no column of it can hold the value:

```
audit #1 2026-11-26T12:01:30Z actor=9001 reveal contact_person.phone_enc row=1 purpose=call_customer
```

## What we learned

Every answer below comes from a command that was run on PostgreSQL 18, Go 1.26 with sqlc 1.31.1 and pgx 5.13, and JDK 21 and 25 with pgjdbc 42.7.8.

### 1. Can a non-owner, non-superuser migration role create domains, use them and write COMMENT ON COLUMN?

Yes. `make migrate` runs every file in `db/migrations` as `poc_migrator`. Phase 1 output:

```
apply  0001_domains.sql
apply  0002_tables.sql
apply  0003_text_to_domain.sql
apply  0004_inventory_view.sql
```

The role is not powerful (`select rolsuper, rolcreaterole, rolcreatedb ...` gives `f|f|f`; the database owner is `postgres`).
It has no right outside its schema:

```
ERROR:  permission denied for database gdpr_poc          (create schema x)
ERROR:  permission denied to create extension "pgcrypto"
ERROR:  permission denied for schema public              (create table public.t)
ERROR:  permission denied to create role
```

The same role also creates the trigger and its function in 0005, and drops columns and domains in 0007 and 0008.
The comment is readable by the application role: `subject=contact;retention=24m`.
The application role cannot change it: `ERROR:  must be owner of relation contact_person`.
Because the migration role owns the tables it creates, it also owns their column comments. No extra grant is needed.

### 2. What does sqlc generate for a domain column, and can a domain map to a named Go type?

Without overrides sqlc generates `interface{}` for every domain column (`FullName interface{}`, `Email interface{}`, `NationalIDEnc interface{}`).
A domain is not a known type to it. An override per domain works: in `go/sqlc.yaml`, `db_type: "personal_email"` with `go_type: gdprpoc/internal/personal.Email`.
Result in `internal/db/models.go` (each ciphertext kind has its own Go type):

```
FullName personal.Name
Notes *personal.FreeText          (nullable column: pointer)
EmailEnc personal.EmailEncrypted  (nil means no value)
NationalIDEnc personal.NationalIDEncrypted
```

The types in `go/internal/personal` mask themselves: `String()` and `LogValue()` return `***`. The raw value needs `Reveal()`.
Limits found:

- sqlc stops on 0004 (`relation "pg_attribute" does not exist`), because the view reads the system catalogue. `sqlc.yaml` lists every migration and contract file except 0004 as schema. It does follow `ADD COLUMN`, `DROP COLUMN` and `DROP DOMAIN`.
- sqlc ignores `ALTER COLUMN ... TYPE <domain>`. The columns changed in 0003 stayed `pgtype.Text`. The one that still exists, `legacy_comment`, has a `column:` override.
- A domain over `jsonb` cannot use `[]byte` as its Go type. pgx does not know the domain, so it sends `[]byte` as bytea text: `ERROR: invalid input syntax for type json (SQLSTATE 22P02)`. `string` works. A domain over `bytea` works with `[]byte`.
- Overrides must be written per domain, nullable and not nullable. A new domain without an override silently becomes `interface{}`.

### 3. What does JDBC report for a domain column?

The result set hides the domain. The database metadata shows it. From `make kotlin-demo`:

```
ResultSetMetaData:  contact_person.email_enc  getColumnTypeName=bytea  getColumnType=-2  getColumnClassName=[B
DatabaseMetaData:   contact_person.email_enc  TYPE_NAME=personal_email_encrypted  DATA_TYPE=2001  SOURCE_DATA_TYPE=-2
```

So a query result says `bytea` (or `text`), and the code cannot see the mark there. `DatabaseMetaData.getColumns` gives the domain name, type 2001 (DISTINCT) with the source type.
In practice the Kotlin code reads the marks from the inventory view, not from result metadata. Reading and writing works with the ordinary `getString`, `setString`, `getBytes`, `setBytes`.

### 4. Does changing an existing text column to a domain rewrite the table?

Without a CHECK: no. With a CHECK: yes. Migration 0003 compares `pg_relation_filenode` before and after (a rewrite creates a new file):

```
NOTICE:  REWRITE-TEST domain without CHECK: relfilenode before=16435 after=16435 rewritten=f
NOTICE:  REWRITE-TEST domain with CHECK:    relfilenode before=16435 after=16496 rewritten=t
```

Plan a table rewrite (and a table lock for its duration) for every column moved to a domain that has a constraint. The file numbers differ per run; the `f` and `t` do not.
Existing rows must pass the CHECK, or the migration fails.

### 5. How is an encrypted column marked, and does the check treat it right?

A domain over `bytea` per kind, for example `personal_email_encrypted`. Its CHECK requires the header the key service writes for that kind, and a minimum length.
So the database refuses clear text and ciphertext of another kind. It cannot verify that the bytes after the header are ciphertext.
`ADD CONSTRAINT ... NOT VALID` on a domain checks new values at once and leaves old rows until `VALIDATE CONSTRAINT`; 0005 and 0008 use that around the job.
The inventory lists these columns like any other. A bare `bytea` is flagged. After `ALTER TABLE technician ADD COLUMN raw_blob bytea` the check prints:

```
technician.raw_blob : UNMARKED: type bytea is not a domain
```

The same run flags `jsonb`, `varchar`, `text[]`, a domain with a foreign name (`UNKNOWN DOMAIN: my_text`) and a `personal_*` domain whose column lacks the comment (`NO SUBJECT/RETENTION COMMENT on personal_x`).

### 6. What stays uncovered

- A column that holds personal data but has the wrong mark, or `not_personal_text` on a column that is personal. The mark is a human decision.
- Types the check does not look at. `ALTER TABLE work_order ADD COLUMN approved_by bigint` and `ADD COLUMN birth_date date` both give `CHECK OK`. Only text-like, `bytea`, `json` and `jsonb` columns, and arrays of them, are checked.
- Content inside `personal_free_text`, `personal_json` and `not_personal_json`: names typed into a notes field, keys inside a JSON document. The domain marks the whole column, not its parts. These columns are not encrypted.
- Names are not encrypted. Only contact data and national ids are.
- The key service stand-in does not authenticate its caller. Whoever reaches it, with a ciphertext, decrypts without an audit line. The audit line is a rule of the reveal function, not of the key service.
- The keys sit unwrapped in a Docker volume. There is no rotation, no backup and no per-person key. Whoever controls the Docker host has both volumes.
- A ciphertext is not bound to its row: one copied to another row of the same kind still decrypts.
- No search by e-mail or phone: each encryption gives different bytes. That would need a keyed hash column.
- No access control on who may reveal. The actor id is a value the caller passes; there is no sign-in.
- The audit table is append-only for the application role. The migration role owns the table and can drop the trigger; a superuser can do anything.
- Old clear values after the encryption job. `make leftovers` shows no clear e-mail in the rewritten table files or the planner statistics, but one write-ahead log file still holds one. Backups taken earlier are not looked at.
- The PostgreSQL server log prints clear values from refused statements, for example the e-mail in `invalid input syntax for type bigint`.
- Logs, files, backups, caches, search indexes, analytics exports, and any copy of a value outside the database. A mark on the column does not follow the value.
- Go: `slog` with the JSON handler prints a whole struct through `encoding/json`, which ignores `String()` and `LogValue()`. Demo output D shows the leak: names and notes in clear, contact data as ciphertext. Pass fields as separate attributes, or log through the catalogue-driven mask (demo output A).
- The retention hook assumes a `created_at` column in each table. That is a convention of this schema, not something the catalogue states.

### 7. What does the check cost?

One catalogue query over the 44 columns of the protected schema.
`make check-timing` runs it 200 times in one session as the application role:

```
runs=200 average=1.904 ms max=6.424 ms
```

The cost grows with the number of columns in the schema, not with the number of rows. Starting `psql` inside the container takes longer than the query.

## The demos

`make demo-unmarked` shows both outcomes of the check:

```
== 1. check on the real schema ==
CHECK OK: every text, bytea and json column carries a mark.
== 2. check after db/demo/unmarked_column.sql (applied, then rolled back) ==
CHECK FAILED. Columns without a decision:
  contact_person.nickname : UNMARKED: type text is not a domain
exit code: 1
== 3. check again: the demo column is gone ==
CHECK OK: every text, bytea and json column carries a mark.
```

The check is `db/check/unmarked.sql`. `scripts/check.sh` runs it and exits non-zero on any row. Exceptions go in `db/check/allowlist.txt`, one line each with a reason.
In a build pipeline, run `scripts/migrate.sh` against a throw-away database and then `scripts/check.sh`.

`make go-demo` and `make kotlin-demo` print labelled parts. Parts 1 to 4 are the same in both:

1. The inventory: every personal-data column with table, column, domain, subject and retention, from the catalogue.
2. Encrypt, insert, read back and decrypt through the generated code (Go) or JDBC (Kotlin). The transaction is rolled back.
3. Logging driven only by the marks. The log code names no column; the inventory decides what is masked.
4. A second hook driven only by the catalogue. 4a: everything we hold about one `contact_person`, with SELECT statements generated from the inventory and from the foreign keys in the catalogue. 4b: the columns whose rows are older than the retention in their mark. The count is executed. The erase statement is printed and not executed.
5. Go: the unmarked-column check, run from Go against the same SQL file, on the real schema and after the demo migration.
6. Go: what the database and the key service refuse.
7. Go (Kotlin 5): masked read.
8. Go (Kotlin 6): reveal and audit line. Each run adds lines to `audit_log`.

In Go, each action is one function in `go/internal/actions` that returns its result. `cmd/demo` only calls and prints.

## Not in this prototype

No tests, CI, deployment, sign-in, or access control on who may read personal columns. Deletion by retention is only counted.
The check allows what a person writes in the allow-list. Review changes to that file like code.
