package knowledge_test

import (
	"encoding/json"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"

	"github.com/observebase/observebase/internal/auth"
	"github.com/observebase/observebase/internal/knowledge"
	"github.com/observebase/observebase/internal/objects"
)

type answer struct {
	ID         string   `json:"id"`
	Code       string   `json:"code"`
	Version    int      `json:"version"`
	ApprovedBy string   `json:"approved_by"`
	Knowledge  []answer `json:"knowledge"`
	NextCursor string   `json:"next_cursor"`
}

func (w *world) send(t *testing.T, by auth.Principal, method, path, body string) (int, answer) {
	t.Helper()
	gin.SetMode(gin.TestMode)
	engine := gin.New()
	engine.Use(func(c *gin.Context) {
		c.Request = c.Request.WithContext(auth.WithPrincipal(c.Request.Context(), by))
	})
	knowledge.NewHandler(w.svc, slog.New(slog.DiscardHandler)).Register(auth.NewRoutes(engine.Group("/api/v1")))
	rec := httptest.NewRecorder()
	engine.ServeHTTP(rec, httptest.NewRequestWithContext(t.Context(), method, "/api/v1/knowledge"+path, strings.NewReader(body)))
	var out answer
	if rec.Body.Len() > 0 {
		if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
			t.Fatalf("%s %s gave %q: %v", method, path, rec.Body, err)
		}
	}
	return rec.Code, out
}

func TestTheRoutesAddListChangeAndDeleteAnEntry(t *testing.T) {
	w := newWorld(t)
	status, first := w.send(t, w.editor, http.MethodPost, "", `{"kind":"lesson","title":"Cache stampede","body":"Warm it."}`)
	if status != http.StatusCreated || first.Version != 1 || first.ApprovedBy != "Eda" {
		t.Fatalf("add gave %d %+v", status, first)
	}
	w.add(t, "Pool is full", "checkout")
	status, page := w.send(t, w.viewer, http.MethodGet, "?limit=1", "")
	if status != http.StatusOK || len(page.Knowledge) != 1 || page.NextCursor == "" {
		t.Fatalf("list gave %d %+v", status, page)
	}
	if _, next := w.send(t, w.viewer, http.MethodGet, "?limit=1&cursor="+page.NextCursor, ""); len(next.Knowledge) != 1 || next.Knowledge[0].ID != first.ID || next.NextCursor != "" {
		t.Errorf("the next page is %+v", next)
	}
	path := "/" + first.ID
	if status, changed := w.send(t, w.editor, http.MethodPatch, path, `{"version":1,"title":"Cache is cold"}`); status != http.StatusOK || changed.Version != 2 {
		t.Errorf("change gave %d %+v", status, changed)
	}
	if status, _ := w.send(t, w.editor, http.MethodDelete, path, ""); status != http.StatusNoContent {
		t.Errorf("delete gave %d", status)
	}
	if status, gone := w.send(t, w.editor, http.MethodGet, path, ""); status != http.StatusNotFound || gone.Code != "not_found" {
		t.Errorf("a deleted entry gave %d %+v", status, gone)
	}
}

func TestTheRoutesSayWhyTheyRefuse(t *testing.T) {
	w := newWorld(t)
	path := "/" + w.add(t, "Pool is full").ID
	agent := auth.Principal{Kind: auth.KindServiceAccount, ID: w.editor.ID, Name: "Bot", Role: auth.RoleEditor}
	for name, c := range map[string]struct {
		by                 auth.Principal
		method, path, body string
		status             int
		code               string
	}{
		"unknown kind":  {w.viewer, http.MethodGet, "?kind=note", "", http.StatusBadRequest, "invalid_request"},
		"bad cursor":    {w.viewer, http.MethodGet, "?cursor=x", "", http.StatusBadRequest, "invalid_request"},
		"long words":    {w.viewer, http.MethodGet, "?q=" + strings.Repeat("a", 201), "", http.StatusBadRequest, "invalid_request"},
		"no version":    {w.editor, http.MethodPatch, path, `{"title":"x"}`, http.StatusBadRequest, "invalid_request"},
		"old version":   {w.editor, http.MethodPatch, path, `{"version":7,"title":"x"}`, http.StatusConflict, "knowledge_changed"},
		"no text":       {w.editor, http.MethodPost, "", `{"kind":"lesson","title":"x","body":""}`, http.StatusUnprocessableEntity, "invalid_knowledge"},
		"viewer adds":   {w.viewer, http.MethodPost, "", `{"kind":"lesson","title":"x","body":"y"}`, http.StatusForbidden, "forbidden_role"},
		"agent adds":    {agent, http.MethodPost, "", `{"kind":"lesson","title":"x","body":"y"}`, http.StatusForbidden, "user_session_required"},
		"unknown entry": {w.editor, http.MethodDelete, "/0190a5c0-0000-7000-8000-000000000001", "", http.StatusNotFound, "not_found"},
	} {
		if status, got := w.send(t, c.by, c.method, c.path, c.body); status != c.status || got.Code != c.code {
			t.Errorf("%s gave %d %q", name, status, got.Code)
		}
	}
}

func TestAnEntryHasACard(t *testing.T) {
	w := newWorld(t)
	entry := w.add(t, "Pool is full", "checkout")
	kinds := objects.New(w.svc.Objects()...)
	ref := objects.Ref{Kind: "knowledge", ID: entry.ID}
	card, err := kinds.Card(t.Context(), w.viewer, ref, 2000)
	if err != nil || card.Text != "Runbook about checkout, version 1.\nRestart the pool." || len(card.Links) != 1 {
		t.Errorf("card = %+v, %v", card, err)
	}
	if state, err := kinds.State(t.Context(), w.viewer, ref); err != nil || state.State != "saved" {
		t.Errorf("state = %+v, %v", state, err)
	}
}
