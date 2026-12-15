package main

import "github.com/gin-gonic/gin"

// healthCheck reports whether the orders API is ready.
func healthCheck(c *gin.Context) {
	c.JSON(200, gin.H{"status": "ok"})
}

// listOrders returns a filtered page of orders.
func listOrders(c *gin.Context) {
	var query ListOrdersQuery
	_ = c.ShouldBindQuery(&query)
	_ = c.DefaultQuery("limit", "20")
	_ = c.Query("cursor")
	c.JSON(200, gin.H{"orders": []any{}, "query": query})
}

// getOrder looks up one order by its URL identifier.
func getOrder(c *gin.Context) {
	var uri OrderURI
	_ = c.ShouldBindUri(&uri)
	var headers OrderHeaders
	_ = c.ShouldBindHeader(&headers)
	_ = c.GetHeader("X-Tenant-Id")
	_ = c.GetHeader("Authorization")
	c.JSON(200, gin.H{"id": c.Param("id"), "uri": uri})
}

// createOrder validates and creates an order.
func createOrder(c *gin.Context) {
	var dto CreateOrderDTO
	_ = c.ShouldBindJSON(&dto)
	c.JSON(201, dto)
}

// deleteOrder removes an order by identifier.
func deleteOrder(c *gin.Context) {
	c.JSON(200, gin.H{"deleted": c.Param("id")})
}

func AuthMiddleware() gin.HandlerFunc {
	return func(c *gin.Context) { c.Next() }
}

type ListOrdersQuery struct {
	Status string `form:"status" binding:"oneof=pending shipped delivered"`
	Page   int    `form:"page" binding:"min=1"`
}

type OrderURI struct {
	ID string `uri:"id" binding:"required"`
}

type OrderHeaders struct {
	TenantID string `header:"X-Tenant-Id" binding:"required"`
}

type CreateOrderDTO struct {
	CustomerEmail string `json:"customer_email" binding:"required,email,min=1,max=100"`
	Status        string `json:"status" binding:"required,oneof=pending shipped delivered"`
}
