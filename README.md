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
make kotlin-demo     # the same idea in Kotlin; the first run downloads Gradle and takes a few minutes
make check-timing    # time of the check query
```

The web page with ten scenes is at http://127.0.0.1:55480 (this computer only). Scenes 7 and 8 run the same conversion as `make gap1`. Scene 10 runs the same job as `make gap2`, and it can also reveal one value and try to save a readable one.
The conversion asks a small stand-in for a user store (the `userstore` service) for the id of each e-mail. It is reachable only from inside the compose network.
Each step of `make gap1` is its own transaction. If the user store is stopped, or an e-mail belongs to two users, the job stops after the first step: the rule is in place (it only refuses new e-mails) and no stored value has changed. Start the store or fix the cause and run `make gap1` again: it finishes what is left. A run after the last step says it is already done.

Gap 2 shows how one decision is recorded and acted on. It decides nothing for other data: the level (readable, masked, encrypted) is the team's choice per kind of data.
The application encrypts with AES-256-GCM and the database never sees the key. The key is a file in the Docker volume `gdpr_poc_keys`, mounted only in the `web` and `go-demo` services: it is a stand-in for a managed key service. Docker puts the compose project name in front of the volume name, so in a folder named `gdpr-poc` the volume is `gdpr-poc_gdpr_poc_keys`; `docker volume ls` shows the name on your computer. Only `make gap2` makes the key, and never when encrypted values already exist. A reveal with no key file stops with a message: a lost key is never replaced. `make down` deletes the volume with the data, and `make demo` makes a new key.
Each encrypted value is bound to its table, column and row key: a stored value copied to another row or column does not decrypt there. A row whose key changes, or a renamed table or column, needs its values encrypted again.
Each step of `make gap2` is its own transaction, so a run that stops can be run again. A run after the last step says it is already done and writes no audit line.
The demo user of every reveal is `u-1001`, an id of the user store; the demo has no sign-in.

## Other commands

| Command | What it does |
|---|---|
| `make up` | build and start the containers again, keeps the data; needed after an edit of the page or the Go code |
| `make provision` | create the database, roles and schema (once) |
| `make migrate` | apply the migrations that are not applied yet; a migration that fails is not applied at all |
| `make kotlin-demo` | after `make gap1` it also shows the database refusing an e-mail as `createdBy` |

## Stop

```
make down    # stop and remove the containers, the data and the key
```
