// Package orderapi implements the order service HTTP handlers.
//
// Phase 2: order creation writes the order (pending), its items, the
// idempotency key AND an order.created event to the transactional
// outbox in ONE DB transaction. The outbox relay publishes to
// RabbitMQ; inventory reserves stock, payment charges, and this
// service's consumer confirms/cancels the order from saga outcomes.
// Stock is no longer decremented here — reservation is asynchronous,
// so an order can be accepted (201, pending) and later cancelled if
// inventory or payment fails. That is the eventual-consistency trade.
package orderapi

import (
	"errors"
	"fmt"
	"net/http"
	"sort"

	"github.com/Balajii31/event-driven-ecommerce-oms/internal/app"
	"github.com/Balajii31/event-driven-ecommerce-oms/internal/auth"
	"github.com/Balajii31/event-driven-ecommerce-oms/internal/db"
	"github.com/Balajii31/event-driven-ecommerce-oms/internal/domain"
	"github.com/Balajii31/event-driven-ecommerce-oms/internal/events"
	"github.com/Balajii31/event-driven-ecommerce-oms/internal/httpx"
	"github.com/Balajii31/event-driven-ecommerce-oms/internal/ratelimit"
	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
)

// Register mounts order-service routes. All require authentication.
func Register(r chi.Router, deps app.Deps) {
	h := &handler{deps: deps}
	limiter := ratelimit.New(deps.Config.RateLimitRPS, deps.Config.RateLimitBurst)
	r.Group(func(r chi.Router) {
		r.Use(auth.Middleware(deps.Config.JWTSecret))
		r.With(limiter.Middleware).Post("/orders", h.createOrder)
		r.Get("/orders", h.listOrders)
		r.Get("/orders/{id}", h.getOrder)
		r.With(auth.RequireRole(auth.RoleAdmin)).
			Patch("/orders/{id}/status", h.updateStatus)
	})
}

type handler struct{ deps app.Deps }

type createOrderRequest struct {
	Items []struct {
		ProductID uuid.UUID `json:"product_id"`
		Quantity  int       `json:"quantity"`
	} `json:"items"`
}

func (h *handler) createOrder(w http.ResponseWriter, r *http.Request) {
	claims, _ := auth.FromContext(r.Context())

	// Idempotency: clients MUST send Idempotency-Key (a UUID per checkout
	// attempt). Retrying with the same key returns the original order
	// instead of creating a duplicate order / duplicate event.
	key := r.Header.Get("Idempotency-Key")
	if err := domain.ValidateIdempotencyKey(key); err != nil {
		httpx.Error(w, http.StatusBadRequest, err.Error())
		return
	}

	var req createOrderRequest
	if err := httpx.DecodeJSON(r, &req); err != nil || len(req.Items) == 0 {
		httpx.Error(w, http.StatusBadRequest, "items must be a non-empty array")
		return
	}
	// Merge duplicate product lines and sort by product ID so row locks
	// are always taken in the same order (deadlock avoidance).
	merged := map[uuid.UUID]int{}
	for _, it := range req.Items {
		if it.Quantity <= 0 {
			httpx.Error(w, http.StatusBadRequest, "quantity must be positive")
			return
		}
		merged[it.ProductID] += it.Quantity
	}
	productIDs := make([]uuid.UUID, 0, len(merged))
	for id := range merged {
		productIDs = append(productIDs, id)
	}
	sort.Slice(productIDs, func(i, j int) bool {
		return productIDs[i].String() < productIDs[j].String()
	})

	ctx := r.Context()
	tx, err := h.deps.Pool.Begin(ctx)
	if err != nil {
		h.fail(w, "begin tx", err)
		return
	}
	defer tx.Rollback(ctx) // no-op after successful Commit
	q := h.deps.Queries.WithTx(tx)

	// Replay? Return the original order with 200.
	if existing, err := q.GetIdempotentOrder(ctx, claims.UserID, key); err == nil {
		items, err := q.ListOrderItems(ctx, existing.ID)
		if err != nil {
			h.fail(w, "list items", err)
			return
		}
		httpx.JSON(w, http.StatusOK, db.OrderWithItems{Order: existing, Items: items})
		return
	} else if !errors.Is(err, pgx.ErrNoRows) {
		h.fail(w, "idempotency lookup", err)
		return
	}

	// Validate products exist and snapshot prices. Stock is NOT
	// checked/decremented here anymore: inventory-service reserves
	// asynchronously from order.created (insufficient stock then
	// cancels the order via inventory.failed).
	lines := make([]domain.LineItem, 0, len(productIDs))
	products := make(map[uuid.UUID]db.Product, len(productIDs))
	for _, id := range productIDs {
		product, err := q.GetProduct(ctx, id)
		if errors.Is(err, pgx.ErrNoRows) {
			httpx.Error(w, http.StatusBadRequest,
				fmt.Sprintf("product %s not found", id))
			return
		}
		if err != nil {
			h.fail(w, "get product", err)
			return
		}
		products[id] = product
		lines = append(lines, domain.LineItem{
			ProductID: id.String(), Quantity: merged[id],
			PriceCents: product.PriceCents,
		})
	}
	total, err := domain.TotalCents(lines)
	if err != nil {
		httpx.Error(w, http.StatusBadRequest, err.Error())
		return
	}

	order, err := q.CreateOrder(ctx, claims.UserID, total)
	if err != nil {
		h.fail(w, "create order", err)
		return
	}
	items := make([]db.OrderItem, 0, len(productIDs))
	eventItems := make([]events.OrderItem, 0, len(productIDs))
	for _, id := range productIDs {
		item, err := q.CreateOrderItem(ctx, order.ID, id, merged[id], products[id].PriceCents)
		if err != nil {
			h.fail(w, "create order item", err)
			return
		}
		items = append(items, item)
		eventItems = append(eventItems, events.OrderItem{
			ProductID: id, Quantity: merged[id],
			PriceCents: products[id].PriceCents,
		})
	}
	if err := q.SaveIdempotencyKey(ctx, claims.UserID, key, order.ID); err != nil {
		h.fail(w, "save idempotency key", err)
		return
	}
	// Transactional outbox: order.created is written in the SAME
	// transaction as the order. The relay publishes it to RabbitMQ;
	// the event can neither be lost nor sent for a rolled-back order.
	env, err := events.NewEnvelope(events.OrderCreated, order.ID,
		events.OrderCreatedData{
			OrderID: order.ID, UserID: claims.UserID,
			TotalCents: total, Items: eventItems,
		})
	if err != nil {
		h.fail(w, "build order.created event", err)
		return
	}
	if err := events.InsertOutbox(ctx, tx, env); err != nil {
		h.fail(w, "insert outbox event", err)
		return
	}
	if err := tx.Commit(ctx); err != nil {
		h.fail(w, "commit", err)
		return
	}

	h.deps.Logger.Info("order created (pending saga)",
		"order_id", order.ID, "total_cents", total, "event_id", env.ID)
	httpx.JSON(w, http.StatusCreated, db.OrderWithItems{Order: order, Items: items})
}

