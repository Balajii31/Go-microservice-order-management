import { useCallback, useEffect, useMemo, useRef, useState } from "react";
import { api, formatCents } from "./api.js";

// Single-page storefront for the OMS backend. Views: shop, product
// detail, cart/checkout, my orders, order detail, admin products.
// Order status is event-driven on the backend (pending -> confirmed
// after inventory + payment saga), so the order page polls briefly
// after checkout to show the saga completing live.

const STATUS_LABEL = {
  pending: "Pending — reserving stock & processing payment…",
  confirmed: "Confirmed — payment received",
  shipped: "Shipped",
  delivered: "Delivered",
  cancelled: "Cancelled (stock or payment failed)",
};

export default function App() {
  const [user, setUser] = useState(() => {
    try { return JSON.parse(localStorage.getItem("oms_user")); } catch { return null; }
  });
  const [token, setToken] = useState(() => localStorage.getItem("oms_token") || "");
  const [view, setView] = useState({ name: "shop" });
  const [cart, setCart] = useState(() => {
    try { return JSON.parse(localStorage.getItem("oms_cart")) || {}; } catch { return {}; }
  });
  const [notice, setNotice] = useState("");

  useEffect(() => { localStorage.setItem("oms_cart", JSON.stringify(cart)); }, [cart]);

  const cartCount = Object.values(cart).reduce((a, b) => a + b, 0);

  function onAuth(newToken, newUser) {
    localStorage.setItem("oms_token", newToken);
    localStorage.setItem("oms_user", JSON.stringify(newUser));
    setToken(newToken);
    setUser(newUser);
    setView({ name: "shop" });
  }
  function logout() {
    localStorage.removeItem("oms_token");
    localStorage.removeItem("oms_user");
    setToken(""); setUser(null); setView({ name: "shop" });
  }
  function addToCart(product) {
    setCart((c) => ({ ...c, [product.id]: Math.min((c[product.id] || 0) + 1, product.stock) }));
    setNotice(`${product.name} added to cart`);
  }

  return (
    <div className="app">
      <header className="topbar">
        <button className="brand" onClick={() => setView({ name: "shop" })}>
          OMS Store
        </button>
        <nav>
          <button onClick={() => setView({ name: "shop" })}>Shop</button>
          <button onClick={() => setView({ name: "cart" })}>
            Cart{cartCount ? ` (${cartCount})` : ""}
          </button>
          {user && <button onClick={() => setView({ name: "orders" })}>My Orders</button>}
          {user?.role === "admin" && (
            <button onClick={() => setView({ name: "admin" })}>Admin</button>
          )}
          {user ? (
            <>
              <span className="who">{user.name} ({user.role})</span>
              <button onClick={logout}>Logout</button>
            </>
          ) : (
            <button className="primary" onClick={() => setView({ name: "auth" })}>
              Login / Register
            </button>
          )}
        </nav>
      </header>

      {notice && (
        <div className="notice" onClick={() => setNotice("")}>{notice}</div>
      )}

      <main>
        {view.name === "shop" && (
          <Shop onOpen={(p) => setView({ name: "product", product: p })}
                onAdd={addToCart} />
        )}
        {view.name === "product" && (
          <ProductDetail product={view.product} onAdd={addToCart}
                         onBack={() => setView({ name: "shop" })} />
        )}
        {view.name === "auth" && <Auth onAuth={onAuth} />}
        {view.name === "cart" && (
          <Cart cart={cart} setCart={setCart} user={user} token={token}
                onNeedAuth={() => setView({ name: "auth" })}
                onOrdered={(order) => setView({ name: "order", order })} />
        )}
        {view.name === "orders" && (
          <Orders token={token}
                  onOpen={(order) => setView({ name: "order", order })} />
        )}
        {view.name === "order" && (
          <OrderDetail token={token} initial={view.order}
                       onBack={() => setView({ name: "orders" })} />
        )}
        {view.name === "admin" && user?.role === "admin" && (
          <AdminProducts token={token} />
        )}
      </main>

      <footer>
        Go microservices · RabbitMQ saga · Redis cache · PostgreSQL —
        order status updates asynchronously after checkout.
      </footer>
    </div>
  );
}

