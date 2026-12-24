package contract

import (
	"encoding/json"
	"flag"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

var updateGoldens = flag.Bool("update", false, "rewrite the golden answers in testdata")

var momentPattern = regexp.MustCompile(`"\d{4}-\d{2}-\d{2}T\d{2}:\d{2}:\d{2}(\.\d+)?(Z|[+-]\d{2}:\d{2})"`)

type fixtureWorld struct {
	*stack
	ada, bea, cy, dee user
}

func bootFixture(t *testing.T) *fixtureWorld {
	t.Helper()
	s := boot(t, loadedFixture(t))
	s.exec(`UPDATE oauth_grants SET resource = $1`, s.base+"/mcp")
	return &fixtureWorld{stack: s,
		ada: s.signIn("ada@" + emailDomain), bea: s.signIn("bea@" + emailDomain),
		cy: s.signIn("cy@" + emailDomain), dee: s.signIn("dee@" + emailDomain)}
}

func (s *stack) normalized(raw []byte) []byte {
	s.t.Helper()
	var v any
	if err := json.Unmarshal(raw, &v); err != nil {
		s.t.Fatalf("answer %q: %v", raw, err)
	}
	pretty, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		s.t.Fatal(err)
	}
	out := momentPattern.ReplaceAll(pretty, []byte(`"<time>"`))
	out = []byte(strings.ReplaceAll(string(out), s.base, "http://server"))
	return append(out, '\n')
}

func (s *stack) golden(name string, raw []byte) {
	s.t.Helper()
	got := s.normalized(raw)
	path := filepath.Join("testdata", "golden", name+".json")
	if *updateGoldens {
		if err := os.MkdirAll(filepath.Dir(path), 0o750); err != nil {
			s.t.Fatal(err)
		}
		if err := os.WriteFile(path, got, 0o600); err != nil {
			s.t.Fatal(err)
		}
		return
	}
	want, err := os.ReadFile(filepath.Clean(path))
	if err != nil {
		s.t.Fatalf("%s: %v (run with -update to write it)", name, err)
	}
	if string(want) != string(got) {
		s.t.Errorf("%s differs from %s:\n%s", name, path, lineDiff(string(want), string(got)))
	}
}

func lineDiff(want, got string) string {
	w, g := strings.Split(want, "\n"), strings.Split(got, "\n")
	var b strings.Builder
	for i := 0; i < max(len(w), len(g)); i++ {
		var wl, gl string
		if i < len(w) {
			wl = w[i]
		}
		if i < len(g) {
			gl = g[i]
		}
		if wl != gl {
			b.WriteString("line " + itoa(i+1) + "\n- " + wl + "\n+ " + gl + "\n")
			if b.Len() > 4000 {
				break
			}
		}
	}
	return b.String()
}

func itoa(n int) string { return strings.TrimSpace(strings.Repeat(" ", 0) + jsonNumber(n)) }

func jsonNumber(n int) string {
	raw, _ := json.Marshal(n)
	return string(raw)
}

func (s *stack) getGolden(name string, p user, path string) {
	s.t.Helper()
	r := s.as(p, "GET", path, nil)
	if r.status != 200 {
		s.t.Fatalf("GET %s as %s = %s", path, p.name, statusText(r))
	}
	s.golden(name, r.body)
}

func (s *stack) getGoldenNaming(name string, p user, path, id, label string) {
	s.t.Helper()
	r := s.as(p, "GET", path, nil)
	if r.status != 200 {
		s.t.Fatalf("GET %s as %s = %s", path, p.name, statusText(r))
	}
	s.golden(name, []byte(strings.ReplaceAll(string(r.body), id, label)))
}

func (s *stack) toolGolden(name, token, tool string, args map[string]any) {
	s.t.Helper()
	r := s.tool(token, tool, args)
	if r.isError {
		s.t.Fatalf("%s: %s", tool, r.text)
	}
	if brief, ok := r.value["brief"].(map[string]any); ok && brief["guide"] != nil {
		brief["guide"] = "<the authoring guide>"
	}
	maskTheRunsChat(r.value)
	raw, err := json.Marshal(r.value)
	if err != nil {
		s.t.Fatal(err)
	}
	s.golden(name, raw)
}

func maskTheRunsChat(answer map[string]any) {
	brief, _ := answer["brief"].(map[string]any)
	input, _ := brief["run_input"].(map[string]any)
	run, _ := input["run"].(map[string]any)
	place, _ := run["place"].(map[string]any)
	if place != nil && place["chat_id"] != nil {
		place["chat_id"] = "<the run's chat>"
	}
}

func (w *fixtureWorld) idOf(sql string, args ...any) string {
	w.t.Helper()
	v, ok := w.one(sql, args...).(string)
	if !ok {
		w.t.Fatalf("%s gave no id", sql)
	}
	return v
}

func TestTheFixtureAnswersAsRecorded(t *testing.T) {
	w := bootFixture(t)
	dashboard := w.idOf(`SELECT id::text FROM dashboards WHERE title = 'Checkout'`)
	observation := w.idOf(`SELECT id::text FROM observations WHERE title = 'Checkout latency in eu-west'`)
	proposal := w.idOf(`SELECT id::text FROM proposals LIMIT 1`)
	chat := w.idOf(`SELECT id::text FROM conversations WHERE visibility = 'private' AND dashboard_id = $1`, dashboard)
	ask := w.idOf(`SELECT id::text FROM runs WHERE conversation_id = $1 ORDER BY created_at LIMIT 1`, chat)
	held := w.query(`SELECT r.id::text AS id, r.attempt, r.claim_epoch, a.grant_id::text AS grant FROM runs r JOIN agents a ON a.id = r.agent_id WHERE a.kind = 'mcp'`)
	if len(held) != 1 {
		t.Fatalf("held runs %v", held)
	}
	grant := w.accessToken(held[0]["grant"].(string))

	w.getGolden("http-chats-ada", w.ada, "/chats?visibility=private")
	w.getGolden("http-chat-ada", w.ada, "/chats/"+chat)
	w.getGolden("http-threads-dashboard", w.bea, "/threads?target=dashboard:"+dashboard)
	w.getGolden("http-threads-observation", w.bea, "/threads?target=observation:"+observation)
	w.getGolden("http-threads-proposal", w.ada, "/threads?target=proposal:"+proposal)
	w.getGolden("http-observebase-ask", w.ada, "/runs/"+ask)
	shared := w.idOf(`SELECT id::text FROM conversations WHERE visibility = 'shared' AND dashboard_id = $1`, dashboard)
	w.getGoldenNaming("http-inbox-ada", w.ada, "/inbox", shared, "the shared conversation of the dashboard")
	w.getGoldenNaming("http-inbox-bea", w.bea, "/inbox", shared, "the shared conversation of the dashboard")

	w.toolGolden("mcp-list-chats", grant, "list_chats", map[string]any{"visibility": "private"})
	w.toolGolden("mcp-get-chat", grant, "get_chat", map[string]any{"id": chat})
	w.toolGolden("mcp-list-threads", grant, "list_threads", map[string]any{"target": "dashboard:" + dashboard})
	w.toolGolden("mcp-get-run-brief", grant, "get_run_brief", map[string]any{"run_id": held[0]["id"], "attempt": held[0]["attempt"], "claim_epoch": held[0]["claim_epoch"]})
	w.toolGolden("mcp-claim-run-empty", grant, "claim_run", map[string]any{"wait_seconds": 0})
}
