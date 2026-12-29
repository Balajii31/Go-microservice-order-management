# Event-Driven E-Commerce Order Management System

A portfolio-grade backend + frontend system in **Go** and **React**
demonstrating microservices, event-driven architecture (RabbitMQ
saga with transactional outbox), Redis caching, PostgreSQL
transactions, JWT auth, idempotency, rate limiting, Docker Compose,
and CI.

> **Status: all phases complete.**
> Phase 1 — core services (user, product, order) with auth, catalogue,
> transactional idempotent orders.
> Phase 2 — RabbitMQ saga: inventory / payment / notification
> consumers, retry + DLQ, Redis cache, rate limiting.
> Phase 3 — React storefront, metrics/readiness, AWS deployment guide.

<!-- Screenshot placeholder: add docs/screenshot.png of the storefront
     and order-confirmation page after running the stack locally. -->

## Architecture

```mermaid
flowchart LR
    Client([React frontend :3000])
    subgraph HTTP services
        U[user-service :8081]
        P[product-service :8082]
        O[order-service :8083]
    end
    subgraph Saga consumers
        INV[inventory-service :8084]
        PAY[payment-service :8085]
        NOT[notification-service :8086]
    end
    DB[(PostgreSQL)]
    R[(Redis cache)]
    MQ{{RabbitMQ topic exchange oms.events}}

    Client --> U & P & O
    U & P & O --> DB
    P <--> R
    O -- order.created (outbox) --> MQ
    MQ --> INV
    INV -- inventory.reserved / .failed --> MQ
    MQ --> PAY
    PAY -- payment.completed / .failed --> MQ
    MQ --> O
    MQ --> NOT
    MQ -. payment.failed compensation .-> INV
    INV & PAY & NOT --> DB
```

### The saga (Phase 2 core)

```
POST /orders (JWT + Idempotency-Key)
  -> ONE DB transaction: order(pending) + items + idempotency key
     + order.created row in transactional OUTBOX
  -> outbox relay publishes order.created to RabbitMQ (at-least-once)
  -> inventory-service: lock rows, check + decrement stock
       success -> inventory.reserved
       shortfall -> inventory.failed -> order CANCELLED
  -> payment-service: simulated charge
       success -> payment.completed -> order CONFIRMED
                  + notification-service "emails" the customer
       decline -> payment.failed -> order CANCELLED
                  + inventory RELEASES the reserved stock (compensation)
```

Reliability patterns, all implemented and unit-tested where possible:

- **Transactional outbox** — the event is written in the same DB
  transaction as the order, so it can neither be lost nor sent for a
  rolled-back order. Relay claims rows with `FOR UPDATE SKIP LOCKED`.
- **Idempotent consumers** — `processed_events (consumer, event_id)`
  inserted in the same transaction as the handler's state change;
  duplicate deliveries are no-ops.
- **Retry with backoff + DLQ** — failed messages go to a per-consumer
  retry queue with TTL 1s→2s→4s→8s→16s (cap 30s), max 5 retries,
  then dead-letter to `<consumer>.dlq`. Poison (malformed) messages
  dead-letter immediately.
- **Guarded status updates** — `pending -> confirmed/cancelled` only
  from `pending`, so late/duplicate events can't move terminal orders.
- **Compensation** — payment failure releases reserved stock exactly
  once (reservation row state machine `reserved -> released`).

### Queues & exchanges

| Exchange / queue | Binding | Purpose |
|---|---|---|
| `oms.events` (topic) | — | all domain events, routing key = event type |
| `oms.dlx` (topic) | — | dead-letter exchange |
| `inventory-service.queue` | `order.created`, `payment.failed` | reserve / release stock |
| `payment-service.queue` | `inventory.reserved` | simulated charge |
| `notification-service.queue` | `payment.completed` | confirmation email (simulated) |
| `order-service.queue` | `payment.completed`, `payment.failed`, `inventory.failed` | confirm / cancel order |
| `<consumer>.retry` | TTL → `retry.<consumer>` | exponential-backoff retries |
| `<consumer>.dlq` | via `oms.dlx` | poison / exhausted messages |

