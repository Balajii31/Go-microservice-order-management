// Package userapi implements the user service HTTP handlers:
// registration, login (JWT), profile, and admin user listing.
package userapi

import (
	"errors"
	"net/http"
	"strings"

	"github.com/Balajii31/event-driven-ecommerce-oms/internal/app"
	"github.com/Balajii31/event-driven-ecommerce-oms/internal/auth"
	"github.com/Balajii31/event-driven-ecommerce-oms/internal/db"
	"github.com/Balajii31/event-driven-ecommerce-oms/internal/httpx"
	"github.com/Balajii31/event-driven-ecommerce-oms/internal/ratelimit"
	"github.com/go-chi/chi/v5"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
)

// Register mounts user-service routes.
func Register(r chi.Router, deps app.Deps) {
	h := &handler{deps: deps}
	// Strict per-IP limit on credential endpoints (brute-force defence).
	authLimiter := ratelimit.New(deps.Config.AuthRateLimitRPS, deps.Config.AuthRateLimitBurst)
	r.With(authLimiter.Middleware).Post("/register", h.register)
	r.With(authLimiter.Middleware).Post("/login", h.login)
	r.Group(func(r chi.Router) {
		r.Use(auth.Middleware(deps.Config.JWTSecret))
		r.Get("/me", h.me)
		r.With(auth.RequireRole(auth.RoleAdmin)).Get("/users", h.listUsers)
	})
}

type handler struct{ deps app.Deps }

type registerRequest struct {
	Name     string `json:"name"`
	Email    string `json:"email"`
	Password string `json:"password"`
}

func (h *handler) register(w http.ResponseWriter, r *http.Request) {
	var req registerRequest
	if err := httpx.DecodeJSON(r, &req); err != nil {
		httpx.Error(w, http.StatusBadRequest, "invalid JSON body")
		return
	}
	req.Email = strings.ToLower(strings.TrimSpace(req.Email))
	if req.Name == "" || !strings.Contains(req.Email, "@") || len(req.Password) < 8 {
		httpx.Error(w, http.StatusBadRequest,
			"name, valid email and password (min 8 chars) are required")
		return
	}
	hash, err := auth.HashPassword(req.Password)
	if err != nil {
		h.deps.Logger.Error("hash password", "error", err)
		httpx.Error(w, http.StatusInternalServerError, "internal error")
		return
	}
	// Self-registration always creates a customer. Admins are created
	// via seed SQL / direct DB access (see db/migrations/0002_seed.sql).
	user, err := h.deps.Queries.CreateUser(r.Context(), req.Name, req.Email, hash, auth.RoleCustomer)
	if err != nil {
		var pgErr *pgconn.PgError
		if errors.As(err, &pgErr) && pgErr.Code == "23505" { // unique_violation
			httpx.Error(w, http.StatusConflict, "email already registered")
			return
		}
		h.deps.Logger.Error("create user", "error", err)
		httpx.Error(w, http.StatusInternalServerError, "internal error")
		return
	}
	httpx.JSON(w, http.StatusCreated, user)
}

type loginRequest struct {
	Email    string `json:"email"`
	Password string `json:"password"`
}

func (h *handler) login(w http.ResponseWriter, r *http.Request) {
	var req loginRequest
	if err := httpx.DecodeJSON(r, &req); err != nil {
		httpx.Error(w, http.StatusBadRequest, "invalid JSON body")
		return
	}
	user, err := h.deps.Queries.GetUserByEmail(r.Context(),
		strings.ToLower(strings.TrimSpace(req.Email)))
	// Same response for unknown email and wrong password (no enumeration).
	if err != nil || !auth.CheckPassword(user.PasswordHash, req.Password) {
		httpx.Error(w, http.StatusUnauthorized, "invalid email or password")
		return
	}
	token, err := auth.IssueToken(h.deps.Config.JWTSecret, user.ID, user.Email,
		user.Role, h.deps.Config.JWTExpiry)
	if err != nil {
		h.deps.Logger.Error("issue token", "error", err)
		httpx.Error(w, http.StatusInternalServerError, "internal error")
		return
	}
	httpx.JSON(w, http.StatusOK, map[string]any{
		"token": token,
		"user":  user,
	})
}

func (h *handler) me(w http.ResponseWriter, r *http.Request) {
	claims, _ := auth.FromContext(r.Context())
	user, err := h.deps.Queries.GetUserByID(r.Context(), claims.UserID)
	if errors.Is(err, pgx.ErrNoRows) {
		httpx.Error(w, http.StatusNotFound, "user not found")
		return
	}
	if err != nil {
		h.deps.Logger.Error("get user", "error", err)
		httpx.Error(w, http.StatusInternalServerError, "internal error")
		return
	}
	httpx.JSON(w, http.StatusOK, user)
}

func (h *handler) listUsers(w http.ResponseWriter, r *http.Request) {
	page, limit := httpx.Pagination(r)
	users, err := h.deps.Queries.ListUsers(r.Context(), limit, (page-1)*limit)
	if err != nil {
		h.deps.Logger.Error("list users", "error", err)
		httpx.Error(w, http.StatusInternalServerError, "internal error")
		return
	}
	total, err := h.deps.Queries.CountUsers(r.Context())
	if err != nil {
		h.deps.Logger.Error("count users", "error", err)
		httpx.Error(w, http.StatusInternalServerError, "internal error")
		return
	}
	if users == nil {
		users = []db.User{}
	}
	httpx.JSON(w, http.StatusOK, httpx.Page[db.User]{
		Data: users, Page: page, Limit: limit, Total: total,
	})
}
