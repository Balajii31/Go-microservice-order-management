// Payment service: consumes inventory.reserved, charges via the
// simulated gateway, publishes payment.completed / payment.failed.
// Health/metrics on :8085.
package main

import (
	"context"

	"github.com/Balajii31/event-driven-ecommerce-oms/internal/app"
	"github.com/Balajii31/event-driven-ecommerce-oms/internal/consumers"
	"github.com/Balajii31/event-driven-ecommerce-oms/internal/events"
)

func main() {
	app.RunConsumer("payment-service", "8085",
		func(ctx context.Context, deps app.Deps) error {
			d := consumers.Deps{
				Pool: deps.Pool, Logger: deps.Logger,
				PaymentLimitCents: deps.Config.PaymentLimitCents,
			}
			app.StartConsumer(ctx, deps, events.ConsumerConfig{
				Name:     "payment-service",
				Bindings: []string{events.InventoryReserved},
			}, d.PaymentHandler)
			return nil
		})
}