function useProducts() {
  const [state, setState] = useState({ loading: true, error: "", products: [] });
  const reload = useCallback(async () => {
    setState((s) => ({ ...s, loading: true, error: "" }));
    try {
      const data = await api.listProducts();
      setState({ loading: false, error: "", products: data.data || [] });
    } catch (e) {
      setState({ loading: false, error: e.message, products: [] });
    }
  }, []);
  useEffect(() => { reload(); }, [reload]);
  return { ...state, reload };
}

function Shop({ onOpen, onAdd }) {
  const { loading, error, products, reload } = useProducts();
  const [query, setQuery] = useState("");
  const visible = useMemo(() => {
    const q = query.trim().toLowerCase();
    if (!q) return products;
    return products.filter((p) =>
      (p.name + " " + p.description).toLowerCase().includes(q));
  }, [products, query]);

  if (loading) return <p className="state">Loading products…</p>;
  if (error) return (
    <div className="state error">
      <p>{error}</p>
      <button onClick={reload}>Retry</button>
    </div>
  );
  return (
    <section>
      <div className="toolbar">
        <h1>Products</h1>
        <input placeholder="Search products…" value={query}
               onChange={(e) => setQuery(e.target.value)} />
      </div>
      {visible.length === 0 && <p className="state">No products match “{query}”.</p>}
      <div className="grid">
        {visible.map((p) => (
          <article key={p.id} className="card">
            <h3>
              <button className="link" onClick={() => onOpen(p)}>{p.name}</button>
            </h3>
            <p className="muted">{p.description}</p>
            <p className="price">{formatCents(p.price_cents)}</p>
            <p className={p.stock > 0 ? "stock" : "stock out"}>
              {p.stock > 0 ? `${p.stock} in stock` : "Out of stock"}
            </p>
            <button className="primary" disabled={p.stock === 0}
                    onClick={() => onAdd(p)}>
              Add to cart
            </button>
          </article>
        ))}
      </div>
    </section>
  );
}

function ProductDetail({ product, onAdd, onBack }) {
  const [fresh, setFresh] = useState(product);
  useEffect(() => {
    api.getProduct(product.id).then(setFresh).catch(() => {});
  }, [product.id]);
  return (
    <section className="panel">
      <button onClick={onBack}>← Back to shop</button>
      <h1>{fresh.name}</h1>
      <p>{fresh.description}</p>
      <p className="price big">{formatCents(fresh.price_cents)}</p>
      <p className={fresh.stock > 0 ? "stock" : "stock out"}>
        {fresh.stock > 0 ? `${fresh.stock} in stock` : "Out of stock"}
      </p>
      <button className="primary" disabled={fresh.stock === 0}
              onClick={() => onAdd(fresh)}>
        Add to cart
      </button>
    </section>
  );
}

function Auth({ onAuth }) {
  const [mode, setMode] = useState("login");
  const [form, setForm] = useState({ name: "", email: "", password: "" });
  const [error, setError] = useState("");
  const [busy, setBusy] = useState(false);

  async function submit(e) {
    e.preventDefault();
    setBusy(true); setError("");
    try {
      if (mode === "register") {
        await api.register(form.name, form.email, form.password);
      }
      const data = await api.login(form.email, form.password);
      onAuth(data.token, data.user);
    } catch (err) {
      setError(err.message);
    } finally {
      setBusy(false);
    }
  }
  const set = (k) => (e) => setForm({ ...form, [k]: e.target.value });
  return (
    <section className="panel narrow">
      <h1>{mode === "login" ? "Login" : "Create account"}</h1>
      <form onSubmit={submit}>
        {mode === "register" && (
          <label>Name<input required value={form.name} onChange={set("name")} /></label>
        )}
        <label>Email<input required type="email" value={form.email} onChange={set("email")} /></label>
        <label>Password
          <input required type="password" minLength={8}
                 value={form.password} onChange={set("password")} />
        </label>
        {error && <p className="error">{error}</p>}
        <button className="primary" disabled={busy}>
          {busy ? "Please wait…" : mode === "login" ? "Login" : "Register & login"}
        </button>
      </form>
      <p className="muted">
        {mode === "login" ? "New here? " : "Already registered? "}
        <button className="link"
                onClick={() => setMode(mode === "login" ? "register" : "login")}>
          {mode === "login" ? "Create an account" : "Login"}
        </button>
      </p>
      <p className="muted small">
        Demo logins (local seed): customer@example.com / customer12345 ·
        admin@example.com / admin12345
      </p>
    </section>
  );
}

