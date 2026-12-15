package main

import (
	"encoding/json"
	"net/http"

	"github.com/go-chi/chi/v5"
)

type CreateBookRequest struct {
	// The book's title.
	Title  string `json:"title" validate:"required,min=1"`
	Author string `json:"author" validate:"required"`
	ISBN   string `json:"isbn,omitempty" validate:"omitempty,min=10"`
}

// Health checks that the book API is ready.
func health(w http.ResponseWriter, r *http.Request) { w.WriteHeader(http.StatusNoContent) }

// List available books.
func listBooks(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	page := q.Get("page")
	tenant := r.Header.Get("X-Tenant-Id")
	_, _, _ = w, page, tenant
}

// Fetch one book by its identifier.
func getBook(w http.ResponseWriter, r *http.Request) {
	id := chi.URLParam(r, "id")
	_, _ = w, id
}

// Add a new book to the catalog.
func createBook(w http.ResponseWriter, r *http.Request) {
	var req CreateBookRequest
	_ = json.NewDecoder(r.Body).Decode(&req)
	_, _ = w, req
}

// Remove a book from the catalog.
func deleteBook(w http.ResponseWriter, r *http.Request) {
	id := chi.URLParam(r, "id")
	_, _ = w, id
}

func requireAuth(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") == "" {
			http.Error(w, "unauthorized", http.StatusUnauthorized)
			return
		}
		next.ServeHTTP(w, r)
	})
}
