// Package productapi implements the product service HTTP handlers:
// public catalogue reads (Redis cache-aside, Phase 2), admin-only
// writes with cache invalidation, categories, pagination, and
// per-IP rate limiting on public endpoints.
package productapi

import (
	"encoding/json"
	"errors"
	"net/http"

	"github.com/Balajii31/event-driven-ecommerce-oms/internal/app"
	"github.com/Balajii31/event-driven-ecommerce-oms/internal/auth"
	"github.com/Balajii31/event-driven-ecommerce-oms/internal/cache"
	"github.com/Balajii31/event-driven-ecommerce-oms/internal/db"
	"github.com/Balajii31/event-driven-ecommerce-oms/internal/httpx"
	"github.com/Balajii31/event-driven-ecommerce-oms/internal/ratelimit"
	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
)

// Register mounts product-service routes.
func Register(r chi.Router, deps app.Deps) {
	h := &handler{deps: deps}
	limiter := ratelimit.New(deps.Config.RateLimitRPS, deps.Config.RateLimitBurst)

	// Public catalogue (rate-limited, Redis-cached).
	r.Group(func(r chi.Router) {
		r.Use(limiter.Middleware)
		r.Get("/products", h.listProducts)
		r.Get("/products/{id}", h.getProduct)
		r.Get("/categories", h.listCategories)
	})

	// Admin-only writes.
	r.Group(func(r chi.Router) {
		r.Use(auth.Middleware(deps.Config.JWTSecret))
		r.Use(auth.RequireRole(auth.RoleAdmin))
		r.Post("/products", h.createProduct)
		r.Put("/products/{id}", h.updateProduct)
		r.Delete("/products/{id}", h.deleteProduct)
		r.Post("/categories", h.createCategory)
	})
}

type handler struct{ deps app.Deps }

type productRequest struct {
	CategoryID  *uuid.UUID `json:"category_id"`
	Name        string     `json:"name"`
	Description string     `json:"description"`
	PriceCents  int64      `json:"price_cents"`
	Stock       int        `json:"stock"`
}

func (req productRequest) valid() bool {
	return req.Name != "" && req.PriceCents >= 0 && req.Stock >= 0
}

func (h *handler) listProducts(w http.ResponseWriter, r *http.Request) {
	page, limit := httpx.Pagination(r)
	// Cache-aside: serve the page from Redis when present.
	key := cache.ProductListKey(page, limit)
	if body, ok := h.deps.Cache.GetJSON(r.Context(), key); ok {
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("X-Cache", "HIT")
		_, _ = w.Write(body)
		return
	}
	products, err := h.deps.Queries.ListProducts(r.Context(), limit, (page-1)*limit)
	if err != nil {
		h.fail(w, "list products", err)
		return
	}
	total, err := h.deps.Queries.CountProducts(r.Context())
	if err != nil {
		h.fail(w, "count products", err)
		return
	}
	if products == nil {
		products = []db.Product{}
	}
	resp := httpx.Page[db.Product]{
		Data: products, Page: page, Limit: limit, Total: total,
	}
	h.deps.Cache.SetJSON(r.Context(), key, resp)
	w.Header().Set("X-Cache", "MISS")
	httpx.JSON(w, http.StatusOK, resp)
}

func (h *handler) getProduct(w http.ResponseWriter, r *http.Request) {
	id, err := uuid.Parse(chi.URLParam(r, "id"))
	if err != nil {
		httpx.Error(w, http.StatusBadRequest, "invalid product id")
		return
	}
	key := cache.ProductKey(id)
	if body, ok := h.deps.Cache.GetJSON(r.Context(), key); ok {
		// Validate it still parses before serving (defence in depth).
		var cached db.Product
		if json.Unmarshal(body, &cached) == nil {
			w.Header().Set("Content-Type", "application/json")
			w.Header().Set("X-Cache", "HIT")
			_, _ = w.Write(body)
			return
		}
	}
	product, err := h.deps.Queries.GetProduct(r.Context(), id)
	if errors.Is(err, pgx.ErrNoRows) {
		httpx.Error(w, http.StatusNotFound, "product not found")
		return
	}
	if err != nil {
		h.fail(w, "get product", err)
		return
	}
	h.deps.Cache.SetJSON(r.Context(), key, product)
	w.Header().Set("X-Cache", "MISS")
	httpx.JSON(w, http.StatusOK, product)
}

