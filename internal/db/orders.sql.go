package db

import (
	"context"

	"github.com/google/uuid"
)

// Source: db/queries/orders.sql (SQLC-style, hand-written; see db.go).

const orderColumns = `id, user_id, status, total_cents, created_at, updated_at`

func scanOrder(row interface{ Scan(...any) error }) (Order, error) {
	var o Order
	err := row.Scan(&o.ID, &o.UserID, &o.Status, &o.TotalCents, &o.CreatedAt, &o.UpdatedAt)
	return o, err
}

func (q *Queries) CreateOrder(ctx context.Context, userID uuid.UUID, totalCents int64) (Order, error) {
	row := q.db.QueryRow(ctx, `
		INSERT INTO orders (user_id, status, total_cents)
		VALUES ($1, 'pending', $2) RETURNING `+orderColumns, userID, totalCents)
	return scanOrder(row)
}

func (q *Queries) CreateOrderItem(ctx context.Context, orderID, productID uuid.UUID, quantity int, priceCents int64) (OrderItem, error) {
	row := q.db.QueryRow(ctx, `
		INSERT INTO order_items (order_id, product_id, quantity, price_cents)
		VALUES ($1, $2, $3, $4)
		RETURNING id, order_id, product_id, quantity, price_cents`,
		orderID, productID, quantity, priceCents)
	var it OrderItem
	err := row.Scan(&it.ID, &it.OrderID, &it.ProductID, &it.Quantity, &it.PriceCents)
	return it, err
}

func (q *Queries) GetOrder(ctx context.Context, id uuid.UUID) (Order, error) {
	row := q.db.QueryRow(ctx,
		`SELECT `+orderColumns+` FROM orders WHERE id = $1`, id)
	return scanOrder(row)
}

func (q *Queries) ListOrderItems(ctx context.Context, orderID uuid.UUID) ([]OrderItem, error) {
	rows, err := q.db.Query(ctx, `
		SELECT id, order_id, product_id, quantity, price_cents
		FROM order_items WHERE order_id = $1 ORDER BY id`, orderID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var items []OrderItem
	for rows.Next() {
		var it OrderItem
		if err := rows.Scan(&it.ID, &it.OrderID, &it.ProductID, &it.Quantity, &it.PriceCents); err != nil {
			return nil, err
		}
		items = append(items, it)
	}
	return items, rows.Err()
}

// ListOrders returns orders for one user, or all orders when userID is nil
// (admin view).
func (q *Queries) ListOrders(ctx context.Context, userID *uuid.UUID, limit, offset int) ([]Order, error) {
	rows, err := q.db.Query(ctx, `
		SELECT `+orderColumns+` FROM orders
		WHERE ($1::uuid IS NULL OR user_id = $1)
		ORDER BY created_at DESC LIMIT $2 OFFSET $3`, userID, limit, offset)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var orders []Order
	for rows.Next() {
		o, err := scanOrder(rows)
		if err != nil {
			return nil, err
		}
		orders = append(orders, o)
	}
	return orders, rows.Err()
}

func (q *Queries) CountOrders(ctx context.Context, userID *uuid.UUID) (int, error) {
	var n int
	err := q.db.QueryRow(ctx, `
		SELECT count(*) FROM orders
		WHERE ($1::uuid IS NULL OR user_id = $1)`, userID).Scan(&n)
	return n, err
}

func (q *Queries) UpdateOrderStatus(ctx context.Context, id uuid.UUID, status string) (Order, error) {
	row := q.db.QueryRow(ctx, `
		UPDATE orders SET status = $2, updated_at = now()
		WHERE id = $1 RETURNING `+orderColumns, id, status)
	return scanOrder(row)
}

// --- Idempotency -----------------------------------------------------------

// GetIdempotentOrder returns the order previously created for this
// (user, key) pair, or pgx.ErrNoRows if the key is new.
func (q *Queries) GetIdempotentOrder(ctx context.Context, userID uuid.UUID, key string) (Order, error) {
	row := q.db.QueryRow(ctx, `
		SELECT o.id, o.user_id, o.status, o.total_cents, o.created_at, o.updated_at
		FROM idempotency_keys k
		JOIN orders o ON o.id = k.order_id
		WHERE k.user_id = $1 AND k.key = $2`, userID, key)
	return scanOrder(row)
}

func (q *Queries) SaveIdempotencyKey(ctx context.Context, userID uuid.UUID, key string, orderID uuid.UUID) error {
	_, err := q.db.Exec(ctx, `
		INSERT INTO idempotency_keys (user_id, key, order_id) VALUES ($1, $2, $3)`,
		userID, key, orderID)
	return err
}
