-- name: CreateCategory :one
INSERT INTO categories (name) VALUES ($1) RETURNING *;

-- name: ListCategories :many
SELECT * FROM categories ORDER BY name;

-- name: CreateProduct :one
INSERT INTO products (category_id, name, description, price_cents, stock)
VALUES ($1, $2, $3, $4, $5) RETURNING *;

-- name: GetProduct :one
SELECT * FROM products WHERE id = $1;

-- name: GetProductForUpdate :one
SELECT * FROM products WHERE id = $1 FOR UPDATE;

-- name: ListProducts :many
SELECT * FROM products ORDER BY created_at DESC LIMIT $1 OFFSET $2;

-- name: CountProducts :one
SELECT count(*) FROM products;

-- name: UpdateProduct :one
UPDATE products
SET category_id = $2, name = $3, description = $4,
    price_cents = $5, stock = $6, updated_at = now()
WHERE id = $1 RETURNING *;

-- name: DeleteProduct :execrows
DELETE FROM products WHERE id = $1;

-- name: DecrementStock :execrows
UPDATE products SET stock = stock - $2, updated_at = now()
WHERE id = $1 AND stock >= $2;
