package main

import (
	"encoding/json"
	"net/http"
)

// newHandler answers the API under /api/. getenv reads the Worker's
// variables (wrangler.jsonc's vars, and .dev.vars in development).
func newHandler(getenv func(string) string) http.Handler {
	mux := http.NewServeMux()
	// Change the message and save: gofront dev rebuilds the Worker and the
	// page reloads.
	mux.HandleFunc("GET /api/hello", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(map[string]string{"message": getenv("GREETING")})
	})
	return mux
}
