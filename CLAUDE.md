# CLAUDE.md

A proof of concept for data protection by design: PostgreSQL domain types mark personal data in an invented field-service app, and software reads the marks.
PostgreSQL, a Go demo with a web page, and a Kotlin demo, all run in Docker.

## Commands

```bash
make demo            # fresh start, deletes the data
make up              # rebuild and restart, keeps data
make migrate         # apply new migrations
make check           # fail on a column with no decision
make demo-unmarked   # watch the check fail on a new column
make go-demo         # Go demo, exits 0 when all behaves
make kotlin-demo     # Kotlin demo
make check-timing    # time the check query
make down            # stop and delete the data
(cd go && go vet ./...)   # needs a local Go toolchain
```

## Rules and traps

- Public repository: no company, product or person name, no real personal data, no secrets.
- `make demo` and `make down` delete the data: ask before running one while someone uses the demo.
- An applied migration does not run again, so a changed migration needs `make demo`.
- The page and Bootstrap are embedded in the web binary: an edit needs `make up`.
- The slide pseudocode (`CHECK_RULE` in `go/cmd/web/page.html`) is a hand-written copy of `db/check/unmarked.sql`.
- The web demo has no sign-in and runs schema changes: keep it on loopback.
- Wording on the slides stays soft and never suggests careless design.
- No decision record or plan page cited in code or comments.
- A migration holds only objects inside its own schema; `db/provision.sql` holds the database, roles and grants.
- It is a prototype: no test suite, the proof is the commands above.

## Layout

| Path | Holds |
|---|---|
| `db/provision.sql` | database, roles and grants |
| `db/migrations/` | schema, applied by `make migrate` |
| `db/check/` | the column check and its list of exceptions |
| `db/demo/` | the change used to try the check |
| `go/cmd/web/` | slide page, its server and Bootstrap |
| `go/cmd/demo/` | command-line demo |
| `go/internal/actions/` | the jobs and checks |
| `go/internal/personal/` | Go personal data types |
| `kotlin/` | Kotlin demo |
| `scripts/` | shell scripts behind the `make` targets |
| `docker-compose.yml` | database, web demo and demo programs |
