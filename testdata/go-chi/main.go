package main

import (
	"net/http"

	"github.com/go-chi/chi/v5"
)

func main() {
	r := chi.NewRouter()
	r.Get("/health", health)
	r.Route("/api/v1", func(r chi.Router) {
		r.Route("/books", func(r chi.Router) {
			r.Get("/", listBooks)
			r.Get("/{id}", getBook)
			r.With(requireAuth).Post("/", createBook)
			r.With(requireAuth).Delete("/{id}", deleteBook)
		})
	})
	_ = http.ListenAndServe(":8082", r)
}