func (h *handler) listOrders(w http.ResponseWriter, r *http.Request) {
	claims, _ := auth.FromContext(r.Context())
	page, limit := httpx.Pagination(r)

	var userID *uuid.UUID // nil = all orders (admin)
	if claims.Role != auth.RoleAdmin {
		userID = &claims.UserID
	}
	orders, err := h.deps.Queries.ListOrders(r.Context(), userID, limit, (page-1)*limit)
	if err != nil {
		h.fail(w, "list orders", err)
		return
	}
	total, err := h.deps.Queries.CountOrders(r.Context(), userID)
	if err != nil {
		h.fail(w, "count orders", err)
		return
	}
	if orders == nil {
		orders = []db.Order{}
	}
	httpx.JSON(w, http.StatusOK, httpx.Page[db.Order]{
		Data: orders, Page: page, Limit: limit, Total: total,
	})
}

func (h *handler) getOrder(w http.ResponseWriter, r *http.Request) {
	claims, _ := auth.FromContext(r.Context())
	id, err := uuid.Parse(chi.URLParam(r, "id"))
	if err != nil {
		httpx.Error(w, http.StatusBadRequest, "invalid order id")
		return
	}
	order, err := h.deps.Queries.GetOrder(r.Context(), id)
	if errors.Is(err, pgx.ErrNoRows) ||
		(err == nil && claims.Role != auth.RoleAdmin && order.UserID != claims.UserID) {
		// 404 (not 403) for other customers' orders: don't leak existence.
		httpx.Error(w, http.StatusNotFound, "order not found")
		return
	}
	if err != nil {
		h.fail(w, "get order", err)
		return
	}
	items, err := h.deps.Queries.ListOrderItems(r.Context(), order.ID)
	if err != nil {
		h.fail(w, "list items", err)
		return
	}
	httpx.JSON(w, http.StatusOK, db.OrderWithItems{Order: order, Items: items})
}

func (h *handler) updateStatus(w http.ResponseWriter, r *http.Request) {
	id, err := uuid.Parse(chi.URLParam(r, "id"))
	if err != nil {
		httpx.Error(w, http.StatusBadRequest, "invalid order id")
		return
	}
	var req struct {
		Status string `json:"status"`
	}
	if err := httpx.DecodeJSON(r, &req); err != nil || req.Status == "" {
		httpx.Error(w, http.StatusBadRequest, "status is required")
		return
	}
	order, err := h.deps.Queries.GetOrder(r.Context(), id)
	if errors.Is(err, pgx.ErrNoRows) {
		httpx.Error(w, http.StatusNotFound, "order not found")
		return
	}
	if err != nil {
		h.fail(w, "get order", err)
		return
	}
	if !domain.ValidTransition(order.Status, req.Status) {
		httpx.Error(w, http.StatusConflict, fmt.Sprintf(
			"cannot transition order from %s to %s", order.Status, req.Status))
		return
	}
	updated, err := h.deps.Queries.UpdateOrderStatus(r.Context(), id, req.Status)
	if err != nil {
		h.fail(w, "update status", err)
		return
	}
	httpx.JSON(w, http.StatusOK, updated)
}

func (h *handler) fail(w http.ResponseWriter, op string, err error) {
	h.deps.Logger.Error(op, "error", err)
	httpx.Error(w, http.StatusInternalServerError, "internal error")
}
