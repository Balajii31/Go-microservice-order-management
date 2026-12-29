// Notification service: consumes payment.completed and records a
// simulated confirmation email. Health/metrics on :8086.
package main

import (
	"context"

	"github.com/Balajii31/event-driven-ecommerce-oms/internal/app"
	"github.com/Balajii31/event-driven-ecommerce-oms/internal/consumers"
	"github.com/Balajii31/event-driven-ecommerce-oms/internal/events"
)

func main() {
	app.RunConsumer("notification-service", "8086",
		func(ctx context.Context, deps app.Deps) error {
			d := consumers.Deps{Pool: deps.Pool, Logger: deps.Logger}
			app.StartConsumer(ctx, deps, events.ConsumerConfig{
				Name:     "notification-service",
				Bindings: []string{events.PaymentCompleted},
			}, d.NotificationHandler)
			return nil
		})
}
