// Order service: idempotent order creation, tracking. Default port 8083.
package main

import (
	"github.com/Balajii31/event-driven-ecommerce-oms/internal/app"
	"github.com/Balajii31/event-driven-ecommerce-oms/internal/orderapi"
)

func main() { app.Run("order-service", "8083", orderapi.Register) }