## Tech stack

| Layer | Choice |
|---|---|
| Backend | Go 1.23, Chi router, pgx, SQLC-style data layer |
| Frontend | React 18 + Vite, nginx static serving |
| Database | PostgreSQL 16 (integer-cents money, UUID PKs) |
| Messaging | RabbitMQ 3 (amqp091-go), transactional outbox |
| Cache | Redis 7 cache-aside for product reads (graceful degradation) |
| Auth | JWT HS256 + bcrypt, role middleware (customer/admin) |
| Protection | Per-IP token-bucket rate limiting (strict on auth) |
| Ops | Structured JSON logs (slog), `/healthz`, `/readyz`, `/metrics` (Prometheus text) |
| Infra | Docker multi-stage non-root images, Compose healthchecks |
| CI | GitHub Actions: gofmt, vet, test, build |

## Run it

```bash
docker compose up --build
```

- Storefront: http://localhost:3000
- APIs: user `:8081`, product `:8082`, order `:8083`
- Consumer health/metrics: `:8084`–`:8086` (`/healthz`, `/readyz`, `/metrics`)
- RabbitMQ UI: http://localhost:15672 (oms/oms) — watch queues/DLQs
- Migrations + demo seed run automatically at startup.

Demo logins (**local only**): `admin@example.com / admin12345`,
`customer@example.com / customer12345`.

Try the saga: login, add to cart, checkout, and watch the order flip
`pending -> confirmed` on the order page. To demo failure paths:
order more than available stock (order cancels), or set
`PAYMENT_LIMIT_CENTS` low in Compose and restart payment-service
(payment declines, stock is released — check product stock before/after).

Without Docker: start Postgres/Redis/RabbitMQ, then `make run-user`,
`run-product`, `run-order`, `run-inventory`, `run-payment`,
`run-notification`, and `make frontend` (see `.env.example`).

## API

All money values are integer **cents** (`price_cents: 149900` = ₹1,499.00).
Every service also exposes `GET /healthz`, `GET /readyz`, `GET /metrics`.

### User service (:8081) — auth endpoints rate-limited strictly
| Method | Path | Auth | Description |
|---|---|---|---|
| POST | `/register` | – | Create customer account |
| POST | `/login` | – | Returns JWT |
| GET | `/me` | Bearer | Current user |
| GET | `/users?page=&limit=` | admin | List users |

### Product service (:8082) — reads Redis-cached (`X-Cache: HIT/MISS`)
| Method | Path | Auth | Description |
|---|---|---|---|
| GET | `/products?page=&limit=` | – | List products (cached) |
| GET | `/products/{id}` | – | Product detail (cached) |
| GET | `/categories` | – | List categories |
| POST | `/products` | admin | Create (invalidates list cache) |
| PUT | `/products/{id}` | admin | Update (invalidates caches) |
| DELETE | `/products/{id}` | admin | Delete, 409 if it has orders |

### Order service (:8083)
| Method | Path | Auth | Description |
|---|---|---|---|
| POST | `/orders` | Bearer + `Idempotency-Key` | Create order → `pending`, saga runs async (replay = 200 same order) |
| GET | `/orders?page=&limit=` | Bearer | Own orders (admin: all) |
| GET | `/orders/{id}` | Bearer | Order + items |
| PATCH | `/orders/{id}/status` | admin | Valid transitions only |

Order lifecycle: `pending → confirmed → shipped → delivered`,
`pending|confirmed → cancelled`. Anything else returns `409`.

### Example flow (curl)

```bash
TOKEN=$(curl -s localhost:8081/login -H 'Content-Type: application/json' \
  -d '{"email":"customer@example.com","password":"customer12345"}' | jq -r .token)

curl -s localhost:8082/products | jq '.data[0]'   # pick a product ID

curl -s localhost:8083/orders -H "Authorization: Bearer $TOKEN" \
  -H 'Idempotency-Key: 550e8400-e29b-41d4-a716-446655440000' \
  -H 'Content-Type: application/json' \
  -d '{"items":[{"product_id":"<PRODUCT_ID>","quantity":2}]}'
# -> 201 pending; poll GET /orders/<id> and watch it become confirmed.
# Re-run the same curl: same order back (200), no duplicate event.
```

