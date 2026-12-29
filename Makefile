.PHONY: build test vet fmt run-user run-product run-order run-inventory run-payment run-notification frontend frontend-build up down logs migrate sqlc

build:
	go build ./...

test:
	go test ./...

vet:
	go vet ./...

fmt:
	gofmt -w .

run-user:
	go run ./cmd/user-service

run-product:
	go run ./cmd/product-service

run-order:
	go run ./cmd/order-service

run-inventory:
	go run ./cmd/inventory-service

run-payment:
	go run ./cmd/payment-service

run-notification:
	go run ./cmd/notification-service

up:
	docker compose up --build -d

down:
	docker compose down

logs:
	docker compose logs -f

# Migrations also run automatically at service startup; this target is
# for applying them manually against a local Postgres.
migrate:
	@for f in db/migrations/*.sql; do \
		echo "applying $$f"; \
		psql "$${DATABASE_URL:-postgres://oms:oms@localhost:5432/oms}" -f "$$f"; \
	done

# Regenerate internal/db from db/queries/*.sql (requires sqlc installed).
sqlc:
	sqlc generate

frontend:
	cd frontend && npm install && npm run dev

frontend-build:
	cd frontend && npm install && npm run build
