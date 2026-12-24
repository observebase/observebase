//go:build e2e

package e2e

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"
)

const (
	callLimit    = 30 * time.Second
	runLimit     = 2 * time.Minute
	dataLimit    = 2 * time.Minute
	shownOfABody = 1200
)

var (
	baseURL = "http://localhost:" + envOr("OBSERVEBASE_E2E_PORT", "18080")

	transport = http.DefaultTransport
)

func envOr(name, otherwise string) string {
	if value := os.Getenv(name); value != "" {
		return value
	}
	return otherwise
}

func TestMain(m *testing.M) {
	ready, err := (&http.Client{Timeout: callLimit}).Get(baseURL + "/readyz")
	if err == nil {
		err = ready.Body.Close()
	}
	if err != nil || ready.StatusCode != http.StatusOK {
		fmt.Fprintf(os.Stderr, "no server is ready at %s; start one with make e2e-up\n", baseURL)
		os.Exit(1)
	}
	os.Exit(m.Run())
}

type caller struct {
	name string
	sign func(*http.Request)
}

var nobody = caller{name: "nobody", sign: func(*http.Request) {}}

func withKey(name, token string) caller {
	return caller{name: name, sign: func(r *http.Request) { r.Header.Set("Authorization", "Bearer "+token) }}
}

func (c caller) with(header, value string) caller {
	return caller{name: c.name + " with " + header + " " + value, sign: func(r *http.Request) {
		c.sign(r)
		r.Header.Set(header, value)
	}}
}

type answer struct {
	call   string
	status int
	header http.Header
	body   []byte
}

func (c caller) send(t *testing.T, method, path string, body any) answer {
	t.Helper()
	call := method + " " + path + " by " + c.name
	var sent io.Reader
	if body != nil {
		raw, err := json.Marshal(body)
		if err != nil {
			t.Fatalf("%s: encode the body: %v", redacted(call), err)
		}
		sent = bytes.NewReader(raw)
	}
	ctx, cancel := context.WithTimeout(t.Context(), callLimit)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, method, baseURL+path, sent)
	if err != nil {
		t.Fatal(redacted(err.Error()))
	}
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	c.sign(req)
	res, err := transport.RoundTrip(req)
	if err != nil {
		t.Fatalf("%s: %s", redacted(call), redacted(err.Error()))
	}
	defer func() { _ = res.Body.Close() }()
	read, err := io.ReadAll(res.Body)
	if err != nil {
		t.Fatalf("%s: read the answer: %s", redacted(call), redacted(err.Error()))
	}
	return answer{call: call, status: res.StatusCode, header: res.Header, body: read}
}

func (c caller) get(t *testing.T, path string) answer {
	t.Helper()
	return c.send(t, http.MethodGet, path, nil)
}

func (c caller) post(t *testing.T, path string, body any) answer {
	t.Helper()
	return c.send(t, http.MethodPost, path, body)
}

func (a answer) String() string {
	body := redacted(string(a.body))
	if len(body) > shownOfABody {
		body = body[:shownOfABody] + "..."
	}
	return fmt.Sprintf("%s answered %d %s", redacted(a.call), a.status, body)
}

func (a answer) want(t *testing.T, status int) answer {
	t.Helper()
	if a.status != status {
		t.Fatalf("want %d, but %s", status, a)
	}
	return a
}

func (a answer) refused(t *testing.T, status int, code string) {
	t.Helper()
	if got := read[struct{ Code string }](t, a.want(t, status)).Code; got != code {
		t.Fatalf("want the code %s, but %s", code, a)
	}
}

func (a answer) must(t *testing.T, holds bool, want string) {
	t.Helper()
	if !holds {
		t.Fatalf("want %s, but %s", want, a)
	}
}

func read[T any](t *testing.T, a answer) T {
	t.Helper()
	var value T
	if err := json.Unmarshal(a.body, &value); err != nil {
		t.Fatalf("want JSON (%v), but %s", err, a)
	}
	return value
}

func eventually(t *testing.T, limit time.Duration, want string, look func() (answer, bool)) answer {
	t.Helper()
	deadline := time.Now().Add(limit)
	for {
		last, holds := look()
		if holds {
			return last
		}
		if time.Now().After(deadline) {
			t.Fatalf("want %s within %s, but at the end %s", want, limit, last)
		}
		select {
		case <-t.Context().Done():
			t.Fatalf("stopped while waiting for %s; at the end %s", want, last)
		case <-time.After(500 * time.Millisecond):
		}
	}
}

var secrets = []*regexp.Regexp{
	regexp.MustCompile(`(?i)("\w*(?:token|secret|password)\w*"\s*:\s*")[^"]+`),
	regexp.MustCompile(`(/(?:p|public)/)[\w-]+`),
	regexp.MustCompile(`([?&](?:code|state)=)[^&"\s]+`),
}

func redacted(text string) string {
	for _, secret := range secrets {
		text = secret.ReplaceAllString(text, "${1}[redacted]")
	}
	return text
}

func TestAFailureShowsNoSecret(t *testing.T) {
	t.Parallel()
	a := answer{
		call: "GET /api/v1/public/hidden-1/panels/rps/data by nobody",
		body: []byte(`{"token":"hidden-2","url":"http://localhost/p/hidden-3","next":"/callback?code=hidden-4&state=hidden-5","client_secret": "hidden-6","label":"shown"}`),
	}
	if text := a.String(); strings.Contains(text, "hidden") || !strings.Contains(text, "shown") {
		t.Errorf("a failure reads %s", text)
	}
}

func unique(name string) string {
	return name + "-" + strings.ToLower(rand.Text()[:10])
}

func fixture[T any](t *testing.T, name string) T {
	t.Helper()
	raw, err := os.ReadFile(filepath.Join("fixtures", filepath.FromSlash(name)+".json"))
	if err != nil {
		t.Fatal(err)
	}
	var value T
	if err := json.Unmarshal(raw, &value); err != nil {
		t.Fatalf("fixture %s: %v", name, err)
	}
	return value
}

func prompt(t *testing.T, name string) string {
	t.Helper()
	return fixture[struct{ Prompt string }](t, "llm/"+name).Prompt
}
