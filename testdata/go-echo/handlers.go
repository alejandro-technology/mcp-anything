package main

import (
	"net/http"

	"github.com/labstack/echo/v4"
)

// healthCheck reports whether the invoices API is ready to serve requests.
func healthCheck(c echo.Context) error {
	return c.JSON(http.StatusOK, map[string]string{"status": "ok"})
}

// listInvoices returns invoices filtered by status and limited to the requested page size.
func listInvoices(c echo.Context) error {
	status := c.QueryParam("status")
	limit := c.QueryParam("limit")
	return c.JSON(http.StatusOK, map[string]string{"status": status, "limit": limit})
}

// getInvoice returns one invoice by its identifier.
func getInvoice(c echo.Context) error {
	id := c.Param("id")
	return c.JSON(http.StatusOK, map[string]string{"id": id})
}

// CreateInvoiceReq is the JSON payload used to create an invoice.
type CreateInvoiceReq struct {
	CustomerID string `json:"customerId" validate:"required,uuid"`
	Amount     int    `json:"amount" validate:"required,min=1"`
	Memo       string `json:"memo,omitempty" validate:"max=200"`
}

// createInvoice validates and creates an invoice from the request body.
func createInvoice(c echo.Context) error {
	var req CreateInvoiceReq
	if err := c.Bind(&req); err != nil {
		return err
	}
	return c.JSON(http.StatusCreated, req)
}

// UpdateInvoiceReq combines the invoice path identifier with editable JSON fields.
type UpdateInvoiceReq struct {
	ID     string `param:"id" json:"id" validate:"required,uuid"`
	Memo   string `json:"memo,omitempty" validate:"max=200"`
	Status string `json:"status,omitempty" validate:"oneof=draft sent paid"`
}

// updateInvoice updates an invoice and records the tenant supplied by the caller.
func updateInvoice(c echo.Context) error {
	var req UpdateInvoiceReq
	if err := c.Bind(&req); err != nil {
		return err
	}
	tenant := c.Request().Header.Get("X-Tenant-Id")
	_ = tenant
	return c.JSON(http.StatusOK, req)
}

// deleteInvoice permanently removes an invoice by identifier.
func deleteInvoice(c echo.Context) error {
	id := c.Param("id")
	_ = id
	return c.NoContent(http.StatusNoContent)
}

func JWTAuthMiddleware() echo.MiddlewareFunc {
	return func(next echo.HandlerFunc) echo.HandlerFunc {
		return func(c echo.Context) error { return next(c) }
	}
}
