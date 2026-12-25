package proposals_test

import (
	"net/http"
	"strings"
	"testing"

	"github.com/observebase/observebase/internal/knowledge"
	"github.com/observebase/observebase/internal/proposals"
)

const lessonBody = `{"kind":"lesson","title":"Pool is full","body":"Raise the limit.","services":["checkout"],"summary":"It came back twice"}`

func (e *env) sendSuggestion(t *testing.T, as, body string) proposals.KnowledgeJSON {
	t.Helper()
	rec := e.api.do(t, as, http.MethodPost, "/api/v1/knowledge/proposals", body)
	wantStatus(t, rec, http.StatusCreated)
	return decode[proposals.KnowledgeJSON](t, rec)
}

func TestTheRoutesCarryASuggestionToItsEntry(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	p := e.sendSuggestion(t, "commenter", lessonBody)
	if p.Kind != "knowledge" || p.KnowledgeID != nil || p.BaseVersion != nil || p.Awaits != "editors" || p.Entry.Body != "Raise the limit." || strings.Join(p.AllowedActions, ",") != "update,discard" {
		t.Fatalf("suggested = %+v", p)
	}
	merge := "/api/v1/proposals/" + p.ID + "/merge"
	wantError(t, e.api.do(t, "commenter", http.MethodPost, merge, `{"revision":1}`), http.StatusForbidden, "forbidden_role", "")
	wantError(t, e.api.do(t, "editor", http.MethodPost, merge, `{"revision":1}`, "X-Mode", "propose"), http.StatusForbidden, "propose_mode", "")
	rec := e.api.do(t, "editor", http.MethodPost, merge, `{"revision":1}`)
	wantStatus(t, rec, http.StatusOK)
	merged := decode[proposals.KnowledgeJSON](t, rec)
	if merged.State != "merged" || merged.KnowledgeID == nil || rec.Header().Get("Location") != "/api/v1/knowledge/"+*merged.KnowledgeID {
		t.Fatalf("merged = %+v at %q", merged, rec.Header().Get("Location"))
	}
	wantError(t, e.api.do(t, "editor", http.MethodPost, merge, `{"revision":1}`), http.StatusConflict, "invalid_transition", "")
	for query, want := range map[string]int{"": 0, "?state=all": 1, "?state=merged&knowledge_id=" + *merged.KnowledgeID: 1} {
		list := decode[struct {
			Proposals []proposals.KnowledgeSummaryJSON
		}](t, e.api.do(t, "viewer", http.MethodGet, "/api/v1/knowledge/proposals"+query, ""))
		if len(list.Proposals) != want {
			t.Errorf("%q lists %+v", query, list.Proposals)
		}
	}
}

func TestTheRoutesNameTheFieldsThatConflict(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	entries := knowledge.New(e.db.DB, e.access)
	entry := e.mergeKnowledge(t, e.suggest(t, e.commenter, newLesson)).KnowledgeID
	change := `{"knowledge_id":"` + entry + `","version":1,"body":"Theirs"}`
	p := e.sendSuggestion(t, "commenter", change)
	if _, err := entries.Update(ctxAs(t, e.editor), e.editor, e.uuid(t, `SELECT $1::uuid`, entry), 1, knowledge.Fields{Body: ptr("Ours")}); err != nil {
		t.Fatal(err)
	}
	wantError(t, e.api.do(t, "commenter", http.MethodPost, "/api/v1/knowledge/proposals", change), http.StatusConflict, "knowledge_changed", "")
	shown := decode[proposals.KnowledgeJSON](t, e.api.do(t, "viewer", http.MethodGet, "/api/v1/proposals/"+p.ID, ""))
	if strings.Join(shown.Conflicts, ",") != "body" || shown.Current == nil || shown.Current.Body != "Ours" {
		t.Fatalf("shown = %+v", shown)
	}
	merge := "/api/v1/proposals/" + p.ID + "/merge"
	refused := e.api.do(t, "editor", http.MethodPost, merge, `{"revision":1}`)
	wantError(t, refused, http.StatusConflict, "version_conflict", "")
	if !strings.Contains(refused.Body.String(), `"fields":["body"]`) {
		t.Errorf("the conflict names %s", refused.Body)
	}
	wantError(t, e.api.do(t, "editor", http.MethodPost, merge, `{"revision":1,"choices":[{"kind":"panel","id":"body","take":"ours"}]}`), http.StatusBadRequest, "invalid_request", "")
	wantStatus(t, e.api.do(t, "editor", http.MethodPost, merge, `{"revision":1,"choices":[{"kind":"field","id":"body","take":"theirs"}]}`), http.StatusOK)
}

