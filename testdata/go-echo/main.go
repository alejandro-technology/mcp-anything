package main

import (
	"errors"
	"log"
	"net/http"

	"github.com/labstack/echo/v4"
)

func main() {
	e := echo.New()
	e.GET("/health", healthCheck)

	v1 := e.Group("/api/v1")
	inv := v1.Group("/invoices", JWTAuthMiddleware())
	inv.GET("", listInvoices)
	inv.GET("/:id", getInvoice)
	inv.POST("", createInvoice)
	inv.PATCH("/:id", updateInvoice)
	inv.DELETE("/:id", deleteInvoice)

	if err := e.Start(":8084"); err != nil && !errors.Is(err, http.ErrServerClosed) {
		log.Fatal(err)
	}
}
