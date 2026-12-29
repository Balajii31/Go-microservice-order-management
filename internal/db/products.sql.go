package db

import (
	"context"

	"github.com/google/uuid"
)

// Source: db/queries/products.sql (SQLC-style, hand-written; see db.go).

const productColumns = `id, category_id, name, description, price_cents, stock, created_at, updated_at`

func scanProduct(row interface{ Scan(...any) error }) (Product, error) {
	var p Product
	err := row.Scan(&p.ID, &p.CategoryID, &p.Name, &p.Description,
		&p.PriceCents, &p.Stock, &p.CreatedAt, &p.UpdatedAt)
	return p, err
}

func (q *Queries) CreateCategory(ctx context.Context, name string) (Category, error) {
	row := q.db.QueryRow(ctx,
		`INSERT INTO categories (name) VALUES ($1) RETURNING id, name, created_at`, name)
	var c Category
	err := row.Scan(&c.ID, &c.Name, &c.CreatedAt)
	return c, err
}

func (q *Queries) ListCategories(ctx context.Context) ([]Category, error) {
	rows, err := q.db.Query(ctx,
		`SELECT id, name, created_at FROM categories ORDER BY name`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var cats []Category
	for rows.Next() {
		var c Category
		if err := rows.Scan(&c.ID, &c.Name, &c.CreatedAt); err != nil {
			return nil, err
		}
		cats = append(cats, c)
	}
	return cats, rows.Err()
}

func (q *Queries) CreateProduct(ctx context.Context, categoryID *uuid.UUID, name, description string, priceCents int64, stock int) (Product, error) {
	row := q.db.QueryRow(ctx, `
		INSERT INTO products (category_id, name, description, price_cents, stock)
		VALUES ($1, $2, $3, $4, $5) RETURNING `+productColumns,
		categoryID, name, description, priceCents, stock)
	return scanProduct(row)
}

func (q *Queries) GetProduct(ctx context.Context, id uuid.UUID) (Product, error) {
	row := q.db.QueryRow(ctx,
		`SELECT `+productColumns+` FROM products WHERE id = $1`, id)
	return scanProduct(row)
}

// GetProductForUpdate locks the row (SELECT ... FOR UPDATE) so concurrent
// orders cannot oversell stock. Must be called inside a transaction.
func (q *Queries) GetProductForUpdate(ctx context.Context, id uuid.UUID) (Product, error) {
	row := q.db.QueryRow(ctx,
		`SELECT `+productColumns+` FROM products WHERE id = $1 FOR UPDATE`, id)
	return scanProduct(row)
}

func (q *Queries) ListProducts(ctx context.Context, limit, offset int) ([]Product, error) {
	rows, err := q.db.Query(ctx,
		`SELECT `+productColumns+` FROM products ORDER BY created_at DESC LIMIT $1 OFFSET $2`,
		limit, offset)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var products []Product
	for rows.Next() {
		p, err := scanProduct(rows)
		if err != nil {
			return nil, err
		}
		products = append(products, p)
	}
	return products, rows.Err()
}

func (q *Queries) CountProducts(ctx context.Context) (int, error) {
	var n int
	err := q.db.QueryRow(ctx, `SELECT count(*) FROM products`).Scan(&n)
	return n, err
}

func (q *Queries) UpdateProduct(ctx context.Context, id uuid.UUID, categoryID *uuid.UUID, name, description string, priceCents int64, stock int) (Product, error) {
	row := q.db.QueryRow(ctx, `
		UPDATE products
		SET category_id=$2, name=$3, description=$4, price_cents=$5, stock=$6, updated_at=now()
		WHERE id=$1 RETURNING `+productColumns,
		id, categoryID, name, description, priceCents, stock)
	return scanProduct(row)
}

func (q *Queries) DeleteProduct(ctx context.Context, id uuid.UUID) (int64, error) {
	tag, err := q.db.Exec(ctx, `DELETE FROM products WHERE id = $1`, id)
	return tag.RowsAffected(), err
}

// DecrementStock reduces stock; the WHERE clause is a second guard
// against overselling even if the caller forgot to lock/check.
func (q *Queries) DecrementStock(ctx context.Context, id uuid.UUID, qty int) (int64, error) {
	tag, err := q.db.Exec(ctx, `
		UPDATE products SET stock = stock - $2, updated_at = now()
		WHERE id = $1 AND stock >= $2`, id, qty)
	return tag.RowsAffected(), err
}