func TestASuggestionIsDiscardedWithAReason(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	p := e.sendSuggestion(t, "commenter", lessonBody)
	wantError(t, e.api.do(t, "viewer", http.MethodPost, "/api/v1/proposals/"+p.ID+"/discard", ""), http.StatusForbidden, "forbidden_role", "")
	rec := e.api.do(t, "editor", http.MethodPost, "/api/v1/proposals/"+p.ID+"/discard", `{"reason":"We know this"}`)
	wantStatus(t, rec, http.StatusOK)
	if got := decode[proposals.KnowledgeJSON](t, rec); got.State != "discarded" || got.CloseReason == nil || *got.CloseReason != "We know this" {
		t.Errorf("discarded = %+v", got)
	}
}

func TestAHiddenSuggestionAnswersLikeAnUnknownOne(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	p := e.sendSuggestion(t, "commenter", lessonBody)
	e.db.Exec(t, `INSERT INTO folder_permissions (workspace_id, folder_id, group_name, level) SELECT workspace_id, id, 'sre', 'view' FROM folders WHERE general`)
	for _, id := range []string{p.ID, "0190a5c0-0000-7000-8000-00000000abcd"} {
		path := "/api/v1/proposals/" + id
		wantError(t, e.api.do(t, "editor", http.MethodGet, path, ""), http.StatusNotFound, "not_found", "proposal not found")
		wantError(t, e.api.do(t, "editor", http.MethodPost, path+"/merge", `{"revision":1}`), http.StatusNotFound, "not_found", "proposal not found")
		wantError(t, e.api.do(t, "editor", http.MethodPost, path+"/discard", `{"reason":"`+strings.Repeat("a", 501)+`"}`), http.StatusNotFound, "not_found", "proposal not found")
	}
	if rec := e.api.do(t, "editor", http.MethodGet, "/api/v1/knowledge/proposals?state=all", ""); strings.Contains(rec.Body.String(), p.ID) {
		t.Errorf("the list shows a hidden suggestion: %s", rec.Body)
	}
}

func TestASuggestionNeedsItsParts(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	const unknown = `"knowledge_id":"0190a5c0-0000-7000-8000-000000000001"`
	for name, c := range map[string]struct {
		as, body string
		status   int
		code     string
	}{
		"viewer":           {"viewer", lessonBody, http.StatusForbidden, "forbidden_role"},
		"no title":         {"commenter", `{"kind":"lesson","body":"B"}`, http.StatusUnprocessableEntity, "invalid_knowledge"},
		"version alone":    {"commenter", `{"version":1,"kind":"lesson","title":"T","body":"B"}`, http.StatusBadRequest, "invalid_request"},
		"entry no version": {"commenter", `{` + unknown + `,"body":"B"}`, http.StatusBadRequest, "invalid_request"},
		"unknown entry":    {"commenter", `{` + unknown + `,"version":1,"body":"B"}`, http.StatusNotFound, "not_found"},
	} {
		t.Run(name, func(t *testing.T) {
			wantError(t, e.api.do(t, c.as, http.MethodPost, "/api/v1/knowledge/proposals", c.body), c.status, c.code, "")
		})
	}
}
