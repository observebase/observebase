package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"io/fs"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync"
	"testing"
)

const busyReply = `{"error":{"code":-32000,"data":{"code":"busy"},"message":"server is busy"},"id":null,"jsonrpc":"2.0"}`

type fakeTarget struct {
	srv         *httptest.Server
	created     string
	annotating  func()
	mu          sync.Mutex
	subscribers []chan string
	annotations int
	mcpCalls    map[string]int
	polls       map[string]int
}

func newFakeTarget(t *testing.T, created string) *fakeTarget {
	t.Helper()
	f := &fakeTarget{created: created, mcpCalls: map[string]int{}, polls: map[string]int{}}
	f.srv = httptest.NewServer(http.HandlerFunc(f.serve))
	t.Cleanup(f.srv.Close)
	return f
}

func createdDashboard(id string, panels int) string {
	list := make([]string, panels)
	for i := range list {
		list[i] = fmt.Sprintf(`{"id":"p%d"}`, i)
	}
	return `{"dashboard":{"id":` + jsonString(id) + `},"version":{"version":1,"spec":{"panels":[` + strings.Join(list, ",") + `]}}}`
}

func jsonString(s string) string {
	raw, _ := json.Marshal(s)
	return string(raw)
}

func (f *fakeTarget) count(counts map[string]int, key string) int {
	f.mu.Lock()
	defer f.mu.Unlock()
	counts[key]++
	return counts[key]
}

func (f *fakeTarget) serve(w http.ResponseWriter, r *http.Request) {
	key := strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer ")
	path := r.URL.Path
	switch {
	case path == "/metrics":
		_, _ = io.WriteString(w, "process_resident_memory_bytes 1000\nobservebase_datasource_slots_in_use{datasource=\"prom\"} 2\n")
	case r.Method == http.MethodPost && path == "/api/v1/dashboards":
		if f.created == "" {
			http.Error(w, `{"code":"internal"}`, http.StatusInternalServerError)
			return
		}
		w.WriteHeader(http.StatusCreated)
		_, _ = io.WriteString(w, f.created)
	case strings.HasSuffix(path, "/data"):
		<-r.Context().Done()
	case strings.HasPrefix(path, "/api/v1/dashboards/"):
		_, _ = io.WriteString(w, `{}`)
	case path == "/mcp":
		f.mcp(w, r)
	case path == "/api/v1/activity/stream":
		f.stream(w, r, key)
	case path == "/api/v1/annotations":
		f.annotate(w)
	case r.Method == http.MethodPost && path == "/api/v1/runs":
		f.submit(w, key)
	case strings.HasPrefix(path, "/api/v1/runs/"):
		f.poll(w, strings.TrimPrefix(path, "/api/v1/runs/"))
	default:
		http.NotFound(w, r)
	}
}

func (f *fakeTarget) mcp(w http.ResponseWriter, r *http.Request) {
	var call struct {
		Params struct {
			Name string `json:"name"`
		} `json:"params"`
	}
	_ = json.NewDecoder(r.Body).Decode(&call)
	switch call.Params.Name {
	case "list_datasources":
		w.WriteHeader(http.StatusServiceUnavailable)
		_, _ = io.WriteString(w, busyReply)
	case "list_metrics":
		w.WriteHeader(http.StatusInternalServerError)
		_, _ = io.WriteString(w, `{"code":"internal"}`)
	case "query_instant":
		_, _ = io.WriteString(w, "event: message\ndata: {\"result\":{\"isError\":true,\"content\":[{\"text\":\"bad query\"}]}}\n\n")
	default:
		if f.count(f.mcpCalls, call.Params.Name) > 1 {
			<-r.Context().Done()
			return
		}
		_, _ = io.WriteString(w, `{"result":{"content":[{"text":"ok"}]}}`)
	}
}

func (f *fakeTarget) stream(w http.ResponseWriter, r *http.Request, key string) {
	switch key {
	case "obk_v1":
		w.WriteHeader(http.StatusForbidden)
		return
	case "obk_v2":
		conn, _, err := http.NewResponseController(w).Hijack()
		if err == nil {
			_ = conn.Close()
		}
		return
	case "obk_v3":
		w.Header().Set("Content-Type", "text/event-stream")
		_, _ = io.WriteString(w, ": no ready event\n")
		return
	}
	w.Header().Set("Content-Type", "text/event-stream")
	if key == "obk_v4" {
		_, _ = io.WriteString(w, "event: ready\ndata: {}\n\n")
		return
	}
	events := make(chan string, 8)
	f.mu.Lock()
	f.subscribers = append(f.subscribers, events)
	f.mu.Unlock()
	_, _ = io.WriteString(w, "event: ready\ndata: {}\n\n")
	_ = http.NewResponseController(w).Flush()
	for {
		select {
		case <-r.Context().Done():
			return
		case ev := <-events:
			_, _ = io.WriteString(w, ev)
			_ = http.NewResponseController(w).Flush()
		}
	}
}

