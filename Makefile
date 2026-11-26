.PHONY: demo up provision migrate minimise protect prove leftovers check check-timing demo-unmarked go-demo kotlin-demo down

up:
	docker compose up -d --wait --build

demo:
	$(MAKE) down
	$(MAKE) up
	$(MAKE) provision
	$(MAKE) migrate
	@echo "Open http://127.0.0.1:55480   (make down stops everything)"

minimise:
	docker compose run --rm go-demo minimise

protect:
	docker compose run --rm go-demo protect

prove:
	docker compose run --rm go-demo prove

leftovers:
	scripts/leftovers.sh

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

kotlin-demo:
	docker compose run --rm --build kotlin-demo

down:
	docker compose down -v