function Cart({ cart, setCart, user, token, onNeedAuth, onOrdered }) {
  const { loading, error, products } = useProducts();
  const [busy, setBusy] = useState(false);
  const [checkoutError, setCheckoutError] = useState("");
  // One idempotency key per checkout attempt: regenerated only after
  // a successful order, so retries of THIS attempt are deduplicated.
  const idempotencyKey = useRef(crypto.randomUUID());

  const lines = Object.entries(cart)
    .map(([id, qty]) => ({ product: products.find((p) => p.id === id), qty }))
    .filter((l) => l.product && l.qty > 0);
  const total = lines.reduce((sum, l) => sum + l.product.price_cents * l.qty, 0);

  async function checkout() {
    if (!user) { onNeedAuth(); return; }
    setBusy(true); setCheckoutError("");
    try {
      const order = await api.createOrder(
        token,
        lines.map((l) => ({ product_id: l.product.id, quantity: l.qty })),
        idempotencyKey.current,
      );
      idempotencyKey.current = crypto.randomUUID();
      setCart({});
      onOrdered(order);
    } catch (e) {
      setCheckoutError(e.message);
    } finally {
      setBusy(false);
    }
  }

  if (loading) return <p className="state">Loading cart…</p>;
  if (error) return <p className="state error">{error}</p>;
  if (lines.length === 0) return <p className="state">Your cart is empty.</p>;
  return (
    <section className="panel">
      <h1>Cart</h1>
      <table>
        <thead><tr><th>Product</th><th>Qty</th><th>Price</th><th></th></tr></thead>
        <tbody>
          {lines.map(({ product, qty }) => (
            <tr key={product.id}>
              <td>{product.name}</td>
              <td>
                <button onClick={() => setCart({ ...cart, [product.id]: qty - 1 })}>−</button>
                {" "}{qty}{" "}
                <button disabled={qty >= product.stock}
                        onClick={() => setCart({ ...cart, [product.id]: qty + 1 })}>+</button>
              </td>
              <td>{formatCents(product.price_cents * qty)}</td>
              <td>
                <button onClick={() => {
                  const next = { ...cart }; delete next[product.id]; setCart(next);
                }}>Remove</button>
              </td>
            </tr>
          ))}
        </tbody>
      </table>
      <p className="price big">Total: {formatCents(total)}</p>
      {checkoutError && <p className="error">{checkoutError}</p>}
      <button className="primary" disabled={busy} onClick={checkout}>
        {busy ? "Placing order…" : user ? "Checkout" : "Login to checkout"}
      </button>
      <p className="muted small">
        Checkout is idempotent — safe to retry. Stock reservation and
        payment then complete asynchronously via RabbitMQ events.
      </p>
    </section>
  );
}

function Orders({ token, onOpen }) {
  const [state, setState] = useState({ loading: true, error: "", orders: [] });
  useEffect(() => {
    api.listOrders(token)
      .then((d) => setState({ loading: false, error: "", orders: d.data || [] }))
      .catch((e) => setState({ loading: false, error: e.message, orders: [] }));
  }, [token]);
  if (state.loading) return <p className="state">Loading orders…</p>;
  if (state.error) return <p className="state error">{state.error}</p>;
  if (state.orders.length === 0) return <p className="state">No orders yet.</p>;
  return (
    <section className="panel">
      <h1>My Orders</h1>
      <table>
        <thead><tr><th>Order</th><th>Status</th><th>Total</th><th>Placed</th></tr></thead>
        <tbody>
          {state.orders.map((o) => (
            <tr key={o.id}>
              <td>
                <button className="link" onClick={() => onOpen(o)}>
                  {o.id.slice(0, 8)}…
                </button>
              </td>
              <td><StatusBadge status={o.status} /></td>
              <td>{formatCents(o.total_cents)}</td>
              <td>{new Date(o.created_at).toLocaleString()}</td>
            </tr>
          ))}
        </tbody>
      </table>
    </section>
  );
}

