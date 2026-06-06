package main

import (
	"context"
	"log"
	"net/http"
	"os"
	"os/signal"
	"strconv"
	"syscall"
	"time"

	"github.com/gorilla/mux"
	"github.com/joho/godotenv"
	"github.com/rs/cors"

	"landingcraft/internal/handlers"
	"landingcraft/internal/session"
)

func main() {
	// Load .env if present (ignore error so real env vars still work).
	_ = godotenv.Load()

	geminiKey := os.Getenv("GEMINI_API_KEY")
	unsKey := os.Getenv("UNSPLASH_ACCESS_KEY")

	port := os.Getenv("PORT")
	if port == "" {
		port = "8080"
	}

	ttl := 120 * time.Minute
	if v := os.Getenv("SESSION_TTL_MINUTES"); v != "" {
		if mins, err := strconv.Atoi(v); err == nil && mins > 0 {
			ttl = time.Duration(mins) * time.Minute
		}
	}

	store := session.NewStore()
	store.StartCleanup(ttl)

	h := handlers.New(store, geminiKey, unsKey)

	r := mux.NewRouter()
	r.HandleFunc("/healthz", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"status":"ok"}`))
	}).Methods(http.MethodGet)
	r.HandleFunc("/api/generate", h.Generate).Methods(http.MethodPost, http.MethodOptions)
	r.HandleFunc("/api/edit", h.Edit).Methods(http.MethodPost, http.MethodOptions)
	r.HandleFunc("/api/download/{id}", h.Download).Methods(http.MethodGet)
	r.HandleFunc("/api/rollback/{id}", h.Rollback).Methods(http.MethodPost, http.MethodOptions)

	// Serve the static frontend at the root.
	r.PathPrefix("/").Handler(http.FileServer(http.Dir("static")))

	c := cors.New(cors.Options{
		AllowedOrigins: []string{"*"},
		AllowedMethods: []string{http.MethodGet, http.MethodPost, http.MethodOptions},
		AllowedHeaders: []string{"Content-Type"},
	})

	srv := &http.Server{
		Addr:              ":" + port,
		Handler:           c.Handler(r),
		ReadHeaderTimeout: 10 * time.Second,
		ReadTimeout:       30 * time.Second,
		WriteTimeout:      180 * time.Second, // above the 120s Gemini client timeout
		IdleTimeout:       120 * time.Second,
	}

	// Surface configuration health at startup so misconfiguration is obvious.
	logStartup(geminiKey, unsKey, port)

	// Run the server and shut it down gracefully on SIGINT/SIGTERM.
	go func() {
		log.Printf("LandingCraft running on http://localhost:%s", port)
		if err := srv.ListenAndServe(); err != nil && err != http.ErrServerClosed {
			log.Fatalf("server error: %v", err)
		}
	}()

	stop := make(chan os.Signal, 1)
	signal.Notify(stop, os.Interrupt, syscall.SIGTERM)
	<-stop

	log.Println("shutting down…")
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if err := srv.Shutdown(ctx); err != nil {
		log.Printf("graceful shutdown failed: %v", err)
	}
	log.Println("stopped")
}

// logStartup prints a health summary of the config without leaking key values.
func logStartup(geminiKey, unsKey, port string) {
	ok := func(s string) string {
		if s == "" {
			return "MISSING"
		}
		return "set"
	}
	log.Printf("config: port=%s gemini_key=%s unsplash_key=%s", port, ok(geminiKey), ok(unsKey))
	log.Printf("Model: %s", os.Getenv("GEMINI_MODEL"))
	log.Printf("Gemini endpoint: https://generativelanguage.googleapis.com/v1beta/models/gemini-2.0-flash:generateContent")
	if geminiKey == "" {
		log.Println("WARNING: GEMINI_API_KEY is not set — page generation will fail until it is provided in .env")
	}
}
