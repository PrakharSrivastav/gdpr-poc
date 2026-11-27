.PHONY: demo up provision migrate check check-timing demo-unmarked go-demo gap1 gap2 retention audit-export audit-leave log-check kotlin-demo down

up:
	docker compose up -d --wait --build

demo:
	$(MAKE) down
	$(MAKE) up
	$(MAKE) provision
	$(MAKE) migrate
	@echo "Open http://127.0.0.1:55480   (make down stops everything)"

provision:
	scripts/provision.sh

migrate:
	scripts/migrate.sh

check:
	scripts/check.sh

demo-unmarked:
	scripts/demo-unmarked.sh

check-timing:
	scripts/check-timing.sh

go-demo:
	docker compose run --rm go-demo

gap1:
	docker compose run --rm go-demo gap1

gap2:
	docker compose run --rm go-demo gap2

# Deletion in time. A dry run by default: it reports and changes nothing. APPLY=1 deletes and strips for real. ASOF=YYYY-MM-DD is a demo aid that looks ahead so more rows fall due.
retention:
	docker compose run --rm go-demo retention $(if $(APPLY),-apply) $(if $(ASOF),-as-of $(ASOF))

# KEEP_DAYS is the keep period in days, counted from the line's own time; empty means the invented default of the job. TENANT is the customer who leaves.
audit-export:
	docker compose run --rm go-demo audit-export $(KEEP_DAYS)

audit-leave:
	docker compose run --rm go-demo audit-leave $(TENANT)

# Builds the image first, so the check is the one of the current code. Passes only when the repo is clean and the bad example fails.
log-check:
	scripts/log-check.sh

kotlin-demo:
	docker compose run --rm --build kotlin-demo

down:
	docker compose down -v