func (h *handler) createProduct(w http.ResponseWriter, r *http.Request) {
	var req productRequest
	if err := httpx.DecodeJSON(r, &req); err != nil || !req.valid() {
		httpx.Error(w, http.StatusBadRequest,
			"name is required; price_cents and stock must be >= 0")
		return
	}
	product, err := h.deps.Queries.CreateProduct(r.Context(), req.CategoryID,
		req.Name, req.Description, req.PriceCents, req.Stock)
	if err != nil {
		h.fail(w, "create product", err)
		return
	}
	h.deps.Cache.InvalidateProductLists(r.Context())
	httpx.JSON(w, http.StatusCreated, product)
}

func (h *handler) updateProduct(w http.ResponseWriter, r *http.Request) {
	id, err := uuid.Parse(chi.URLParam(r, "id"))
	if err != nil {
		httpx.Error(w, http.StatusBadRequest, "invalid product id")
		return
	}
	var req productRequest
	if err := httpx.DecodeJSON(r, &req); err != nil || !req.valid() {
		httpx.Error(w, http.StatusBadRequest,
			"name is required; price_cents and stock must be >= 0")
		return
	}
	product, err := h.deps.Queries.UpdateProduct(r.Context(), id, req.CategoryID,
		req.Name, req.Description, req.PriceCents, req.Stock)
	if errors.Is(err, pgx.ErrNoRows) {
		httpx.Error(w, http.StatusNotFound, "product not found")
		return
	}
	if err != nil {
		h.fail(w, "update product", err)
		return
	}
	h.deps.Cache.InvalidateProduct(r.Context(), id)
	httpx.JSON(w, http.StatusOK, product)
}

func (h *handler) deleteProduct(w http.ResponseWriter, r *http.Request) {
	id, err := uuid.Parse(chi.URLParam(r, "id"))
	if err != nil {
		httpx.Error(w, http.StatusBadRequest, "invalid product id")
		return
	}
	n, err := h.deps.Queries.DeleteProduct(r.Context(), id)
	if err != nil {
		// FK violation: product is referenced by existing orders.
		var pgErr *pgconn.PgError
		if errors.As(err, &pgErr) && pgErr.Code == "23503" {
			httpx.Error(w, http.StatusConflict,
				"product has orders and cannot be deleted")
			return
		}
		h.fail(w, "delete product", err)
		return
	}
	if n == 0 {
		httpx.Error(w, http.StatusNotFound, "product not found")
		return
	}
	h.deps.Cache.InvalidateProduct(r.Context(), id)
	w.WriteHeader(http.StatusNoContent)
}

func (h *handler) listCategories(w http.ResponseWriter, r *http.Request) {
	cats, err := h.deps.Queries.ListCategories(r.Context())
	if err != nil {
		h.fail(w, "list categories", err)
		return
	}
	if cats == nil {
		cats = []db.Category{}
	}
	httpx.JSON(w, http.StatusOK, map[string]any{"data": cats})
}

func (h *handler) createCategory(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Name string `json:"name"`
	}
	if err := httpx.DecodeJSON(r, &req); err != nil || req.Name == "" {
		httpx.Error(w, http.StatusBadRequest, "name is required")
		return
	}
	cat, err := h.deps.Queries.CreateCategory(r.Context(), req.Name)
	if err != nil {
		var pgErr *pgconn.PgError
		if errors.As(err, &pgErr) && pgErr.Code == "23505" {
			httpx.Error(w, http.StatusConflict, "category already exists")
			return
		}
		h.fail(w, "create category", err)
		return
	}
	httpx.JSON(w, http.StatusCreated, cat)
}

func (h *handler) fail(w http.ResponseWriter, op string, err error) {
	h.deps.Logger.Error(op, "error", err)
	httpx.Error(w, http.StatusInternalServerError, "internal error")
}
