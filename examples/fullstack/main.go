// Command fullstack is a todo app: a Go JSON API and a React page, served
// by one binary.
//
//	go generate   # gofront builds the page into dist/
//	go build      # embeds dist/ in the binary
//
// In development, "go tool gofront dev --go . --proxy /api" serves the page
// and runs this server, restarting it and reloading the page on edits.
package main

//go:generate go tool gofront build --target web

import (
	"context"
	"embed"
	"errors"
	"flag"
	"log"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/eukarya-inc/gofront/web"
)

// dist is the page as built by go generate. On a fresh clone it holds only
// the .gitignore that keeps the folder in git, and the page answers 503.
//
//go:embed all:dist
var dist embed.FS

func main() {
	addr := flag.String("addr", defaultAddr(), "address to listen on")
	flag.Parse()

	srv := &http.Server{
		Addr:              *addr,
		Handler:           newHandler(newStore()),
		ReadHeaderTimeout: 10 * time.Second,
	}
	// Cloud Run and container runtimes stop instances with SIGTERM.
	// Requests under way finish before the process exits.
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	drained := make(chan struct{})
	go func() {
		defer close(drained)
		<-ctx.Done()
		shutdown, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		if err := srv.Shutdown(shutdown); err != nil {
			log.Printf("shutdown: %v", err)
		}
	}()

	log.Printf("listening on %s", *addr)
	if err := srv.ListenAndServe(); !errors.Is(err, http.ErrServerClosed) {
		log.Fatal(err)
	}
	<-drained
}

// defaultAddr listens on $PORT on every interface when it is set, as Cloud
// Run and gofront dev expect, and on localhost:8080 otherwise.
func defaultAddr() string {
	if port := os.Getenv("PORT"); port != "" {
		return ":" + port
	}
	return "localhost:8080"
}

func newHandler(s *store) http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /api/todos", s.list)
	mux.HandleFunc("POST /api/todos", s.add)
	mux.HandleFunc("PATCH /api/todos/{id}", s.update)
	mux.HandleFunc("DELETE /api/todos/{id}", s.remove)
	// Unknown API paths are errors, not pages of the app.
	mux.Handle("/api/", http.NotFoundHandler())
	mux.Handle("/", web.Handler(dist, "dist"))
	return mux
}
