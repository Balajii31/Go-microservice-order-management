// User service: registration, login, profile. Default port 8081.
package main

import (
	"github.com/Balajii31/event-driven-ecommerce-oms/internal/app"
	"github.com/Balajii31/event-driven-ecommerce-oms/internal/userapi"
)

func main() { app.Run("user-service", "8081", userapi.Register) }
