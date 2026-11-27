.PHONY: demo up provision migrate check check-timing demo-unmarked go-demo gap1 gap2 kotlin-demo down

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

kotlin-demo:
	docker compose run --rm --build kotlin-demo

down:
	docker compose down -v
