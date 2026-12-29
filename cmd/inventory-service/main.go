// Inventory service: consumes order.created (reserve stock) and
// payment.failed (release stock). Health/metrics on :8084.
package main

import (
	"context"

	"github.com/Balajii31/event-driven-ecommerce-oms/internal/app"
	"github.com/Balajii31/event-driven-ecommerce-oms/internal/consumers"
	"github.com/Balajii31/event-driven-ecommerce-oms/internal/events"
)

func main() {
	app.RunConsumer("inventory-service", "8084",
		func(ctx context.Context, deps app.Deps) error {
			d := consumers.Deps{Pool: deps.Pool, Logger: deps.Logger}
			app.StartConsumer(ctx, deps, events.ConsumerConfig{
				Name:     "inventory-service",
				Bindings: []string{events.OrderCreated, events.PaymentFailed},
			}, d.InventoryHandler)
			return nil
		})
}
