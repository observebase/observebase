package contract

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/observebase/observebase/internal/app"
	"github.com/observebase/observebase/internal/db/dbtest"
	"github.com/observebase/observebase/pkg/extension"
)

const (
	bootTimeout   = 60 * time.Second
	emailDomain   = "example.com"
	harnessBinary = "observebase-harness"
)

type stack struct {
	t       *testing.T
	db      *dbtest.Database
	base    string
	harness string
	client  *http.Client
}

func freeAddr(t *testing.T) string {
	t.Helper()
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	addr := l.Addr().String()
	if err := l.Close(); err != nil {
		t.Fatal(err)
	}
	return addr
}

func stubHarness(t *testing.T) string {
	t.Helper()
	dir := t.TempDir()
	script := "#!/bin/sh\nprintf '%s' \"$HARNESS_TOKEN\" > \"$(dirname \"$0\")/token.tmp\"\nmv \"$(dirname \"$0\")/token.tmp\" \"$(dirname \"$0\")/token\"\nexec sleep 3600\n"
	if err := os.WriteFile(filepath.Join(dir, harnessBinary), []byte(script), 0o700); err != nil { //nolint:gosec // the stub harness must be executable
		t.Fatal(err)
	}
	t.Setenv("PATH", dir+string(os.PathListSeparator)+os.Getenv("PATH"))
	return filepath.Join(dir, "token")
}

type agentMode bool

const (
	agentOn  agentMode = true
	agentOff agentMode = false
)

func (m agentMode) String() string {
	if m {
		return "agent on"
	}
	return "agent off"
}

func inBothModes(t *testing.T, body func(t *testing.T, mode agentMode)) {
	t.Helper()
	for _, mode := range []agentMode{agentOn, agentOff} {
		t.Run(mode.String(), func(t *testing.T) { body(t, mode) })
	}
}

func boot(t *testing.T, d *dbtest.Database) *stack { return bootIn(t, d, agentOn) }

func bootIn(t *testing.T, d *dbtest.Database, mode agentMode) *stack {
	t.Helper()
	addr := freeAddr(t)
	base := "http://" + addr
	tokenFile := ""
	settings := map[string]string{
		"OBSERVEBASE_HTTP_ADDR":                  addr,
		"OBSERVEBASE_DATABASE_URL":               d.URL(),
		"OBSERVEBASE_PUBLIC_URL":                 base,
		"OBSERVEBASE_OIDC_ISSUER_URL":            "http://idp.invalid",
		"OBSERVEBASE_OIDC_CLIENT_ID":             "contract",
		"OBSERVEBASE_OIDC_CLIENT_SECRET":         "contract-secret",
		"OBSERVEBASE_AUTH_ALLOWED_EMAIL_DOMAINS": emailDomain,
		"OBSERVEBASE_SECRET_KEY":                 strings.Repeat("ab", 32),
		"OBSERVEBASE_LOG_LEVEL":                  "error",
		"OBSERVEBASE_AGENT_WORKERS":              "1",
		"OBSERVEBASE_METRICS":                    "false",
	}
	if mode == agentOn {
		tokenFile = stubHarness(t)
		settings["OBSERVEBASE_LLM_PROVIDER"] = "replay"
		settings["OBSERVEBASE_LLM_MODEL"] = "replay"
		settings["OBSERVEBASE_LLM_REPLAY_DIR"] = t.TempDir()
	} else {
		settings["OBSERVEBASE_BUILTIN_AGENT"] = "off"
	}
	for name, value := range settings {
		t.Setenv(name, value)
	}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- app.Run(ctx, extension.Set{}) }()
	t.Cleanup(func() {
		cancel()
		select {
		case err := <-done:
			if err != nil && !errors.Is(err, context.Canceled) {
				t.Errorf("server exit: %v", err)
			}
		case <-time.After(bootTimeout):
			t.Error("the server did not stop")
		}
	})
	s := &stack{t: t, db: d, base: base, client: &http.Client{Timeout: 30 * time.Second}}
	deadline := time.Now().Add(bootTimeout)
	for {
		select {
		case err := <-done:
			t.Fatalf("server exited while starting: %v", err)
		default:
		}
		var token []byte
		if tokenFile != "" {
			token, _ = os.ReadFile(filepath.Clean(tokenFile))
		}
		if resp, err := s.client.Get(base + "/readyz"); err == nil {
			_ = resp.Body.Close()
			if resp.StatusCode == http.StatusOK && (tokenFile == "" || len(token) > 0) {
				s.harness = string(token)
				return s
			}
		}
		if time.Now().After(deadline) {
			t.Fatal("the server was not ready in time")
		}
		time.Sleep(50 * time.Millisecond)
	}
}

type reply struct {
	status int
	body   []byte
}

func (r reply) json(t *testing.T) map[string]any {
	t.Helper()
	out := map[string]any{}
	if len(r.body) > 0 {
		if err := json.Unmarshal(r.body, &out); err != nil {
			t.Fatalf("body %q: %v", r.body, err)
		}
	}
	return out
}

func (s *stack) send(method, path string, body any, header http.Header) reply {
	s.t.Helper()
	var buf io.Reader
	if body != nil {
		raw, err := json.Marshal(body)
		if err != nil {
			s.t.Fatal(err)
		}
		buf = bytes.NewReader(raw)
	}
	req, err := http.NewRequest(method, s.base+path, buf)
	if err != nil {
		s.t.Fatal(err)
	}
	req.Header = header.Clone()
	if req.Header == nil {
		req.Header = http.Header{}
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := s.client.Do(req)
	if err != nil {
		s.t.Fatal(err)
	}
	defer func() { _ = resp.Body.Close() }()
	raw, err := io.ReadAll(resp.Body)
	if err != nil {
		s.t.Fatal(err)
	}
	return reply{status: resp.StatusCode, body: raw}
}

func statusText(r reply) string { return strconv.Itoa(r.status) + " " + string(r.body) }
