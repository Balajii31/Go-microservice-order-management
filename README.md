# Event-Driven E-Commerce Order Management System

A portfolio-grade backend system in **Go** demonstrating microservices,
event-driven architecture (RabbitMQ), caching (Redis), PostgreSQL
transactions, JWT auth, idempotency, Docker Compose, and CI/CD.

> **Status: Phase 1 complete** — core services (user, product, order)
> with auth, catalogue, and transactional, idempotent order creation.
> Phase 2 adds RabbitMQ events and consumers; see Roadmap.

## Architecture

```mermaid
flowchart LR
    Client([Client / React - Phase 3])
    subgraph Services
        U[user-service :8081]
        P[product-service :8082]
        O[order-service :8083]
    end
    DB[(PostgreSQL)]
    R[(Redis - Phase 2 cache)]
    MQ{{RabbitMQ - Phase 2 events}}
    INV[inventory consumer - Phase 2]
    PAY[payment consumer - Phase 2]
    NOT[notification consumer - Phase 2]

    Client --> U & P & O
    U & P & O --> DB
    P -.-> R
    O -. order.created .-> MQ
    MQ -.-> INV & PAY & NOT
```

Phase 1 order flow (synchronous, transactional):

```
POST /orders (JWT + Idempotency-Key)
  -> BEGIN TX
  -> idempotency replay? return original order
  -> SELECT ... FOR UPDATE each product (sorted by ID: no deadlocks)
  -> validate stock, snapshot prices, compute total (integer cents)
  -> INSERT order + order_items, decrement stock, save idempotency key
  -> COMMIT   (any failure rolls everything back)
```

**Honest Phase 1 simplification:** the three services share one
PostgreSQL database, so stock validation/decrement happens in the order
transaction. That is a deliberate stepping stone — Phase 2 replaces it
with `order.created` events, an inventory reservation consumer, payment
and notification consumers, retries and a dead-letter queue, at which
point services stop reaching into each other's tables.

## Tech stack

| Layer | Choice |
|---|---|
| Language / router | Go 1.23, Chi |
| Database | PostgreSQL 16, pgx driver, SQLC-style data layer |
| Auth | JWT (HS256) + bcrypt, role middleware (customer/admin) |
| Cache / broker | Redis 7, RabbitMQ 3 (wired in Compose; used from Phase 2) |
| Infra | Docker (multi-stage, non-root), Docker Compose healthchecks |
| CI | GitHub Actions: gofmt, vet, test, build |

## Run it

```bash
docker compose up --build
```

Services: user `http://localhost:8081`, product `:8082`, order `:8083`.
RabbitMQ UI: `http://localhost:15672` (oms/oms).
Migrations + demo seed run automatically at startup.

Demo logins (**local only**): `admin@example.com / admin12345`,
`customer@example.com / customer12345`.

Without Docker: start Postgres, then `make run-user` / `run-product` /
`run-order` in three terminals (see `.env.example`).

## API

All money values are integer **cents** (`price_cents: 149900` = ₹1,499.00).

### User service (:8081)
| Method | Path | Auth | Description |
|---|---|---|---|
| POST | `/register` | – | Create customer account |
| POST | `/login` | – | Returns JWT |
| GET | `/me` | Bearer | Current user |
| GET | `/users?page=&limit=` | admin | List users |
| GET | `/healthz` | – | Health check |

### Product service (:8082)
| Method | Path | Auth | Description |
|---|---|---|---|
| GET | `/products?page=&limit=` | – | List products |
| GET | `/products/{id}` | – | Product detail |
| GET | `/categories` | – | List categories |
| POST | `/products` | admin | Create product |
| PUT | `/products/{id}` | admin | Update product |
| DELETE | `/products/{id}` | admin | Delete (409 if it has orders) |
| POST | `/categories` | admin | Create category |

### Order service (:8083)
| Method | Path | Auth | Description |
|---|---|---|---|
| POST | `/orders` | Bearer + `Idempotency-Key` | Create order (201; replay = 200 same order) |
| GET | `/orders?page=&limit=` | Bearer | Own orders (admin: all) |
| GET | `/orders/{id}` | Bearer | Order + items |
| PATCH | `/orders/{id}/status` | admin | Valid transitions only |

Order lifecycle: `pending → confirmed → shipped → delivered`,
`pending|confirmed → cancelled`. Anything else returns `409`.

### Example flow

```bash
# Login as demo customer
TOKEN=$(curl -s localhost:8081/login -H 'Content-Type: application/json' \
  -d '{"email":"customer@example.com","password":"customer12345"}' | jq -r .token)

# Browse products, pick an ID
curl -s localhost:8082/products | jq '.data[0]'

# Place an order (Idempotency-Key makes retries safe)
curl -s localhost:8083/orders -H "Authorization: Bearer $TOKEN" \
  -H 'Idempotency-Key: 550e8400-e29b-41d4-a716-446655440000' \
  -H 'Content-Type: application/json' \
  -d '{"items":[{"product_id":"<PRODUCT_ID>","quantity":2}]}'

# Re-run the exact same curl: you get the SAME order back (HTTP 200),
# stock is not decremented twice.
```

## Project layout

```
cmd/{user,product,order}-service/   service entrypoints
internal/app/                        shared bootstrap (config, DB, server)
internal/{config,logging,httpx}/     env config, slog logging, JSON helpers
internal/auth/                       bcrypt + JWT + role middleware (+ tests)
internal/domain/                     order rules: totals, transitions (+ tests)
internal/db/                         SQLC-style data layer (pgx)
internal/{user,product,order}api/    HTTP handlers per service
db/migrations/                       numbered SQL migrations + demo seed
db/queries/                          SQL source for SQLC
docker-compose.yml  Dockerfile  Makefile  .github/workflows/ci.yml
```

Note on SQLC: `internal/db/*.sql.go` is hand-written in SQLC style
(the sqlc binary wasn't available during Phase 1). Install
[sqlc](https://docs.sqlc.dev/en/latest/overview/install.html) and run
`make sqlc` to regenerate from `db/queries/*.sql` using `sqlc.yaml`.

## Development

```bash
make test   # unit tests (no DB needed)
make vet
make build
make up     # docker compose up --build -d
make down
```

## Roadmap

- **Phase 2 — Event-driven:** transactional outbox → RabbitMQ
  `order.created`; inventory, payment (simulated) and notification
  consumers; retry with backoff + dead-letter queue; Redis product
  caching; API rate limiting.
- **Phase 3 — Production polish:** React frontend (catalogue, cart,
  checkout, order tracking); Prometheus metrics + Grafana; AWS
  deployment (EC2/ECS, RDS, S3); architecture write-up.

## Interview talking points

- **Idempotency:** why checkout retries must not double-charge or
  double-decrement; `(user_id, key)` primary key + replay response.
- **Overselling:** `SELECT ... FOR UPDATE` row locks taken in sorted
  product-ID order (deadlock avoidance) + guarded `stock >= qty` update.
- **Money:** integer cents, price snapshots on order items.
- **Auth:** bcrypt, short-lived JWT claims with role, no user
  enumeration on login, 404-not-403 for other customers' orders.
- **Transactions vs events:** Phase 1 uses one DB transaction;
  Phase 2 trades that for eventual consistency via RabbitMQ + outbox —
  be ready to explain when each is appropriate.
- **Ops:** multi-stage Docker images, non-root user, healthchecks,
  graceful shutdown, structured JSON logs, CI gates.
