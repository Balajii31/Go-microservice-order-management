// Package consumers implements the Phase 2 saga participants.
// Each handler is idempotent (events.ProcessOnce) and writes its
// follow-up event to the transactional outbox in the same DB
// transaction as its state change, so the saga cannot lose events.
package consumers

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"sort"

	"github.com/Balajii31/event-driven-ecommerce-oms/internal/db"
	"github.com/Balajii31/event-driven-ecommerce-oms/internal/domain"
	"github.com/Balajii31/event-driven-ecommerce-oms/internal/events"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

// Deps shared by all consumers.
type Deps struct {
	Pool   *pgxpool.Pool
	Logger *slog.Logger
	// PaymentLimitCents: simulated gateway declines above this amount
	// (demo knob to exercise the payment.failed compensation path).
	PaymentLimitCents int64
}

func (d Deps) queries(tx pgx.Tx) *db.Queries { return db.New(tx) }

// sortedItems returns items sorted by product ID so row locks are
// always taken in the same order (deadlock avoidance, as in Phase 1).
func sortedItems(items []events.OrderItem) []events.OrderItem {
	out := append([]events.OrderItem(nil), items...)
	sort.Slice(out, func(i, j int) bool {
		return out[i].ProductID.String() < out[j].ProductID.String()
	})
	return out
}

// --- Inventory ---------------------------------------------------------------

// InventoryHandler consumes order.created (reserve stock) and
// payment.failed (release stock — saga compensation).
func (d Deps) InventoryHandler(ctx context.Context, env events.Envelope) error {
	switch env.Type {
	case events.OrderCreated:
		return d.reserve(ctx, env)
	case events.PaymentFailed:
		return d.release(ctx, env)
	default:
		return nil // unknown event for this consumer: ack and ignore
	}
}

func (d Deps) reserve(ctx context.Context, env events.Envelope) error {
	var data events.OrderCreatedData
	if err := env.Decode(&data); err != nil {
		return err
	}
	err := events.ProcessOnce(ctx, d.Pool, "inventory-service", env.ID,
		func(tx pgx.Tx) error {
			q := d.queries(tx)
			// Lock + validate all lines first; only then decrement.
			// Any shortfall -> inventory.failed, no partial reservation.
			for _, it := range sortedItems(data.Items) {
				product, err := q.GetProductForUpdate(ctx, it.ProductID)
				if errors.Is(err, pgx.ErrNoRows) {
					return d.publishInventoryFailed(ctx, tx, data.OrderID,
						fmt.Sprintf("product %s not found", it.ProductID))
				}
				if err != nil {
					return err
				}
				if product.Stock < it.Quantity {
					return d.publishInventoryFailed(ctx, tx, data.OrderID,
						fmt.Sprintf("insufficient stock for %s: have %d, want %d",
							product.Name, product.Stock, it.Quantity))
				}
			}
			for _, it := range data.Items {
				if n, err := q.DecrementStock(ctx, it.ProductID, it.Quantity); err != nil || n == 0 {
					return fmt.Errorf("decrement stock %s: rows=%d err=%w", it.ProductID, n, err)
				}
			}
			if err := q.CreateReservation(ctx, data.OrderID); err != nil {
				return err
			}
			out, err := events.NewEnvelope(events.InventoryReserved, data.OrderID,
				events.InventoryReservedData{
					OrderID: data.OrderID, UserID: data.UserID, TotalCents: data.TotalCents,
				})
			if err != nil {
				return err
			}
			d.Logger.Info("stock reserved", "order_id", data.OrderID)
			return events.InsertOutbox(ctx, tx, out)
		})
	if errors.Is(err, events.ErrAlreadyProcessed) {
		return nil
	}
	return err
}

func (d Deps) publishInventoryFailed(ctx context.Context, tx pgx.Tx, orderID uuid.UUID, reason string) error {
	out, err := events.NewEnvelope(events.InventoryFailed, orderID,
		events.InventoryFailedData{OrderID: orderID, Reason: reason})
	if err != nil {
		return err
	}
	d.Logger.Warn("inventory reservation failed", "order_id", orderID, "reason", reason)
	return events.InsertOutbox(ctx, tx, out)
}

func (d Deps) release(ctx context.Context, env events.Envelope) error {
	var data events.PaymentFailedData
	if err := env.Decode(&data); err != nil {
		return err
	}
	err := events.ProcessOnce(ctx, d.Pool, "inventory-service", env.ID,
		func(tx pgx.Tx) error {
			q := d.queries(tx)
			// Only release if a reservation exists and is still held;
			// duplicate payment.failed events become no-ops.
			n, err := q.ReleaseReservation(ctx, data.OrderID)
			if err != nil {
				return err
			}
			if n == 0 {
				return nil
			}
			for _, it := range data.Items {
				if _, err := q.IncrementStock(ctx, it.ProductID, it.Quantity); err != nil {
					return err
				}
			}
			d.Logger.Info("stock released (compensation)", "order_id", data.OrderID)
			return nil
		})
	if errors.Is(err, events.ErrAlreadyProcessed) {
		return nil
	}
	return err
}

// --- Payment -----------------------------------------------------------------

// SimulateCharge is the fake payment gateway: approves unless the
// amount exceeds the configured limit. Pure function, unit-tested.
// A real integration would call Stripe/Razorpay here and treat
// network errors as retryable (return error) vs declines as final.
func SimulateCharge(amountCents, limitCents int64) (approved bool, reason string) {
	if amountCents <= 0 {
		return false, "invalid amount"
	}
	if limitCents > 0 && amountCents > limitCents {
		return false, fmt.Sprintf("amount %d exceeds simulated gateway limit %d",
			amountCents, limitCents)
	}
	return true, ""
}

