package main

import (
	"bytes"
	"context"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"
)

func keyFile(t *testing.T, dir, name, content string) string {
	t.Helper()
	path := filepath.Join(dir, name)
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestFlagsAreCheckedBeforeAnyLoadStarts(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	viewers := keyFile(t, dir, "viewers", "obk_v1\n\n  obk_v2  \n")
	editors := keyFile(t, dir, "editors", "obk_e1\n")
	empty := keyFile(t, dir, "empty", "\n \n")
	base := []string{"--target", "http://localhost:48080", "--label", "smoke", "--viewer-keys", viewers, "--editor-keys", editors}
	with := func(extra ...string) []string { return append(append([]string{}, base...), extra...) }
	cases := []struct {
		args []string
		want string
	}{
		{[]string{"--label", "x", "all"}, "--target and --label are required"},
		{[]string{"--target", "http://localhost:48080", "--label", "Bad_Label", "all"}, `--label "Bad_Label" must be lowercase letters, digits and dashes`},
		{[]string{"--target", "http://localhost:8080", "--label", "x", "all"}, "8080 is the demo stack or a local server, not the replicas stack; run make replicas-up and target http://localhost:48080"},
		{with("--replica", "http://localhost:8080", "all"), "--replica: 8080 is the demo stack or a local server, not the replicas stack; run make replicas-up and target http://localhost:48080"},
		{with(), "name a scenario: viewers, streams, mcp, agent or all"},
		{with("viewers", "nope"), `unknown scenario "nope"; use viewers, streams, mcp, agent or all`},
		{with("--builds", "20,0", "all"), `--builds "20,0" must be positive integers separated by commas`},
		{with("--builds", "x", "all"), `--builds "x" must be positive integers separated by commas`},
		{[]string{"--target", "http://localhost:48080", "--label", "x", "--viewer-keys", empty, "all"}, "--viewer-keys: " + empty + " holds no keys"},
		{[]string{"--target", "http://localhost:48080", "--label", "x", "--viewer-keys", viewers, "--editor-keys", filepath.Join(dir, "missing"), "all"}, "--editor-keys: read keys: open " + filepath.Join(dir, "missing") + ": no such file or directory"},
		{[]string{"--nope"}, "flag provided but not defined: -nope"},
	}
	for _, c := range cases {
		if _, err := parseFlags(c.args, &bytes.Buffer{}); err == nil || err.Error() != c.want {
			t.Errorf("parseFlags(%q) err = %v\nwant %s", c.args, err, c.want)
		}
	}
	cfg, err := parseFlags(with("--remote", "load.example.com", "--replica", "https://load.example.com:9000", "--builds", " 5, 7", "streams", "all"), &bytes.Buffer{})
	if err != nil {
		t.Fatal(err)
	}
	if cfg.target.String() != "http://localhost:48080" || !reflect.DeepEqual(cfg.viewerKeys, []string{"obk_v1", "obk_v2"}) || !reflect.DeepEqual(cfg.builds, []int{5, 7}) ||
		!reflect.DeepEqual(cfg.scenarios, []string{"viewers", "streams", "mcp", "agent"}) || cfg.viewers != 200 || cfg.duration != 3*time.Minute {
		t.Errorf("cfg = %+v", cfg)
	}
	flags := cfg.describe()
	if flags["viewer_keys"] != "2" || flags["builds"] != "[5 7]" || flags["replicas"] != "https://load.example.com:9000" || strings.Contains(strings.Join(mapValues(flags), " "), "obk_") {
		t.Errorf("describe = %v", flags)
	}
}

func mapValues(m map[string]string) []string {
	var out []string
	for _, v := range m {
		out = append(out, v)
	}
	return out
}

func TestRunNeverPrintsAKey(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	leaky := filepath.Join(dir, "obk_secretkey123")
	var stdout, stderr bytes.Buffer
	code := run([]string{"--target", "http://localhost:48080", "--label", "x", "--viewer-keys", leaky, "all"}, &stdout, &stderr)
	if code != 2 || strings.Contains(stderr.String(), "secretkey123") || !strings.Contains(stderr.String(), "obk_[redacted]") {
		t.Errorf("exit %d stderr %q", code, stderr.String())
	}
	if code := run([]string{"-h"}, &stdout, &bytes.Buffer{}); code != 0 {
		t.Errorf("help exit %d", code)
	}
	if got := redact("Bearer obk_abc-DEF_1 and obk_x"); got != "Bearer obk_[redacted] and obk_[redacted]" {
		t.Errorf("redact = %q", got)
	}
}

func TestExecuteWritesAReportAndFailsOnAFailedGate(t *testing.T) {
	t.Parallel()
	out := t.TempDir()
	cfg, err := parseFlags([]string{"--target", "http://localhost:48080", "--label", "smoke", "--out", out,
		"--viewer-keys", keyFile(t, out, "v", "obk_v\n"), "--editor-keys", keyFile(t, out, "e", "obk_e\n"), "viewers"}, &bytes.Buffer{})
	if err != nil {
		t.Fatal(err)
	}
	cfg.scenarios = nil
	var stdout, stderr bytes.Buffer
	if code := execute(context.Background(), cfg, &stdout, &stderr); code != 0 || !strings.HasPrefix(stdout.String(), "report directory: "+out+"/") {
		t.Errorf("exit %d stdout %q stderr %q", code, stdout.String(), stderr.String())
	}
	cfg.scenarios = []string{"bogus"}
	stdout.Reset()
	if code := execute(context.Background(), cfg, &stdout, &stderr); code != 1 || !strings.HasSuffix(stdout.String(), "FAIL  bogus ran to the end\n") {
		t.Errorf("exit %d stdout %q", code, stdout.String())
	}
	cfg.out = filepath.Join(out, "v")
	stderr.Reset()
	if code := execute(context.Background(), cfg, &stdout, &stderr); code != 2 || !strings.HasPrefix(stderr.String(), "loadtest: create the report directory: ") {
		t.Errorf("exit %d stderr %q", code, stderr.String())
	}
	e := newEnv(cfg)
	if e.viewerKey(3) != "obk_v" || e.editorKey(1) != "obk_e" || len(e.scrapers) != 1 || e.scrapers[0].baseURL != "http://localhost:48080" {
		t.Errorf("env = %+v", e)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if e.sleep(ctx, time.Hour) || !e.sleep(context.Background(), time.Nanosecond) {
		t.Errorf("sleep does not follow its context")
	}
	if got := e.scrapeAll(ctx); len(got) != 1 || got[0] != nil {
		t.Errorf("scrapeAll on a canceled context = %v", got)
	}
}

func TestAPIRepliesAreClassifiedAndRedacted(t *testing.T) {
	t.Parallel()
	long := strings.Repeat("x", 300)
	cases := []struct {
		r                          reply
		ok                         bool
		failure, message, describe string
	}{
		{reply{status: 204}, true, "http_204", "", "204 "},
		{reply{status: 403, body: []byte(`{"error":"key obk_abc refused","code":"forbidden_role"}`)}, false, "forbidden_role", "key obk_[redacted] refused", `403 {"error":"key obk_[redacted] refused","code":"forbidden_role"}`},
		{reply{status: 404, body: []byte(`{"error":"no such run","code":"not_found"}`)}, false, "not_found", "no such run", `404 {"error":"no such run","code":"not_found"}`},
		{reply{status: 503, body: []byte(busyReply)}, false, "busy", "server is busy", "503 " + busyReply},
		{reply{status: 502, body: []byte(long)}, false, "http_502", long[:200], "502 " + long[:200]},
		{reply{err: errors.New("dial obk_k: refused")}, false, "transport", "dial obk_[redacted]: refused", "dial obk_[redacted]: refused"},
	}
	for _, c := range cases {
		if c.r.ok() != c.ok || c.r.failureCode() != c.failure || c.r.message() != c.message || c.r.describe() != c.describe {
			t.Errorf("%+v: ok %v failure %q message %q describe %q", c.r, c.r.ok(), c.r.failureCode(), c.r.message(), c.r.describe())
		}
	}
	rec := newRecorder()
	cases[0].r.record(rec)
	cases[1].r.record(rec)
	if rec.Count() != 1 || rec.Codes()["forbidden_role"] != 1 {
		t.Errorf("record = %d %v", rec.Count(), rec.Codes())
	}
}

func TestTheAPIClientSendsTheKeyOnlyAsABearerToken(t *testing.T) {
	t.Parallel()
	seen := make(chan string, 2)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		seen <- r.Method + " " + r.URL.Path + " " + r.Header.Get("Authorization") + " " + r.Header.Get("Content-Type") + " " + string(body)
		w.WriteHeader(http.StatusCreated)
	}))
	defer srv.Close()
	a := newAPIClient(srv.URL+"/", time.Second)
	if r := a.post(context.Background(), "obk_k", "/api/v1/x", map[string]int{"a": 1}); !r.ok() || r.status != http.StatusCreated {
		t.Errorf("post = %d %v", r.status, r.err)
	}
	if got := <-seen; got != `POST /api/v1/x Bearer obk_k application/json {"a":1}` {
		t.Errorf("post sent %q", got)
	}
	a.get(context.Background(), "obk_k", "/y")
	if got := <-seen; got != "GET /y Bearer obk_k  " {
		t.Errorf("get sent %q", got)
	}
	if r := a.post(context.Background(), "k", "/x", make(chan int)); r.err == nil {
		t.Errorf("an unencodable payload was sent")
	}
	if r := a.call(context.Background(), "k", "BAD METHOD", "/x", nil); r.err == nil {
		t.Errorf("a bad method was sent")
	}
	if r := newAPIClient("http://127.0.0.1:1", time.Second).get(context.Background(), "k", "/"); r.err == nil || r.failureCode() != "transport" {
		t.Errorf("unreachable = %+v", r)
	}
}
