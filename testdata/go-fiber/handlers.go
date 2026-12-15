package main

import "github.com/gofiber/fiber/v2"

type ListProjectsQuery struct {
	Status string `query:"status"`
	Page   int    `query:"page"`
}

type CreateProjectReq struct {
	// Name is the human-readable project name.
	Name string `json:"name" validate:"required,min=3"`
	// Status is the lifecycle state of the project.
	Status string `json:"status,omitempty" validate:"oneof=active archived"`
}

func requireAuth(c *fiber.Ctx) error { return c.Next() }

// healthCheck reports whether the service is ready to accept requests.
func healthCheck(c *fiber.Ctx) error { return c.SendStatus(fiber.StatusOK) }

// listProjects returns projects, optionally filtered by status and page.
func listProjects(c *fiber.Ctx) error {
	var query ListProjectsQuery
	if err := c.QueryParser(&query); err != nil {
		return err
	}
	_ = c.QueryBool("archived")
	return c.JSON(query)
}

// getProject returns a project by its identifier.
func getProject(c *fiber.Ctx) error {
	_ = c.Params("id")
	_ = c.Get("Authorization")
	return c.SendStatus(fiber.StatusOK)
}

// createProject creates a project from its JSON representation.
func createProject(c *fiber.Ctx) error {
	var request CreateProjectReq
	if err := c.BodyParser(&request); err != nil {
		return err
	}
	return c.JSON(request)
}

// updateProject replaces a project's editable fields.
func updateProject(c *fiber.Ctx) error {
	_ = c.Params("id")
	var request CreateProjectReq
	if err := c.BodyParser(&request); err != nil {
		return err
	}
	return c.JSON(request)
}

// deleteProject removes a project by its identifier.
func deleteProject(c *fiber.Ctx) error {
	_ = c.Params("id")
	return c.SendStatus(fiber.StatusNoContent)
}
