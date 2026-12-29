-- Phase 2 saga queries. internal/db/events.sql.go is hand-written in
-- SQLC style from this file (see internal/db/db.go).

-- name: IncrementStock :execrows
UPDATE products SET stock = stock + $2, updated_at = now()
WHERE id = $1;

-- name: CreateReservation :exec
INSERT INTO stock_reservations (order_id, status) VALUES ($1, 'reserved')
ON CONFLICT (order_id) DO NOTHING;

-- name: ReleaseReservation :execrows
UPDATE stock_reservations SET status = 'released', updated_at = now()
WHERE order_id = $1 AND status = 'reserved';

-- name: CreatePayment :exec
INSERT INTO payments (order_id, amount_cents, status, reason)
VALUES ($1, $2, $3, $4)
ON CONFLICT (order_id) DO NOTHING;

-- name: CreateNotification :exec
INSERT INTO notifications (order_id, user_id, channel, subject, body)
VALUES ($1, $2, 'email', $3, $4);

-- name: UpdateOrderStatusIf :execrows
UPDATE orders SET status = $3, updated_at = now()
WHERE id = $1 AND status = $2;

-- name: GetUserEmail :one
SELECT email FROM users WHERE id = $1;
