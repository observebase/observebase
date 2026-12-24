package contract

import (
	"strings"
	"testing"
	"time"

	"github.com/observebase/observebase/internal/db/dbtest"
)

type scene struct {
	*stack
	ada, bea, cy, dee user
	folder            string
}

func bootScene(t *testing.T) *scene { return bootSceneIn(t, agentOn) }

func bootSceneIn(t *testing.T, mode agentMode) *scene {
	t.Helper()
	s := bootIn(t, dbtest.New(t), mode)
	w := &scene{stack: s, ada: s.member("Ada", "editor"), bea: s.member("Bea", "editor"), cy: s.member("Cy", "admin"), dee: s.member("Dee", "commenter")}
	w.folder = id(s.want(w.ada, "POST", "/folders", map[string]any{"title": "Payments"}, 201), "id")
	return w
}

func (w *scene) dashboard(p user, title string) string {
	w.t.Helper()
	return id(w.want(p, "POST", "/dashboards", map[string]any{"spec": textDashboard(title), "summary": "Create " + title, "folder_id": w.folder}, 201), "dashboard", "id")
}

func (w *scene) observation(p user, title string) string {
	w.t.Helper()
	return id(w.want(p, "POST", "/observations", map[string]any{"title": title, "folder_id": w.folder}, 201), "observation", "id")
}

func (w *scene) openThread(p user, target, body, to string) reply {
	w.t.Helper()
	req := map[string]any{"target": target, "body": body}
	if strings.HasPrefix(target, "dashboard:") {
		req["version"] = 1
	}
	if to != "" {
		req["to"] = to
	}
	return w.as(p, "POST", "/threads", req)
}

func (w *scene) replyTo(p user, thread, body, to string) reply {
	w.t.Helper()
	req := map[string]any{"body": body}
	if to != "" {
		req["to"] = to
	}
	return w.as(p, "POST", "/threads/"+thread+"/messages", req)
}

func (w *scene) dashboardThreads(p user, dashboard string) map[string]any {
	w.t.Helper()
	return w.want(p, "GET", "/threads?target=dashboard:"+dashboard, nil, 200)
}

func pathOf(m map[string]any, path ...string) any {
	var cur any = m
	for _, k := range path {
		next, ok := cur.(map[string]any)
		if !ok {
			return nil
		}
		cur = next[k]
	}
	return cur
}

func itemsOf(m map[string]any, key string) []map[string]any {
	raw, _ := m[key].([]any)
	out := make([]map[string]any, 0, len(raw))
	for _, v := range raw {
		if item, ok := v.(map[string]any); ok {
			out = append(out, item)
		}
	}
	return out
}

func waitFor(t *testing.T, what string, within time.Duration, ready func() bool) {
	t.Helper()
	deadline := time.Now().Add(within)
	for !ready() {
		if time.Now().After(deadline) {
			t.Fatalf("%s did not happen within %s", what, within)
		}
		time.Sleep(100 * time.Millisecond)
	}
}
