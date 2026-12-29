package db

import (
	"context"

	"github.com/google/uuid"
)

// Source: db/queries/events.sql (SQLC-style, hand-written; see db.go).
// Phase 2 saga queries: reservations, payments, notifications, and
// guarded order-status updates for event consumers. Outbox and
// processed-events helpers live in internal/events (they are part of
// the messaging plumbing, not the domain data layer).

// IncrementStock returns qty units to a product (compensation when a
// reservation is released after payment failure).
func (q *Queries) IncrementStock(ctx context.Context, id uuid.UUID, qty int) (int64, error) {
	tag, err := q.db.Exec(ctx, `
		UPDATE products SET stock = stock + $2, updated_at = now()
		WHERE id = $1`, id, qty)
	return tag.RowsAffected(), err
}

// CreateReservation records a stock reservation for an order.
func (q *Queries) CreateReservation(ctx context.Context, orderID uuid.UUID) error {
	_, err := q.db.Exec(ctx, `
		INSERT INTO stock_reservations (order_id, status) VALUES ($1, 'reserved')
		ON CONFLICT (order_id) DO NOTHING`, orderID)
	return err
}

// ReleaseReservation marks a reservation released, returning rows
// affected (0 = already released / never reserved: safe no-op).
func (q *Queries) ReleaseReservation(ctx context.Context, orderID uuid.UUID) (int64, error) {
	tag, err := q.db.Exec(ctx, `
		UPDATE stock_reservations SET status = 'released', updated_at = now()
		WHERE order_id = $1 AND status = 'reserved'`, orderID)
	return tag.RowsAffected(), err
}

// CreatePayment records the simulated payment outcome for an order.
func (q *Queries) CreatePayment(ctx context.Context, orderID uuid.UUID, amountCents int64, status, reason string) error {
	_, err := q.db.Exec(ctx, `
		INSERT INTO payments (order_id, amount_cents, status, reason)
		VALUES ($1, $2, $3, $4)
		ON CONFLICT (order_id) DO NOTHING`, orderID, amountCents, status, reason)
	return err
}

// CreateNotification records a simulated email notification.
func (q *Queries) CreateNotification(ctx context.Context, orderID, userID uuid.UUID, subject, body string) error {
	_, err := q.db.Exec(ctx, `
		INSERT INTO notifications (order_id, user_id, channel, subject, body)
		VALUES ($1, $2, 'email', $3, $4)`, orderID, userID, subject, body)
	return err
}

// UpdateOrderStatusIf moves an order from -> to only if it is still in
// `from`. Event consumers use this so out-of-order/duplicate events
// cannot move a terminal order backwards. Rows affected 0 = no-op.
func (q *Queries) UpdateOrderStatusIf(ctx context.Context, id uuid.UUID, from, to string) (int64, error) {
	tag, err := q.db.Exec(ctx, `
		UPDATE orders SET status = $3, updated_at = now()
		WHERE id = $1 AND status = $2`, id, from, to)
	return tag.RowsAffected(), err
}

// GetUserEmail looks up a customer's email for notifications.
func (q *Queries) GetUserEmail(ctx context.Context, userID uuid.UUID) (string, error) {
	var email string
	err := q.db.QueryRow(ctx,
		`SELECT email FROM users WHERE id = $1`, userID).Scan(&email)
	return email, err
}
