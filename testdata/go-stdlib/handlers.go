package main

import (
	"encoding/json"
	"net/http"
)

type CreateUserRequest struct {
	// The public-facing user name.
	Name  string `json:"name" validate:"required,min=2"`
	Email string `json:"email" validate:"required,email"`
	Role  string `json:"role,omitempty" validate:"omitempty,oneof=admin reader"`
}

// Health reports whether the service is ready.
func health(w http.ResponseWriter, r *http.Request) {
	w.WriteHeader(http.StatusNoContent)
}

// List users using optional pagination and role filters.
func listUsers(w http.ResponseWriter, r *http.Request) {
	page := r.URL.Query().Get("page")
	role := r.URL.Query().Get("role")
	tenant := r.Header.Get("X-Tenant-Id")
	_, _, _ = page, role, tenant
}

// Get one user by its identifier.
func getUser(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	_, _ = id, r
}

// Create a user account.
func createUser(w http.ResponseWriter, r *http.Request) {
	var req CreateUserRequest
	_ = json.NewDecoder(r.Body).Decode(&req)
	_, _ = w, req
}

// Delete a user by its identifier.
func deleteUser(w http.ResponseWriter, r *http.Request) {
	id := r.PathValue("id")
	_, _ = w, id
}

func requireAuth(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") == "" {
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		next(w, r)
	}
}
