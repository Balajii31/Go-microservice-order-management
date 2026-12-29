package events

import (
	"context"
	"errors"
	"log/slog"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgxpool"
)

// ErrAlreadyProcessed is returned by ProcessOnce when the event was
// already handled by this consumer. Handlers treat it as success.
var ErrAlreadyProcessed = errors.New("event already processed")

// InsertOutbox writes an event to the transactional outbox using tx
// (any DBTX: pool or transaction). Call it inside the same transaction
// as the state change so the event exists iff the change committed.
func InsertOutbox(ctx context.Context, tx interface {
	Exec(context.Context, string, ...any) (pgconn.CommandTag, error)
}, env Envelope) error {
	body, err := env.Marshal()
	if err != nil {
		return err
	}
	_, err = tx.Exec(ctx, `
		INSERT INTO outbox_events (id, aggregate_id, event_type, routing_key, payload)
		VALUES ($1, $2, $3, $3, $4)`,
		env.ID, env.AggregateID, env.Type, body)
	return err
}

// ProcessOnce runs fn in a transaction together with the
// processed_events insert for (consumer, eventID). If the event was
// already processed, fn is skipped and ErrAlreadyProcessed returned.
// This is what makes consumers idempotent under at-least-once delivery.
func ProcessOnce(ctx context.Context, pool *pgxpool.Pool, consumer string,
	eventID uuid.UUID, fn func(tx pgx.Tx) error) error {
	tx, err := pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx) // no-op after Commit

	tag, err := tx.Exec(ctx, `
		INSERT INTO processed_events (consumer, event_id) VALUES ($1, $2)
		ON CONFLICT (consumer, event_id) DO NOTHING`, consumer, eventID)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return ErrAlreadyProcessed
	}
	if err := fn(tx); err != nil {
		return err // rollback also undoes the processed marker -> retry works
	}
	return tx.Commit(ctx)
}

// RunRelay polls the outbox and publishes unpublished events to
// RabbitMQ, marking them published. Multiple services run the relay
// concurrently; FOR UPDATE SKIP LOCKED ensures each row is claimed by
// one relay at a time. A crash between publish and mark causes a
// duplicate publish — consumers deduplicate, so this is safe
// (at-least-once). Blocks until ctx is cancelled.
func RunRelay(ctx context.Context, pool *pgxpool.Pool, url string, logger *slog.Logger) {
	logger = logger.With("component", "outbox-relay")
	var broker *Broker
	for {
		if broker == nil {
			b, err := Connect(ctx, url, logger)
			if err != nil {
				return // ctx cancelled while connecting
			}
			broker = b
			defer broker.Close()
		}
		if err := relayBatch(ctx, pool, broker, logger); err != nil {
			if ctx.Err() != nil {
				return
			}
			logger.Warn("relay batch failed", "error", err)
			// Connection may be dead; force reconnect next loop.
			_ = broker.Close()
			broker = nil
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(500 * time.Millisecond):
		}
	}
}

func relayBatch(ctx context.Context, pool *pgxpool.Pool, broker *Broker, logger *slog.Logger) error {
	tx, err := pool.Begin(ctx)
	if err != nil {
		return err
	}
	defer tx.Rollback(ctx)

	rows, err := tx.Query(ctx, `
		SELECT id, routing_key, payload FROM outbox_events
		WHERE published_at IS NULL
		ORDER BY created_at
		LIMIT 50
		FOR UPDATE SKIP LOCKED`)
	if err != nil {
		return err
	}
	type pending struct {
		id         uuid.UUID
		routingKey string
		payload    []byte
	}
	var batch []pending
	for rows.Next() {
		var p pending
		if err := rows.Scan(&p.id, &p.routingKey, &p.payload); err != nil {
			rows.Close()
			return err
		}
		batch = append(batch, p)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return err
	}
	if len(batch) == 0 {
		return tx.Commit(ctx)
	}
	for _, p := range batch {
		env, err := ParseEnvelope(p.payload)
		if err != nil {
			// Should never happen (we wrote it); mark published to
			// avoid a poison row blocking the relay forever.
			logger.Error("unparseable outbox row, skipping", "id", p.id, "error", err)
		} else if err := broker.Publish(ctx, p.routingKey, env); err != nil {
			return err // rollback: rows stay unpublished, retried next loop
		}
		if _, err := tx.Exec(ctx,
			`UPDATE outbox_events SET published_at = now() WHERE id = $1`, p.id); err != nil {
			return err
		}
		logger.Info("event published", "event_id", p.id, "routing_key", p.routingKey)
	}
	return tx.Commit(ctx)
}