## Project layout

```
cmd/{user,product,order}-service/        HTTP services
cmd/{inventory,payment,notification}-service/  saga consumers
internal/app/          shared bootstrap (config, DB, cache, relay, ops endpoints)
internal/events/       event contracts, RabbitMQ broker, retry/DLQ, outbox relay
internal/consumers/    saga handlers (reserve/pay/notify/order-status)
internal/cache/        Redis cache-aside (graceful degradation)
internal/ratelimit/    per-IP token bucket middleware
internal/auth/         bcrypt + JWT + role middleware
internal/domain/       order rules: totals, transitions, idempotency keys
internal/db/           SQLC-style data layer (pgx)
internal/{user,product,order}api/  HTTP handlers
frontend/              React + Vite storefront (Dockerfile + nginx)
db/migrations/         numbered SQL migrations + demo seed
db/queries/            SQL source for SQLC
docs/aws-deployment.md AWS runbook (EC2/RDS/ElastiCache/Amazon MQ/S3)
deploy/nginx.conf      production reverse proxy
docker-compose.yml     dev stack    docker-compose.prod.yml  EC2 stack
```

Note on SQLC: `internal/db/*.sql.go` is hand-written in SQLC style
(the sqlc binary wasn't available during the build). Install
[sqlc](https://docs.sqlc.dev/en/latest/overview/install.html) and run
`make sqlc` to regenerate from `db/queries/*.sql` using `sqlc.yaml`.

## Development

```bash
make test            # Go unit tests (no DB/broker needed)
make vet && make build
make frontend        # Vite dev server on :5173
make frontend-build  # production bundle
make up / make down  # full Docker stack
```

## Deployment

See **[docs/aws-deployment.md](docs/aws-deployment.md)**: single-EC2
Compose option with nginx + HTTPS, and the managed-services mapping
(RDS, ElastiCache, Amazon MQ, S3+CloudFront, ECS Fargate, CloudWatch,
ECR). Config templates: `docker-compose.prod.yml`, `deploy/nginx.conf`.

## Honest limitations

- Services share one PostgreSQL database (deliberate portfolio
  simplification). The saga/event contracts already allow splitting
  DBs per service; payment reading `order_items` is the one place
  that would change first.
- Payment and email are simulated (deterministic decline above
  `PAYMENT_LIMIT_CENTS`; notifications logged + recorded in DB).
- Rate limiting is per-instance in-memory; multi-instance needs
  Redis-backed buckets.
- Not load-tested; no distributed tracing yet (structured logs carry
  `event_id`/`order_id` for correlation).

## Interview talking points

- **Outbox vs dual-write:** why publishing to RabbitMQ inside the
  request handler loses events, and how outbox + relay + idempotent
  consumers gives at-least-once with exactly-once *effects*.
- **Saga + compensation:** reserve → pay → confirm, with stock
  release on payment failure; eventual consistency vs Phase 1's
  single transaction — when each is right.
- **Retry/DLQ design:** TTL retry queues, exponential backoff,
  poison-message handling, DLQ replay operations.
- **Idempotency everywhere:** checkout keys, `processed_events`,
  guarded status transitions, reservation state machine.
- **Overselling:** row locks in sorted-ID order (deadlock avoidance)
  + guarded `stock >= qty` decrement.
- **Cache-aside:** TTL + write invalidation, `X-Cache` observability,
  graceful degradation when Redis dies.
- **Money & auth:** integer cents, price snapshots, bcrypt, JWT
  roles, no user enumeration, 404-not-403 for others' orders.
- **Ops:** health vs readiness, Prometheus metrics, structured logs,
  non-root multi-stage images, CI gates, AWS mapping.
