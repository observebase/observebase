package app

import (
	"context"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"time"

	"github.com/observebase/observebase/internal/config"
)

const (
	healthcheckTimeout = 3 * time.Second
	maxHealthBytes     = 64 << 10
)

var healthcheckClient = &http.Client{Transport: &http.Transport{Proxy: nil}}

func Healthcheck(lookup func(string) (string, bool)) int {
	status, _, err := askServer(context.Background(), lookup, "/readyz")
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 1
	}
	if status != http.StatusOK {
		fmt.Fprintf(os.Stderr, "readyz returned %d %s\n", status, http.StatusText(status))
		return 1
	}
	return 0
}

func askServer(ctx context.Context, lookup func(string) (string, bool), path string) (int, []byte, error) {
	addr, err := config.HTTPAddr(lookup)
	if err != nil {
		return 0, nil, err
	}
	target, err := localURL(addr, path)
	if err != nil {
		return 0, nil, err
	}
	ctx, cancel := context.WithTimeout(ctx, healthcheckTimeout)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, target, nil)
	if err != nil {
		return 0, nil, err
	}
	resp, err := healthcheckClient.Do(req)
	if err != nil {
		return 0, nil, err
	}
	defer func() { _ = resp.Body.Close() }()
	body, err := io.ReadAll(io.LimitReader(resp.Body, maxHealthBytes))
	return resp.StatusCode, body, err
}

func localURL(listenAddr, path string) (string, error) {
	host, port, err := net.SplitHostPort(listenAddr)
	if err != nil {
		return "", fmt.Errorf("parse listen address %q: %w", listenAddr, err)
	}
	if host == "" || host == "0.0.0.0" || host == "::" {
		host = "127.0.0.1"
	}
	return "http://" + net.JoinHostPort(host, port) + path, nil
}
