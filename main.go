package main

import (
	"flag"
	"fmt"
	"log"
	"net/http"
	"time"

	"github.com/piyush123710/Build-a-runnable-HTTP-service/internal/api"
	"github.com/piyush123710/Build-a-runnable-HTTP-service/internal/store"
)

// loggingResponseWriter wraps http.ResponseWriter to capture status code for logging.
type loggingResponseWriter struct {
	http.ResponseWriter
	statusCode int
}

func (lrw *loggingResponseWriter) WriteHeader(code int) {
	lrw.statusCode = code
	lrw.ResponseWriter.WriteHeader(code)
}

func loggingMiddleware(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		start := time.Now()
		lrw := &loggingResponseWriter{ResponseWriter: w, statusCode: http.StatusOK}
		next.ServeHTTP(lrw, r)
		log.Printf("[HTTP] %s %s - Status: %d - Duration: %s - IP: %s", r.Method, r.URL.String(), lrw.statusCode, time.Since(start), r.RemoteAddr)
	})
}

func main() {
	port := flag.Int("port", 8080, "port to listen on")
	flag.Parse()

	// Initialize Store and Server
	s := store.NewStore()
	server := api.NewServer(s)

	mux := http.NewServeMux()
	server.RegisterRoutes(mux)

	// Wrap routing in standard logging middleware
	loggedHandler := loggingMiddleware(mux)

	addr := fmt.Sprintf(":%d", *port)
	log.Printf("Starting server on port %d...", *port)
	log.Printf("API endpoints available:")
	log.Printf("  POST http://localhost%s/request", addr)
	log.Printf("  GET  http://localhost%s/stats", addr)
	log.Printf("  POST http://localhost%s/products", addr)
	log.Printf("  GET  http://localhost%s/products", addr)
	log.Printf("  GET  http://localhost%s/products/{id}", addr)
	log.Printf("  POST http://localhost%s/products/{id}/media", addr)

	srv := &http.Server{
		Addr:         addr,
		Handler:      loggedHandler,
		WriteTimeout: 15 * time.Second,
		ReadTimeout:  15 * time.Second,
		IdleTimeout:  60 * time.Second,
	}

	if err := srv.ListenAndServe(); err != nil && err != http.ErrServerClosed {
		log.Fatalf("Server failed: %v", err)
	}
}
