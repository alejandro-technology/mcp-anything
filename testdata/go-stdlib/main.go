package main

import "net/http"

func main() {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /health", health)
	mux.HandleFunc("GET /api/v1/users", listUsers)
	mux.HandleFunc("GET /api/v1/users/{id}", getUser)
	mux.HandleFunc("POST /api/v1/users", requireAuth(createUser))
	mux.HandleFunc("DELETE /api/v1/users/{id}", requireAuth(deleteUser))
	_ = http.ListenAndServe(":8081", mux)
}
