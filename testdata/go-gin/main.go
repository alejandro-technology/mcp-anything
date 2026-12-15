package main

import "github.com/gin-gonic/gin"

func main() {
	r := gin.Default()
	r.GET("/health", healthCheck)

	v1 := r.Group("/api/v1")
	orders := v1.Group("/orders")
	orders.Use(AuthMiddleware())
	orders.GET("", listOrders)
	orders.GET("/:id", getOrder)
	orders.POST("", createOrder)
	orders.DELETE("/:id", deleteOrder)

	_ = r.Run(":8083")
}
