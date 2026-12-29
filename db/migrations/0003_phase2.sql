-- Phase 2 schema: transactional outbox, idempotent consumers,
-- stock reservations, payments, notifications.
--
-- Saga flow:
--   order.created -> inventory reserves stock
--     -> inventory.reserved -> payment (simulated)
--       -> payment.completed -> order confirmed + notification
--       -> payment.failed    -> order cancelled + stock released
--     -> inventory.failed    -> order cancelled

-- Transactional outbox: events are INSERTed in the same DB transaction
-- as the state change that caused them. A relay process publishes
-- unpublished rows to RabbitMQ and marks them published. This gives
-- at-least-once delivery without dual-write inconsistencies: if the
-- relay crashes after publishing but before marking, the event is
-- published again and consumers deduplicate (processed_events).
CREATE TABLE outbox_events (
    id           UUID PRIMARY KEY,
    aggregate_id UUID NOT NULL,
    event_type   TEXT NOT NULL,
    routing_key  TEXT NOT NULL,
    payload      JSONB NOT NULL,
    created_at   TIMESTAMPTZ NOT NULL DEFAULT now(),
    published_at TIMESTAMPTZ
);
CREATE INDEX idx_outbox_unpublished
    ON outbox_events (created_at) WHERE published_at IS NULL;

-- One row per (consumer, event): makes every consumer idempotent
-- under at-least-once delivery. Inserted in the same transaction as
-- the consumer's state change.
CREATE TABLE processed_events (
    consumer     TEXT NOT NULL,
    event_id     UUID NOT NULL,
    processed_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    PRIMARY KEY (consumer, event_id)
);

-- Inventory reservation per order. status: reserved -> released
-- (compensation when payment fails).
CREATE TABLE stock_reservations (
    order_id   UUID PRIMARY KEY REFERENCES orders(id),
    status     TEXT NOT NULL CHECK (status IN ('reserved', 'released')),
    created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at TIMESTAMPTZ NOT NULL DEFAULT now()
);

-- Simulated payments. One payment attempt record per order.
CREATE TABLE payments (
    id           UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    order_id     UUID NOT NULL UNIQUE REFERENCES orders(id),
    amount_cents BIGINT NOT NULL CHECK (amount_cents >= 0),
    status       TEXT NOT NULL CHECK (status IN ('completed', 'failed')),
    reason       TEXT NOT NULL DEFAULT '',
    created_at   TIMESTAMPTZ NOT NULL DEFAULT now()
);

-- Simulated email notifications (logged + recorded, not really sent).
CREATE TABLE notifications (
    id         UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    order_id   UUID NOT NULL REFERENCES orders(id),
    user_id    UUID NOT NULL REFERENCES users(id),
    channel    TEXT NOT NULL DEFAULT 'email',
    subject    TEXT NOT NULL,
    body       TEXT NOT NULL,
    created_at TIMESTAMPTZ NOT NULL DEFAULT now()
);
CREATE INDEX idx_notifications_order ON notifications(order_id);
