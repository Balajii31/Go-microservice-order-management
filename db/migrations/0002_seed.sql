-- Demo seed data for LOCAL DEVELOPMENT ONLY.
-- Demo logins (change/remove before any real deployment):
--   admin@example.com    / admin12345    (role: admin)
--   customer@example.com / customer12345 (role: customer)
-- Passwords below are bcrypt hashes of those demo passwords.

INSERT INTO users (name, email, password_hash, role) VALUES
    ('Demo Admin', 'admin@example.com',
     '$2a$10$IZzleNcBjr9gy83SNXBdVO9Kwc0TBl8mZxcX4CCzBpKcdtQK06z2S', 'admin'),
    ('Demo Customer', 'customer@example.com',
     '$2a$10$Ji2c/GVzi1g1O6D5tx3gQOlmbEYALd4KMT2NL7gaA9dYX7ukmk0PW', 'customer')
ON CONFLICT (email) DO NOTHING;

INSERT INTO categories (name) VALUES
    ('Electronics'), ('Books'), ('Home & Kitchen')
ON CONFLICT (name) DO NOTHING;

INSERT INTO products (category_id, name, description, price_cents, stock)
SELECT c.id, p.name, p.description, p.price_cents, p.stock
FROM (VALUES
    ('Electronics', 'Wireless Mouse', '2.4GHz wireless mouse', 149900, 50),
    ('Electronics', 'Mechanical Keyboard', 'Hot-swappable mechanical keyboard', 499900, 30),
    ('Electronics', 'USB-C Hub', '7-in-1 USB-C hub', 299900, 40),
    ('Books', 'Designing Data-Intensive Applications', 'Martin Kleppmann', 89900, 25),
    ('Books', 'The Go Programming Language', 'Donovan & Kernighan', 69900, 25),
    ('Home & Kitchen', 'Steel Water Bottle 1L', 'Insulated stainless steel bottle', 49900, 100)
) AS p(category, name, description, price_cents, stock)
JOIN categories c ON c.name = p.category
WHERE NOT EXISTS (SELECT 1 FROM products WHERE products.name = p.name);
