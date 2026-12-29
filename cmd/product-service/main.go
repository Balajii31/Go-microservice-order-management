// Product service: catalogue, categories, stock. Default port 8082.
package main

import (
	"github.com/Balajii31/event-driven-ecommerce-oms/internal/app"
	"github.com/Balajii31/event-driven-ecommerce-oms/internal/productapi"
)

func main() { app.Run("product-service", "8082", productapi.Register) }
