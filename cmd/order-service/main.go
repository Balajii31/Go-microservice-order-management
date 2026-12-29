// Order service: idempotent order creation (publishes order.created
// via transactional outbox) + saga outcome consumer that confirms /
// cancels orders. Default port 8083.
package main

import (
	"context"

	"github.com/Balajii31/event-driven-ecommerce-oms/internal/app"
	"github.com/Balajii31/event-driven-ecommerce-oms/internal/consumers"
	"github.com/Balajii31/event-driven-ecommerce-oms/internal/events"
	"github.com/Balajii31/event-driven-ecommerce-oms/internal/orderapi"
)

func main() {
	app.Run("order-service", "8083", orderapi.Register,
		func(ctx context.Context, deps app.Deps) error {
			d := consumers.Deps{Pool: deps.Pool, Logger: deps.Logger}
			app.StartConsumer(ctx, deps, events.ConsumerConfig{
				Name: "order-service",
				Bindings: []string{
					events.PaymentCompleted,
					events.PaymentFailed,
					events.InventoryFailed,
				},
			}, d.OrderStatusHandler)
			return nil
		})
}
