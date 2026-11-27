# CLAUDE.md

A proof of concept for data protection by design: PostgreSQL domain types mark personal data in an invented field-service app, and software reads the marks.
PostgreSQL, a Go demo with a web page, a stand-in user store, a stand-in key volume and a Kotlin demo, all run in Docker.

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
- The key is a file in the volume `gdpr_poc_keys` (the compose project name is in front of it), mounted only in `web` and `go-demo`: never in the repo, the database or an environment variable. Only the gap 2 job makes it (`personal.CreateKey`); the reveal reads it (`personal.LoadKey`) and fails when it is missing.
- An encrypted value is bound to table, column and row key (AES-GCM additional data): a renamed table or column, or a changed key, needs re-encryption.
- The database tests the shape of a stored encrypted value, not that it is ciphertext. The type change in step a must come before the rule: a rule on the target type makes the change read every row.
- `audit_log` is append-only for the application by trigger (error code `AU001`); the owner role and a superuser can disable it. Every actor column of the app is in the gap 1 work list, so `TryEmail` skips a column with that code. A reveal writes the audit line before it decrypts, in one transaction.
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
| `go/cmd/web/` | slide page (10 scenes), its server and Bootstrap |
| `go/cmd/demo/` | command-line demo; `gap1` and `gap2` run the jobs |
| `go/cmd/userstore/` | local stand-in for the user store |
| `go/internal/actions/` | the jobs and checks |
| `go/internal/personal/` | Go personal data types, the key file and the stored form of an encrypted value |
| `kotlin/` | Kotlin demo |
| `scripts/` | shell scripts behind the `make` targets |
| `docker-compose.yml` | database, web demo, user store, key volume and demo programs |
