// Package events defines the event contracts and RabbitMQ plumbing
// for the Phase 2 saga:
//
//	order.created        (order-service, via transactional outbox)
//	  -> inventory-service reserves stock
//	inventory.reserved / inventory.failed
//	  -> payment-service charges (simulated)
//	payment.completed / payment.failed
//	  -> order-service confirms / cancels the order
//	  -> inventory-service releases stock on payment.failed (compensation)
//	  -> notification-service "emails" the customer on payment.completed
//
// Delivery is at-least-once (outbox relay + RabbitMQ). Every consumer
// is idempotent via the processed_events table, so duplicates are safe.
package events

import (
	"encoding/json"
	"fmt"
	"time"

	"github.com/google/uuid"
)

// Exchange names. All domain events go to Exchange; dead letters to DLX.
const (
	Exchange = "oms.events"
	DLX      = "oms.dlx"
)

// Event types (= routing keys on the topic exchange).
const (
	OrderCreated      = "order.created"
	InventoryReserved = "inventory.reserved"
	InventoryFailed   = "inventory.failed"
	PaymentCompleted  = "payment.completed"
	PaymentFailed     = "payment.failed"
)

// Envelope wraps every event on the wire. ID is the deduplication key
// for idempotent consumers; it is generated once, when the event is
// written to the outbox, so relay re-publishes keep the same ID.
type Envelope struct {
	ID          uuid.UUID       `json:"id"`
	Type        string          `json:"type"`
	AggregateID uuid.UUID       `json:"aggregate_id"` // the order ID
	OccurredAt  time.Time       `json:"occurred_at"`
	Data        json.RawMessage `json:"data"`
}

// NewEnvelope builds an envelope with a fresh ID around a typed payload.
func NewEnvelope(eventType string, aggregateID uuid.UUID, payload any) (Envelope, error) {
	data, err := json.Marshal(payload)
	if err != nil {
		return Envelope{}, fmt.Errorf("marshal %s payload: %w", eventType, err)
	}
	return Envelope{
		ID:          uuid.New(),
		Type:        eventType,
		AggregateID: aggregateID,
		OccurredAt:  time.Now().UTC(),
		Data:        data,
	}, nil
}

// Decode unmarshals the envelope payload into v.
func (e Envelope) Decode(v any) error {
	if err := json.Unmarshal(e.Data, v); err != nil {
		return fmt.Errorf("decode %s payload: %w", e.Type, err)
	}
	return nil
}

// Marshal serialises the envelope for RabbitMQ / the outbox payload column.
func (e Envelope) Marshal() ([]byte, error) { return json.Marshal(e) }

// ParseEnvelope deserialises a RabbitMQ message body. A parse error
// means a poison message: consumers dead-letter it immediately.
func ParseEnvelope(body []byte) (Envelope, error) {
	var e Envelope
	if err := json.Unmarshal(body, &e); err != nil {
		return Envelope{}, fmt.Errorf("parse envelope: %w", err)
	}
	if e.ID == uuid.Nil || e.Type == "" {
		return Envelope{}, fmt.Errorf("envelope missing id/type")
	}
	return e, nil
}

// --- Payloads ---------------------------------------------------------------

// OrderItem is one line of an order, carried in order.created so the
// inventory service does not need to query order tables.
type OrderItem struct {
	ProductID  uuid.UUID `json:"product_id"`
	Quantity   int       `json:"quantity"`
	PriceCents int64     `json:"price_cents"`
}

// OrderCreatedData is published when an order is placed (status pending).
type OrderCreatedData struct {
	OrderID    uuid.UUID   `json:"order_id"`
	UserID     uuid.UUID   `json:"user_id"`
	TotalCents int64       `json:"total_cents"`
	Items      []OrderItem `json:"items"`
}

// InventoryReservedData: stock held for the order; payment may proceed.
// Carries user/total forward so payment needs no order lookup.
type InventoryReservedData struct {
	OrderID    uuid.UUID `json:"order_id"`
	UserID     uuid.UUID `json:"user_id"`
	TotalCents int64     `json:"total_cents"`
}

// InventoryFailedData: stock could not be reserved; order is cancelled.
type InventoryFailedData struct {
	OrderID uuid.UUID `json:"order_id"`
	Reason  string    `json:"reason"`
}

// PaymentCompletedData: simulated charge succeeded; confirm + notify.
type PaymentCompletedData struct {
	OrderID     uuid.UUID `json:"order_id"`
	UserID      uuid.UUID `json:"user_id"`
	AmountCents int64     `json:"amount_cents"`
}

// PaymentFailedData: simulated charge declined; cancel + release stock.
// Items are included so inventory can release without an order lookup.
type PaymentFailedData struct {
	OrderID uuid.UUID   `json:"order_id"`
	UserID  uuid.UUID   `json:"user_id"`
	Reason  string      `json:"reason"`
	Items   []OrderItem `json:"items"`
}
