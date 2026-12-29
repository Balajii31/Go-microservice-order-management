# AWS Deployment Guide

How to take this system from `docker compose up` on a laptop to a
real (small, cheap) AWS deployment, and how each piece maps to
managed AWS services as it grows. **Nothing here has been deployed
for you** — this is a runbook. Follow it when you are ready, and
watch the AWS billing console: the smallest setup below is roughly
the cost of a t3.small + RDS db.t3.micro (often covered by Free Tier
for new accounts, limits apply).

## Option A (recommended first): single EC2 + Docker Compose

One VM runs the exact same Compose stack. Simplest path to a live
demo URL for your portfolio.

1. **Launch EC2**: Ubuntu 24.04, `t3.small` (2 vCPU / 2 GiB — the
   full stack with RabbitMQ wants ~2 GiB), 20 GiB gp3 disk, new key
   pair. Create an Elastic IP and associate it (stable public IP).
2. **Security group** (inbound):
   | Port | Source | Why |
   |---|---|---|
   | 22 | your IP only | SSH |
   | 80 / 443 | 0.0.0.0/0 | HTTP/HTTPS via nginx |
   | 3000, 8081–8086, 5432, 6379, 5672, 15672 | **closed** | never expose services/DB/broker directly |
3. **Install Docker** on the instance:
   ```bash
   sudo apt update && sudo apt install -y docker.io docker-compose-v2 git
   sudo usermod -aG docker $USER   # log out/in again
   ```
4. **Clone and configure**:
   ```bash
   git clone https://github.com/Balajii31/Go-microservice-order-management.git
   cd Go-microservice-order-management
   cp .env.example .env
   # Edit .env: strong JWT_SECRET (openssl rand -hex 32),
   # CORS_ORIGIN=https://your-domain, real DB/broker passwords.
   ```
5. **Production Compose**: use `docker-compose.prod.yml` (in repo
   root). Differences from dev: no host ports for DB/Redis/RabbitMQ,
   `restart: unless-stopped`, nginx reverse proxy on 80/443 in front
   of the frontend + APIs, secrets from `.env`.
   ```bash
   docker compose -f docker-compose.prod.yml up --build -d
   docker compose -f docker-compose.prod.yml ps
   curl -s localhost/healthz        # via nginx
   ```
6. **Domain + HTTPS**: point a DNS A record at the Elastic IP, then
   get a free certificate:
   ```bash
   sudo apt install -y certbot
   # or run certbot in a container sharing the nginx volumes
   ```
   Update the frontend build args (`VITE_*_API`) to
   `https://your-domain/api/...` style URLs matching the nginx
   routes in `deploy/nginx.conf`, rebuild the frontend image, and set
   `CORS_ORIGIN=https://your-domain`.

### Secrets on EC2
Never commit `.env`. For anything beyond a demo, move secrets to
**AWS Systems Manager Parameter Store** (free tier) or **Secrets
Manager**, and inject them at deploy time. Rotate the dev defaults
(`oms/oms`, `dev-only-secret-change-me`) before going public —
they are in the public repo history.

## Option B: managed services (the "real" architecture)

| Local piece | AWS managed equivalent | Notes |
|---|---|---|
| PostgreSQL container | **Amazon RDS for PostgreSQL** | Automated backups, Multi-AZ failover. Set `DATABASE_URL` to the RDS endpoint; allow the app security group only. |
| Redis container | **Amazon ElastiCache (Redis)** | Same `REDIS_URL` shape. Cache is best-effort in code, so failover blips degrade gracefully. |
| RabbitMQ container | **Amazon MQ for RabbitMQ** | Managed broker, same AMQP URL (`amqps://...`). Or re-architect to SQS+SNS (different semantics: no topic routing/DLX like RabbitMQ — code changes needed). |
| Frontend static build | **S3 + CloudFront** | `npm run build`, sync `dist/` to S3, CloudFront in front with HTTPS. Cheaper and faster than nginx on EC2. |
| Product images / uploads | **S3** (presigned URLs) | Future feature: store image keys in Postgres, serve via CloudFront. |
| Go services | **ECS Fargate** (one task definition per service) or keep EC2 | Fargate removes VM patching; ALB routes `/api/users`, `/api/products`, `/api/orders`. Consumers need no ALB target (health port only). |
| Logs (stdout JSON) | **CloudWatch Logs** (awslogs driver / Fluent Bit) | Structured slog JSON is queryable in Logs Insights by `service`, `event_type`, `order_id`. |
| Metrics (`/metrics`) | **Prometheus + Grafana** (self-hosted) or CloudWatch | Scrape each service; alert on 5xx rate, DLQ depth (RabbitMQ exporter / Amazon MQ metrics), outbox unpublished age. |
| CI (GitHub Actions) | same + deploy step | Build/push images to **ECR**, then `aws ecs update-service` or SSH `docker compose pull && up -d` for Option A. |

## Networking rules that matter

- DB, Redis, RabbitMQ: **private subnets / security-group-only**
  access from app instances. Never `0.0.0.0/0`.
- Only the load balancer / nginx faces the internet (80/443).
- `CORS_ORIGIN` = your exact frontend origin in production.
- Rate limits are per-instance in-memory; behind an ALB with several
  tasks, move buckets to Redis so limits are shared.

## Scaling notes (interview-ready)

- **Stateless HTTP services** scale horizontally behind the ALB.
- **Consumers** scale by running more instances: RabbitMQ
  round-robins deliveries; idempotency (`processed_events`) and
  guarded updates make duplicates safe.
- **Outbox relay** runs in every service; `FOR UPDATE SKIP LOCKED`
  claiming means relays never double-claim a row (duplicates only on
  crash-between-publish-and-mark, handled by consumer dedupe).
- **Postgres** is the first bottleneck: connection pooling (pgxpool
  is already in), then read replicas for catalogue reads, then
  splitting databases per service (the saga already tolerates it).
- **DLQs**: alarm on depth > 0; inspect in RabbitMQ UI / Amazon MQ
  console, fix the cause, replay messages to the main queue.

## Cost guardrails

- Set an **AWS Budgets** alert (e.g. $10/month) before deploying.
- Stop/terminate the EC2 instance when not demoing; release the
  Elastic IP if unused (idle EIPs are billed).
- RDS/ElastiCache/Amazon MQ are always-on costs — Option A first,
  managed services when the project earns it.
