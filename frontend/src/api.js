// API client for the three backend services. Base URLs are baked in
// at build time from VITE_* variables (browser-side addresses, so in
// Docker Compose they point at localhost ports, not container names).
const USER_API = import.meta.env.VITE_USER_API || "http://localhost:8081";
const PRODUCT_API = import.meta.env.VITE_PRODUCT_API || "http://localhost:8082";
const ORDER_API = import.meta.env.VITE_ORDER_API || "http://localhost:8083";

async function request(base, path, { method = "GET", token, body, headers = {} } = {}) {
  let res;
  try {
    res = await fetch(base + path, {
      method,
      headers: {
        "Content-Type": "application/json",
        ...(token ? { Authorization: `Bearer ${token}` } : {}),
        ...headers,
      },
      body: body ? JSON.stringify(body) : undefined,
    });
  } catch {
    throw new Error(`Cannot reach ${base}. Is the backend running? (docker compose up)`);
  }
  if (res.status === 204) return null;
  const data = await res.json().catch(() => ({}));
  if (!res.ok) {
    throw new Error(data.error || `Request failed (${res.status})`);
  }
  return data;
}

export const api = {
  register: (name, email, password) =>
    request(USER_API, "/register", { method: "POST", body: { name, email, password } }),
  login: (email, password) =>
    request(USER_API, "/login", { method: "POST", body: { email, password } }),
  me: (token) => request(USER_API, "/me", { token }),

  listProducts: () => request(PRODUCT_API, "/products?page=1&limit=100"),
  getProduct: (id) => request(PRODUCT_API, `/products/${id}`),
  listCategories: () => request(PRODUCT_API, "/categories"),
  createProduct: (token, product) =>
    request(PRODUCT_API, "/products", { method: "POST", token, body: product }),
  updateProduct: (token, id, product) =>
    request(PRODUCT_API, `/products/${id}`, { method: "PUT", token, body: product }),
  deleteProduct: (token, id) =>
    request(PRODUCT_API, `/products/${id}`, { method: "DELETE", token }),

  // Idempotency-Key: one UUID per checkout attempt, so double-clicks
  // and network retries can never create duplicate orders.
  createOrder: (token, items, idempotencyKey) =>
    request(ORDER_API, "/orders", {
      method: "POST",
      token,
      body: { items },
      headers: { "Idempotency-Key": idempotencyKey },
    }),
  listOrders: (token) => request(ORDER_API, "/orders?page=1&limit=50", { token }),
  getOrder: (token, id) => request(ORDER_API, `/orders/${id}`, { token }),
};

export function formatCents(cents) {
  return "₹" + (cents / 100).toLocaleString("en-IN", {
    minimumFractionDigits: 2,
    maximumFractionDigits: 2,
  });
}
