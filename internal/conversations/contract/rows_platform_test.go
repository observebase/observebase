package contract

import (
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

const toolNamesFile = "mcp-tool-names.txt"

func TestAPublicLinkOpensItsDashboardWithoutSignInUntilRevoked(t *testing.T) {
	inBothModes(t, func(t *testing.T, mode agentMode) {
		w := bootSceneIn(t, mode)
		dash := w.dashboard(w.ada, "Checkout")

		created := w.want(w.ada, "POST", "/dashboards/"+dash+"/public-links", map[string]any{"variables": "frozen", "label": "Status page"}, 201)
		token, link := id(created, "token"), id(created, "link", "id")
		if !strings.HasPrefix(token, "pub_") || !strings.HasSuffix(id(created, "url"), "/p/"+token) {
			t.Errorf("created link = %v, want a pub_ token and a /p/ url", created)
		}

		read := w.send("GET", "/api/v1/public/"+token, nil, nil)
		if read.status != http.StatusOK {
			t.Fatalf("public read = %s", statusText(read))
		}
		page := read.json(t)
		if page["dashboard_id"] != dash || page["title"] != "Checkout" || pathOf(page, "spec", "title") != "Checkout" {
			t.Errorf("public read = %v, want the dashboard's latest version", page)
		}

		if got := w.send("GET", "/api/v1/public/pub_"+strings.Repeat("x", 43), nil, nil).status; got != http.StatusNotFound {
			t.Errorf("an unknown token answered %d, want 404", got)
		}
		if got := w.as(w.dee, "POST", "/dashboards/"+dash+"/public-links", map[string]any{"variables": "frozen"}).status; got != http.StatusForbidden {
			t.Errorf("a commenter creating a link answered %d, want 403", got)
		}

		w.want(w.ada, "DELETE", "/dashboards/"+dash+"/public-links/"+link, nil, 204)
		if got := w.send("GET", "/api/v1/public/"+token, nil, nil).status; got != http.StatusNotFound {
			t.Errorf("a revoked link answered %d, want 404", got)
		}
	})
}

func TestTheRecordedMCPToolsAreExactlyThoseSomeCredentialLists(t *testing.T) {
	w := bootScene(t)
	dash := w.dashboard(w.ada, "Checkout")
	viewer := w.member("Vee", "viewer")

	var union []string
	record := func(name, token string) {
		t.Helper()
		names := w.toolNames(token)
		if len(names) == 0 {
			t.Errorf("%s lists no tools", name)
		}
		union = append(union, names...)
	}
	record("the built-in agent", w.harness)
	for name, p := range map[string]user{"an admin": w.cy, "an editor": w.ada, "a commenter": w.dee, "a viewer": viewer} {
		_, token := w.oauthToken(p, "Client of "+name)
		record("the grant of "+name, token)
	}
	account := w.want(w.cy, "POST", "/service-accounts", map[string]any{"name": "pager", "role": "admin"}, 201)
	w.want(w.cy, "PATCH", "/service-accounts/"+id(account, "id"), map[string]any{"takes_runs": true}, 200)
	record("an admin service account key", id(w.want(w.cy, "POST", "/service-accounts/"+id(account, "id")+"/keys", map[string]any{"name": "pager key"}, 201), "token"))

	asked := w.want(w.ada, "POST", "/runs", map[string]any{"prompt": "Why is checkout slow?", "dashboard_id": dash}, 202)
	built := w.claimBuiltIn(id(asked, "request", "id"))
	record("a built-in run session", built.token)
	w.answer(w.harness, built, map[string]any{"title": "Slow", "markdown": "Slow."})
	again := w.claimBuiltIn(id(w.want(w.ada, "POST", "/runs", map[string]any{"prompt": "And the database?", "dashboard_id": dash}, 202), "request", "id"))
	saved := w.mustTool(again.token, "save_answer", map[string]any{"title": "Slow", "markdown": "Slow."})
	if saved["answer_id"] != again.runID {
		t.Errorf("save_answer answered %v, want answer_id %s", saved, again.runID)
	}
	w.finish(w.harness, again, "succeeded", "")
	grantID, grant := w.oauthToken(w.ada, "Cursor")
	w.want(w.ada, "POST", "/threads", map[string]any{"target": "dashboard:" + dash, "version": 1, "body": "@[Cursor](mcp:" + grantID + ") check the payment errors"}, 201)
	record("an external run session", w.claimAs(grant, "").token)

	slices.Sort(union)
	union = slices.Compact(union)

	path := filepath.Join("testdata", toolNamesFile)
	if *updateGoldens {
		if err := os.WriteFile(path, []byte(strings.Join(union, "\n")+"\n"), 0o600); err != nil {
			t.Fatal(err)
		}
		return
	}
	raw, err := os.ReadFile(filepath.Clean(path))
	if err != nil {
		t.Fatalf("%v (run with -update to write it)", err)
	}
	recorded := strings.Fields(string(raw))
	for _, name := range recorded {
		if !slices.Contains(union, name) {
			t.Errorf("the recorded tool %s is listed for no credential any more", name)
		}
	}
	for _, name := range union {
		if !slices.Contains(recorded, name) {
			t.Errorf("the tool %s is listed for a credential and not recorded; run with -update to add it", name)
		}
	}
}
