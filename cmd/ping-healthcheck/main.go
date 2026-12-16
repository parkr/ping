package main

import (
	"context"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"os"
	"strconv"
	"strings"
	"time"
)

const (
	defaultPort       = "8000"
	defaultTimeout    = 3 * time.Second
	maxErrorBodyBytes = 4096
)

// parsePort validates a TCP port string and defaults empty input to "8000".
func parsePort(raw string) (string, error) {
	if raw == "" {
		return defaultPort, nil
	}
	if strings.HasPrefix(raw, "+") {
		return "", fmt.Errorf("invalid port %q", raw)
	}
	p, err := strconv.Atoi(raw)
	if err != nil {
		return "", fmt.Errorf("invalid port %q: %w", raw, err)
	}
	if p < 1 || p > 65535 {
		return "", fmt.Errorf("invalid port %q: must be between 1 and 65535", raw)
	}
	return strconv.Itoa(p), nil
}

// checkHealth queries the local /_health endpoint on port using client and fails on non-200 responses.
func checkHealth(ctx context.Context, client *http.Client, port string) error {
	port, err := parsePort(port)
	if err != nil {
		return err
	}
	if client == nil {
		client = &http.Client{Timeout: defaultTimeout}
	}

	healthURL := "http://" + net.JoinHostPort("127.0.0.1", port) + "/_health"
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, healthURL, nil)
	if err != nil {
		return fmt.Errorf("creating healthcheck request for %q: %w", healthURL, err)
	}

	resp, err := client.Do(req)
	if err != nil {
		return fmt.Errorf("error from %q: %w", healthURL, err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		body, readErr := io.ReadAll(io.LimitReader(resp.Body, maxErrorBodyBytes))
		if readErr != nil {
			return fmt.Errorf("expected 200, got %d: %s (reading body: %w)", resp.StatusCode, string(body), readErr)
		}
		return fmt.Errorf("expected 200, got %d: %s", resp.StatusCode, string(body))
	}

	return nil
}

func main() {
	client := &http.Client{Timeout: 3 * time.Second}
	if err := checkHealth(context.Background(), client, os.Getenv("PORT")); err != nil {
		log.Fatal(err)
	}
}