// PaymentHandler consumes inventory.reserved and charges (simulated).
// It needs the order items for the payment.failed compensation event,
// so it reads them from order_items (shared DB; documented Phase 2
// simplification — a stricter split would carry items in
// inventory.reserved or query the order service).
func (d Deps) PaymentHandler(ctx context.Context, env events.Envelope) error {
	if env.Type != events.InventoryReserved {
		return nil
	}
	var data events.InventoryReservedData
	if err := env.Decode(&data); err != nil {
		return err
	}
	err := events.ProcessOnce(ctx, d.Pool, "payment-service", env.ID,
		func(tx pgx.Tx) error {
			q := d.queries(tx)
			approved, reason := SimulateCharge(data.TotalCents, d.PaymentLimitCents)
			status := "completed"
			if !approved {
				status = "failed"
			}
			if err := q.CreatePayment(ctx, data.OrderID, data.TotalCents, status, reason); err != nil {
				return err
			}
			var out events.Envelope
			var err error
			if approved {
				out, err = events.NewEnvelope(events.PaymentCompleted, data.OrderID,
					events.PaymentCompletedData{
						OrderID: data.OrderID, UserID: data.UserID,
						AmountCents: data.TotalCents,
					})
				d.Logger.Info("payment completed (simulated)",
					"order_id", data.OrderID, "amount_cents", data.TotalCents)
			} else {
				items, ierr := q.ListOrderItems(ctx, data.OrderID)
				if ierr != nil {
					return ierr
				}
				eventItems := make([]events.OrderItem, 0, len(items))
				for _, it := range items {
					eventItems = append(eventItems, events.OrderItem{
						ProductID: it.ProductID, Quantity: it.Quantity,
						PriceCents: it.PriceCents,
					})
				}
				out, err = events.NewEnvelope(events.PaymentFailed, data.OrderID,
					events.PaymentFailedData{
						OrderID: data.OrderID, UserID: data.UserID,
						Reason: reason, Items: eventItems,
					})
				d.Logger.Warn("payment failed (simulated)",
					"order_id", data.OrderID, "reason", reason)
			}
			if err != nil {
				return err
			}
			return events.InsertOutbox(ctx, tx, out)
		})
	if errors.Is(err, events.ErrAlreadyProcessed) {
		return nil
	}
	return err
}

// --- Notification ------------------------------------------------------------

// NotificationHandler consumes payment.completed and records a
// simulated confirmation email. Swapping in SES/SendGrid later only
// changes this handler.
func (d Deps) NotificationHandler(ctx context.Context, env events.Envelope) error {
	if env.Type != events.PaymentCompleted {
		return nil
	}
	var data events.PaymentCompletedData
	if err := env.Decode(&data); err != nil {
		return err
	}
	err := events.ProcessOnce(ctx, d.Pool, "notification-service", env.ID,
		func(tx pgx.Tx) error {
			q := d.queries(tx)
			email, err := q.GetUserEmail(ctx, data.UserID)
			if err != nil {
				return err
			}
			subject := fmt.Sprintf("Order %s confirmed", shortID(data.OrderID))
			body := fmt.Sprintf(
				"Hi, your order %s is confirmed. Payment of %s received. "+
					"We will notify you when it ships.",
				data.OrderID, FormatCents(data.AmountCents))
			if err := q.CreateNotification(ctx, data.OrderID, data.UserID, subject, body); err != nil {
				return err
			}
			// Simulated send: structured log instead of a real SMTP call.
			d.Logger.Info("email sent (simulated)",
				"to", email, "subject", subject, "order_id", data.OrderID)
			return nil
		})
	if errors.Is(err, events.ErrAlreadyProcessed) {
		return nil
	}
	return err
}

// FormatCents renders integer cents as a rupee string for emails/logs.
func FormatCents(cents int64) string {
	return fmt.Sprintf("₹%d.%02d", cents/100, cents%100)
}

func shortID(id uuid.UUID) string {
	s := id.String()
	if len(s) > 8 {
		return s[:8]
	}
	return s
}

// --- Order status (runs inside order-service) --------------------------------

// OrderStatusHandler drives the order lifecycle from saga outcomes:
// payment.completed -> confirmed; payment.failed / inventory.failed
// -> cancelled. Guarded updates make duplicate/out-of-order events
// harmless (a confirmed order is never cancelled by a late failure).
func (d Deps) OrderStatusHandler(ctx context.Context, env events.Envelope) error {
	var to string
	switch env.Type {
	case events.PaymentCompleted:
		to = domain.StatusConfirmed
	case events.PaymentFailed, events.InventoryFailed:
		to = domain.StatusCancelled
	default:
		return nil
	}
	err := events.ProcessOnce(ctx, d.Pool, "order-service", env.ID,
		func(tx pgx.Tx) error {
			n, err := d.queries(tx).UpdateOrderStatusIf(ctx, env.AggregateID,
				domain.StatusPending, to)
			if err != nil {
				return err
			}
			if n > 0 {
				d.Logger.Info("order status updated",
					"order_id", env.AggregateID, "to", to, "cause", env.Type)
			}
			return nil
		})
	if errors.Is(err, events.ErrAlreadyProcessed) {
		return nil
	}
	return err
}
