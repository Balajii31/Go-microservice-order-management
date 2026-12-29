-- name: CreateOrder :one
INSERT INTO orders (user_id, status, total_cents)
VALUES ($1, 'pending', $2) RETURNING *;

-- name: CreateOrderItem :one
INSERT INTO order_items (order_id, product_id, quantity, price_cents)
VALUES ($1, $2, $3, $4) RETURNING *;

-- name: GetOrder :one
SELECT * FROM orders WHERE id = $1;

-- name: ListOrderItems :many
SELECT * FROM order_items WHERE order_id = $1 ORDER BY id;

-- name: ListOrders :many
SELECT * FROM orders
WHERE (sqlc.narg('user_id')::uuid IS NULL OR user_id = sqlc.narg('user_id'))
ORDER BY created_at DESC LIMIT $1 OFFSET $2;

-- name: CountOrders :one
SELECT count(*) FROM orders
WHERE (sqlc.narg('user_id')::uuid IS NULL OR user_id = sqlc.narg('user_id'));

-- name: UpdateOrderStatus :one
UPDATE orders SET status = $2, updated_at = now()
WHERE id = $1 RETURNING *;

-- name: GetIdempotentOrder :one
SELECT o.* FROM idempotency_keys k
JOIN orders o ON o.id = k.order_id
WHERE k.user_id = $1 AND k.key = $2;

-- name: SaveIdempotencyKey :exec
INSERT INTO idempotency_keys (user_id, key, order_id) VALUES ($1, $2, $3);
