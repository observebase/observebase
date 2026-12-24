package main

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"syscall"
	"testing"

	"github.com/mark3labs/mcp-go/mcp"
)

func rpc(t *testing.T, url, method string, params any) map[string]any {
	t.Helper()
	body, err := json.Marshal(map[string]any{"jsonrpc": "2.0", "id": 1, "method": method, "params": params})
	if err != nil {
		t.Fatal(err)
	}
	req, err := http.NewRequestWithContext(t.Context(), http.MethodPost, url+endpointPath, bytes.NewReader(body))
	if err != nil {
		t.Fatal(err)
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json, text/event-stream")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = resp.Body.Close() }()
	raw, _ := io.ReadAll(resp.Body)
	var out map[string]any
	if err := json.Unmarshal(raw, &out); err != nil {
		t.Fatalf("%s: %s", method, raw)
	}
	result, _ := out["result"].(map[string]any)
	return result
}

func callTool(t *testing.T, url, name string, args map[string]any) (string, bool) {
	t.Helper()
	result := rpc(t, url, "tools/call", map[string]any{"name": name, "arguments": args})
	content := result["content"].([]any)[0].(map[string]any)
	isErr, _ := result["isError"].(bool)
	return content["text"].(string), isErr
}

func TestTheMCPServerOffersThreeReadOnlyTools(t *testing.T) {
	t.Parallel()
	code, _ := tree(t)
	srv := httptest.NewServer(NewHandler(code, "test"))
	defer srv.Close()

	tools := rpc(t, srv.URL, "tools/list", map[string]any{})["tools"].([]any)
	var names []string
	for _, raw := range tools {
		tool := raw.(map[string]any)
		names = append(names, tool["name"].(string))
		ann := tool["annotations"].(map[string]any)
		if ann["readOnlyHint"] != true || ann["destructiveHint"] != false || ann["openWorldHint"] != false {
			t.Errorf("%s annotations = %v", tool["name"], ann)
		}
	}
	if strings.Join(names, ",") != "grep,list_dir,read_file" {
		t.Errorf("tools = %v", names)
	}
	cases := []struct {
		tool  string
		args  map[string]any
		want  string
		isErr bool
	}{
		{"read_file", map[string]any{"path": "README.md", "offset": 2, "limit": 1}, "     2\tworld\n", false},
		{"read_file", map[string]any{"path": "../outside/secret.txt"}, "path is outside the root", true},
		{"read_file", map[string]any{}, "path is required", true},
		{"list_dir", map[string]any{"path": "src"}, "main.go\nsub/\n", false},
		{"list_dir", map[string]any{}, "path is required", true},
		{"grep", map[string]any{"pattern": "deep", "path": "src", "glob": "*.txt"}, "src/sub/deep.txt:1: deep hello\n", false},
		{"grep", map[string]any{}, "pattern is required", true},
	}
	for _, c := range cases {
		if got, isErr := callTool(t, srv.URL, c.tool, c.args); got != c.want || isErr != c.isErr {
			t.Errorf("%s(%v) = %q, error %v", c.tool, c.args, got, isErr)
		}
	}
}

func TestAnUnexpectedFailureAnswersAFixedMessage(t *testing.T) {
	t.Parallel()
	handler := call(func(context.Context, mcp.CallToolRequest) (string, error) {
		return "", errors.New("disk on fire at /srv/secret")
	})
	res, err := handler(context.Background(), mcp.CallToolRequest{})
	if err != nil || !res.IsError || res.Content[0].(mcp.TextContent).Text != "the server could not complete the call" {
		t.Errorf("result = %+v, %v", res, err)
	}
}

func TestTheHealthProbe(t *testing.T) {
	t.Parallel()
	code, _ := tree(t)
	srv := httptest.NewServer(NewHandler(code, "test"))
	defer srv.Close()
	failing := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusServiceUnavailable) }))
	defer failing.Close()
	addr := strings.TrimPrefix(srv.URL, "http://")
	port := addr[strings.LastIndex(addr, ":"):]
	cases := map[string]int{
		addr: 0,
		port: 0,
		strings.TrimPrefix(failing.URL, "http://"): 1,
		"127.0.0.1:1": 1,
	}
	for a, want := range cases {
		if got := probe(a); got != want {
			t.Errorf("probe(%s) = %d, want %d", a, got, want)
		}
	}
}

func TestTheListenAddressDefaultsToLoopback(t *testing.T) {
	t.Setenv("CODESERVER_ADDR", "")
	if got := listenDefault(); got != "127.0.0.1:8080" {
		t.Errorf("default = %q", got)
	}
	t.Setenv("CODESERVER_ADDR", "0.0.0.0:9000")
	if got := listenDefault(); got != "0.0.0.0:9000" {
		t.Errorf("from env = %q", got)
	}
	if err := run(t.TempDir()+"/missing", "127.0.0.1:0"); err == nil || !strings.HasPrefix(err.Error(), "open root: ") {
		t.Errorf("run(missing) = %v", err)
	}
	if err := run(t.TempDir(), "127.0.0.1:-1"); err == nil {
		t.Errorf("run on a bad address returned nil")
	}
}

type onLine struct {
	line string
	once sync.Once
	seen chan struct{}
}

func (o *onLine) Write(p []byte) (int, error) {
	if strings.Contains(string(p), o.line) {
		o.once.Do(func() { close(o.seen) })
	}
	return len(p), nil
}

func TestRunStopsCleanlyOnSIGTERM(t *testing.T) {
	listening := &onLine{line: "codeserver listening", seen: make(chan struct{})}
	previous := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(listening, nil)))
	t.Cleanup(func() { slog.SetDefault(previous) })
	done := make(chan error, 1)
	go func() { done <- run(t.TempDir(), "127.0.0.1:0") }()
	<-listening.seen
	if err := syscall.Kill(syscall.Getpid(), syscall.SIGTERM); err != nil {
		t.Fatal(err)
	}
	if err := <-done; err != nil {
		t.Errorf("run = %v", err)
	}
}
