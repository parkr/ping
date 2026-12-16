package main

import (
	"context"
	"errors"
	"flag"
	"log"
	"net/http"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"github.com/parkr/ping"
)

func newServer(addr string, handler http.Handler) *http.Server {
	return &http.Server{
		Addr:              addr,
		Handler:           handler,
		ReadHeaderTimeout: 5 * time.Second,
		ReadTimeout:       10 * time.Second,
		WriteTimeout:      10 * time.Second,
		IdleTimeout:       60 * time.Second,
		MaxHeaderBytes:    16 << 10,
	}
}

func main() {
	port := os.Getenv("PORT")
	if port == "" {
		port = "8000"
	}

	var binding string
	flag.StringVar(&binding, "http", ":"+port, "The IP/port to bind to.")
	var hostAllowlist string
	flag.StringVar(&hostAllowlist, "hosts", "", "The hosts allowed to use this service. Comma-separated.")
	var pingBaseURL string
	flag.StringVar(&pingBaseURL, "baseurl", "http://localhost:"+port, "Base URL used for XHR request in stats.js")
	flag.Parse()

	// Opens the database, creating the schema if it is missing (idempotent).
	// Fail loudly if that can't be done: otherwise the server listens with no
	// database and every request errors, and a service manager sees it as up.
	if err := ping.Initialize(os.Getenv("PING_DB")); err != nil {
		log.Fatalf("error opening database %q: %v", os.Getenv("PING_DB"), err)
	}

	allowedHosts := parseAllowedHosts(hostAllowlist)
	if len(allowedHosts) == 0 {
		log.Println("WARNING: allowed hosts list is empty (-hosts); all referer-authenticated requests will be rejected")
	}
	log.Printf("allowing the following hosts: %v", allowedHosts)

	log.Printf("base url: %q", pingBaseURL)

	srv := newServer(binding, ping.NewHandler(allowedHosts, pingBaseURL))

	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()

	errCh := make(chan error, 1)
	go func() {
		log.Println("Listening on", binding, "...")
		errCh <- srv.ListenAndServe()
	}()

	select {
	case err := <-errCh:
		if err != nil && !errors.Is(err, http.ErrServerClosed) {
			if closeErr := ping.Close(); closeErr != nil {
				log.Printf("error closing database: %v", closeErr)
			}
			log.Fatalf("error listening: %v", err)
		}
	case <-ctx.Done():
		stop()
		log.Println("Shutting down...")
		shutdownCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		if err := srv.Shutdown(shutdownCtx); err != nil {
			log.Printf("error shutting down server: %v", err)
		}
		if err := <-errCh; err != nil && !errors.Is(err, http.ErrServerClosed) {
			log.Printf("server listen error: %v", err)
		}
	}

	if err := ping.Close(); err != nil {
		log.Printf("error closing database: %v", err)
	}
}

func parseAllowedHosts(raw string) []string {
	hosts := make([]string, 0)
	for _, entry := range strings.Split(raw, ",") {
		host := strings.ToLower(strings.TrimSpace(entry))
		if host == "" {
			continue
		}
		hosts = append(hosts, host)
	}
	return hosts
}