func (f *fakeTarget) annotate(w http.ResponseWriter) {
	if f.annotating != nil {
		f.annotating()
	}
	f.mu.Lock()
	f.annotations++
	n, subscribers := f.annotations, f.subscribers
	f.mu.Unlock()
	switch n {
	case 1:
		for _, s := range subscribers {
			s <- "event: activity\ndata: {\"type\":\"annotation.created\",\"target\":{\"id\":\"a1\"}}\n\n"
		}
		w.WriteHeader(http.StatusCreated)
		_, _ = io.WriteString(w, `{"id":"a1"}`)
	case 2:
		w.WriteHeader(http.StatusInternalServerError)
		_, _ = io.WriteString(w, `{"code":"internal"}`)
	default:
		w.WriteHeader(http.StatusCreated)
		_, _ = io.WriteString(w, `{}`)
	}
}

func (f *fakeTarget) submit(w http.ResponseWriter, key string) {
	switch key {
	case "obk_e1":
		w.WriteHeader(submitAccepts)
		_, _ = io.WriteString(w, `{"request":{}}`)
	case "obk_e2":
		w.WriteHeader(http.StatusInternalServerError)
		_, _ = io.WriteString(w, `{"code":"internal"}`)
	case "obk_e3":
		w.WriteHeader(tooManyRequests)
		_, _ = io.WriteString(w, `{"code":"rate_limited"}`)
	default:
		w.WriteHeader(submitAccepts)
		_, _ = io.WriteString(w, map[string]string{"obk_e0": `{"request":{"id":"r0"}}`, "obk_e4": `{"request":{"id":"r4"}}`, "obk_e5": `{"request":{"id":"r5"}}`}[key])
	}
}

func (f *fakeTarget) poll(w http.ResponseWriter, id string) {
	n := f.count(f.polls, id)
	switch {
	case id == "r0" && n == 1:
		w.WriteHeader(http.StatusInternalServerError)
	case id == "r0":
		_, _ = io.WriteString(w, `{"request":{"status":"succeeded","attempts":2}}`)
	case id == "r4" && n == 1:
		_, _ = io.WriteString(w, `{"request":`)
	case id == "r4":
		_, _ = io.WriteString(w, `{"request":{"status":"failed","attempts":1,"failure_code":"model_error","error":"key obk_secret refused"}}`)
	default:
		_, _ = io.WriteString(w, `{"request":{"status":"running"}}`)
	}
}

func fakeConfig(t *testing.T, f *fakeTarget, args ...string) *config {
	t.Helper()
	dir := t.TempDir()
	viewers := keyFile(t, dir, "viewers", "obk_v0\nobk_v1\nobk_v2\nobk_v3\nobk_v4\n")
	editors := keyFile(t, dir, "editors", "obk_e0\nobk_e1\nobk_e2\nobk_e3\nobk_e4\nobk_e5\n")
	base := []string{"--target", f.srv.URL, "--label", "fake", "--out", dir, "--viewer-keys", viewers, "--editor-keys", editors, "--ramp", "0s"}
	cfg, err := parseFlags(append(base, args...), &bytes.Buffer{})
	if err != nil {
		t.Fatal(err)
	}
	return cfg
}

func readReport(t *testing.T, stdout string) report {
	t.Helper()
	_, after, _ := strings.Cut(stdout, "report directory: ")
	dir, _, _ := strings.Cut(after, "\n")
	raw, err := fs.ReadFile(os.DirFS(dir), "report.json")
	if err != nil {
		t.Fatal(err)
	}
	var r report
	if err := json.Unmarshal(raw, &r); err != nil {
		t.Fatal(err)
	}
	return r
}

func metricsOf(r report) map[string]string {
	out := map[string]string{}
	for _, s := range r.Sections {
		for _, m := range s.Metrics {
			out[s.Title+": "+m.Name] = m.text()
		}
	}
	return out
}

func gatesOf(r report) map[string]bool {
	out := map[string]bool{}
	for _, g := range r.Gates {
		out[g.Name] = g.Pass
	}
	return out
}

func canceled() context.Context {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	return ctx
}
