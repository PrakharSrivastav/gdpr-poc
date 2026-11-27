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
make kotlin-demo     # the same idea in Kotlin; the first run downloads Gradle and takes a few minutes
make check-timing    # time of the check query
```

The web page with six scenes is at http://127.0.0.1:55480 (this computer only).

## Other commands

| Command | What it does |
|---|---|
| `make up` | build and start the containers again, keeps the data; needed after an edit of the page or the Go code |
| `make provision` | create the database, roles and schema (once) |
| `make migrate` | apply the migrations that are not applied yet; a migration that fails is not applied at all |

## Stop

```
make down    # stop and remove the containers and the data
```
