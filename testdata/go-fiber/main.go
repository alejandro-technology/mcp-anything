package main

import "github.com/gofiber/fiber/v2"

func main() {
	app := fiber.New()
	app.Get("/health", healthCheck)

	api := app.Group("/api/v1")
	projects := api.Group("/projects", requireAuth)
	projects.Get("/", listProjects)
	projects.Get("/:id", getProject)
	projects.Post("/", createProject)
	projects.Put("/:id", updateProject)
	projects.Delete("/:id", deleteProject)

	_ = app.Listen(":8085")
}
