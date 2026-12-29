// Package domain holds pure business rules that can be unit-tested
// without a database: order totals, status transitions, idempotency keys.
package domain

import (
	"errors"
	"fmt"
	"strings"
)

// Order statuses and their lifecycle:
//
//	pending -> confirmed -> shipped -> delivered
//	pending -> cancelled
//	confirmed -> cancelled
const (
	StatusPending   = "pending"
	StatusConfirmed = "confirmed"
	StatusShipped   = "shipped"
	StatusDelivered = "delivered"
	StatusCancelled = "cancelled"
)

var transitions = map[string][]string{
	StatusPending:   {StatusConfirmed, StatusCancelled},
	StatusConfirmed: {StatusShipped, StatusCancelled},
	StatusShipped:   {StatusDelivered},
	StatusDelivered: {},
	StatusCancelled: {},
}

// ValidTransition reports whether an order may move from -> to.
func ValidTransition(from, to string) bool {
	for _, allowed := range transitions[from] {
		if allowed == to {
			return true
		}
	}
	return false
}

// LineItem is one priced line of an order. Money is integer cents
// everywhere to avoid floating-point rounding errors.
type LineItem struct {
	ProductID  string
	Quantity   int
	PriceCents int64
}

// TotalCents sums quantity*price across line items.
func TotalCents(items []LineItem) (int64, error) {
	if len(items) == 0 {
		return 0, errors.New("order must contain at least one item")
	}
	var total int64
	for _, it := range items {
		if it.Quantity <= 0 {
			return 0, fmt.Errorf("quantity for product %s must be positive", it.ProductID)
		}
		if it.PriceCents < 0 {
			return 0, fmt.Errorf("price for product %s must not be negative", it.ProductID)
		}
		total += int64(it.Quantity) * it.PriceCents
	}
	return total, nil
}

// ValidateIdempotencyKey enforces the client-supplied key contract:
// required, 8-128 chars, no whitespace. Clients should send a UUID.
func ValidateIdempotencyKey(key string) error {
	key = strings.TrimSpace(key)
	if key == "" {
		return errors.New("Idempotency-Key header is required")
	}
	if len(key) < 8 || len(key) > 128 {
		return errors.New("Idempotency-Key must be 8-128 characters")
	}
	if strings.ContainsAny(key, " \t\r\n") {
		return errors.New("Idempotency-Key must not contain whitespace")
	}
	return nil
}