function OrderDetail({ token, initial, onBack }) {
  const [order, setOrder] = useState(initial);
  const [error, setError] = useState("");
  // Poll while pending: the saga (inventory -> payment) usually
  // confirms within a second or two; watch it happen live.
  useEffect(() => {
    if (order.status !== "pending") return;
    const timer = setInterval(async () => {
      try {
        const fresh = await api.getOrder(token, order.id);
        setOrder(fresh);
        if (fresh.status !== "pending") clearInterval(timer);
      } catch (e) {
        setError(e.message);
        clearInterval(timer);
      }
    }, 1500);
    const stop = setTimeout(() => clearInterval(timer), 30000);
    return () => { clearInterval(timer); clearTimeout(stop); };
  }, [token, order.id, order.status]);

  return (
    <section className="panel">
      <button onClick={onBack}>← My orders</button>
      <h1>Order {order.id.slice(0, 8)}…</h1>
      <p><StatusBadge status={order.status} /></p>
      <p className="muted">{STATUS_LABEL[order.status] || order.status}</p>
      {error && <p className="error">{error}</p>}
      <table>
        <thead><tr><th>Product</th><th>Qty</th><th>Price</th></tr></thead>
        <tbody>
          {(order.items || []).map((it) => (
            <tr key={it.id}>
              <td>{it.product_id.slice(0, 8)}…</td>
              <td>{it.quantity}</td>
              <td>{formatCents(it.price_cents * it.quantity)}</td>
            </tr>
          ))}
        </tbody>
      </table>
      <p className="price big">Total: {formatCents(order.total_cents)}</p>
      <p className="muted small">Placed {new Date(order.created_at).toLocaleString()}</p>
    </section>
  );
}

function StatusBadge({ status }) {
  return <span className={`badge ${status}`}>{status}</span>;
}

function AdminProducts({ token }) {
  const { loading, error, products, reload } = useProducts();
  const empty = { name: "", description: "", price_cents: 0, stock: 0 };
  const [form, setForm] = useState(empty);
  const [editing, setEditing] = useState(null);
  const [formError, setFormError] = useState("");

  async function submit(e) {
    e.preventDefault();
    setFormError("");
    const payload = {
      name: form.name, description: form.description,
      price_cents: Number(form.price_cents), stock: Number(form.stock),
    };
    try {
      if (editing) await api.updateProduct(token, editing, payload);
      else await api.createProduct(token, payload);
      setForm(empty); setEditing(null);
      reload();
    } catch (err) {
      setFormError(err.message);
    }
  }
  const set = (k) => (e) => setForm({ ...form, [k]: e.target.value });

  return (
    <section className="panel">
      <h1>Admin — Products</h1>
      <form onSubmit={submit} className="admin-form">
        <label>Name<input required value={form.name} onChange={set("name")} /></label>
        <label>Description<input value={form.description} onChange={set("description")} /></label>
        <label>Price (cents)
          <input required type="number" min="0" value={form.price_cents} onChange={set("price_cents")} />
        </label>
        <label>Stock
          <input required type="number" min="0" value={form.stock} onChange={set("stock")} />
        </label>
        {formError && <p className="error">{formError}</p>}
        <button className="primary">{editing ? "Save changes" : "Create product"}</button>
        {editing && (
          <button type="button" onClick={() => { setEditing(null); setForm(empty); }}>
            Cancel edit
          </button>
        )}
      </form>
      {loading && <p className="state">Loading…</p>}
      {error && <p className="state error">{error}</p>}
      <table>
        <thead><tr><th>Name</th><th>Price</th><th>Stock</th><th></th></tr></thead>
        <tbody>
          {products.map((p) => (
            <tr key={p.id}>
              <td>{p.name}</td>
              <td>{formatCents(p.price_cents)}</td>
              <td>{p.stock}</td>
              <td>
                <button onClick={() => {
                  setEditing(p.id);
                  setForm({ name: p.name, description: p.description,
                            price_cents: p.price_cents, stock: p.stock });
                }}>Edit</button>{" "}
                <button onClick={async () => {
                  try { await api.deleteProduct(token, p.id); reload(); }
                  catch (e) { setFormError(e.message); }
                }}>Delete</button>
              </td>
            </tr>
          ))}
        </tbody>
      </table>
    </section>
  );
}
