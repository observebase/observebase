package contract

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/observebase/observebase/internal/db/dbtest"
)

func TestAnAskResolvesItsContextThroughTheServersObjectKinds(t *testing.T) {
	file := filepath.Join(t.TempDir(), "datasources.yaml")
	datasources := "datasources:\n" +
		"  - uid: prom\n    type: prometheus\n    prometheus:\n      url: http://127.0.0.1:9\n" +
		"  - uid: vault\n    type: prometheus\n    audience: admins\n    prometheus:\n      url: http://127.0.0.1:9\n"
	if err := os.WriteFile(file, []byte(datasources), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("OBSERVEBASE_DATASOURCES_FILE", file)
	s := boot(t, dbtest.New(t))
	ada := s.member("Ada", "editor")
	_, dash := s.folderAndDashboard(ada, "Checkout")

	started := runOf(s.want(ada, "POST", "/runs", map[string]any{"prompt": "Why is checkout slow?", "dashboard_id": dash, "context": []any{
		map[string]any{"kind": "panel", "id": "notes", "parent_id": dash},
		map[string]any{"kind": "datasource", "id": "prom"},
		map[string]any{"kind": "service", "id": "checkout", "parent_id": "prom"},
		map[string]any{"kind": "dashboard", "id": "0190a5c0-0000-7000-8000-00000000abcd"},
		map[string]any{"kind": "datasource", "id": "vault"},
	}}, 202))
	if dropped := num(started["context_dropped"]); dropped != 2 {
		t.Errorf("context_dropped = %d, want the unknown dashboard and the Admins-only datasource", dropped)
	}
	var kept []string
	for _, raw := range started["context"].([]any) {
		ref := raw.(map[string]any)
		parent, _ := ref["parent_id"].(string)
		kept = append(kept, ref["kind"].(string)+" "+ref["id"].(string)+" "+parent+" "+ref["name"].(string))
	}
	want := []string{"panel notes " + dash + " Notes", "datasource prom  prom", "service checkout prom checkout"}
	if strings.Join(kept, "|") != strings.Join(want, "|") {
		t.Errorf("context = %q, want %q", kept, want)
	}

	refused := s.as(ada, "POST", "/runs", map[string]any{"prompt": "Why?", "context": []any{map[string]any{"kind": "panel", "id": "notes"}}})
	if refused.status != 400 || !strings.Contains(string(refused.body), "context: a panel needs its id and its dashboard as parent_id") {
		t.Errorf("a panel without its dashboard = %s", statusText(refused))
	}
}
