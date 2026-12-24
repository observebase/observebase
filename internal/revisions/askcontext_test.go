package revisions

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/observebase/observebase/internal/auth"
	"github.com/observebase/observebase/internal/workspace"
)

func contextRefs(t *testing.T, view map[string]any) []map[string]any {
	t.Helper()
	raw, ok := view["context"].([]any)
	if !ok {
		t.Fatalf("a run view always has context, got %v", view["context"])
	}
	out := make([]map[string]any, len(raw))
	for i, ref := range raw {
		out[i] = ref.(map[string]any)
	}
	return out
}

func readableExcept(hidden string) Option {
	return WithDatasourceCheck(func(_ context.Context, _ auth.Principal, uid string) bool { return uid != hidden })
}

type namedMentionables struct{ seen map[string]string }

func (m namedMentionables) User(_ context.Context, _ auth.Principal, user pgtype.UUID, on ContextSubject) (string, bool, error) {
	name, ok := m.seen[user.String()]
	return name, ok && on.Kind == "dashboard", nil
}

func (m namedMentionables) Agent(_ context.Context, _ auth.Principal, id string) (string, bool, error) {
	name, ok := m.seen[id]
	return name, ok, nil
}

func TestARunRecordsItsContextAndTheClaimCarriesIt(t *testing.T) {
	t.Parallel()
	w := newWorld(t, readableExcept("secret"), WithSpecs(specReader{}))
	ada := w.user("Ada", auth.RoleEditor)
	dashboard := w.dashboard("Checkout", pgtype.UUID{})

	view := w.start(ada, map[string]any{"prompt": "Why is checkout slow?", "context": []map[string]any{
		{"kind": "dashboard", "id": dashboard.String()},
		{"kind": "panel", "id": "p1", "parent_id": dashboard.String()},
		{"kind": "service", "id": "cart", "parent_id": "prom"},
		{"kind": "datasource", "id": "prom"},
		{"kind": "time_range", "from": "now-6h", "to": "now"},
		{"kind": "dashboard", "id": dashboard.String()},
	}})
	refs := contextRefs(t, view)
	if len(refs) != 5 {
		t.Fatalf("a repeated reference is merged, got %v", refs)
	}
	if refs[0]["name"] != "Checkout" || refs[1]["name"] != "Log rows" || refs[1]["parent_id"] != dashboard.String() {
		t.Errorf("the dashboard and panel are named from what the server read: %v", refs[:2])
	}
	if refs[2]["id"] != "cart" || refs[2]["parent_id"] != "prom" || refs[4]["from"] != "now-6h" || refs[4]["to"] != "now" {
		t.Errorf("service and time range = %v", refs[2:])
	}

	held := w.claim(builtin)
	if got := held.Request.Context; len(got) != 5 || got[0].Kind != ContextDashboard || got[0].ID != dashboard.String() {
		t.Errorf("the claim carries %v", got)
	}
	if fmt.Sprint(held.Request.DatasourceUIDs) != "[prom]" || fmt.Sprint(held.Request.Services) != "[cart]" {
		t.Errorf("the run reads %v and focuses on %v", held.Request.DatasourceUIDs, held.Request.Services)
	}
	if held.Request.From == nil || held.Request.To == nil {
		t.Errorf("a time range reference sets the window of a run with none: %v %v", held.Request.From, held.Request.To)
	}
}

func TestAQueryReferenceCarriesItsTextLanguageSourceAndWindowToTheClaim(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	ada := w.user("Ada", auth.RoleEditor)
	query := "  {app=\"payment\"} |= \"timeout\"  "

	view := w.start(ada, map[string]any{"prompt": "Why these lines?", "context": []map[string]any{
		{"kind": "query", "parent_id": "loki", "language": "logql", "query": query, "from": "now-1h", "to": "now"},
		{"kind": "datasource", "id": "loki"},
	}})
	refs := contextRefs(t, view)
	if len(refs) != 2 {
		t.Fatalf("the run records %v", refs)
	}
	got := refs[0]
	if got["kind"] != "query" || got["parent_id"] != "loki" || got["language"] != "logql" || got["query"] != strings.TrimSpace(query) || got["from"] != "now-1h" || got["to"] != "now" || got["id"] != nil {
		t.Errorf("the query reference = %v", got)
	}
	if refs[1]["language"] != nil || refs[1]["query"] != nil {
		t.Errorf("a reference of another kind has no query fields: %v", refs[1])
	}
	held := w.claim(builtin)
	if c := held.Request.Context; len(c) != 2 || c[0].Kind != ContextQuery || c[0].Query != strings.TrimSpace(query) || c[0].Language != "logql" || c[0].ParentID != "loki" {
		t.Errorf("the claim carries %v", held.Request.Context)
	}

	two := w.want(ada, http.MethodPost, "/runs", map[string]any{"prompt": "x", "context": []map[string]any{
		{"kind": "query", "parent_id": "loki", "query": "a"},
		{"kind": "query", "parent_id": "loki", "query": "b"},
	}}, http.StatusBadRequest)
	if message, _ := two["error"].(string); !strings.Contains(message, "one query") {
		t.Errorf("two queries = %v", two)
	}
	bare := w.start(ada, map[string]any{"prompt": "x", "context": []map[string]any{{"kind": "query", "parent_id": "loki", "query": "up"}}})
	if only := contextRefs(t, bare); len(only) != 1 || only[0]["language"] != nil || only[0]["from"] != nil {
		t.Errorf("a query with no language and no window = %v", only)
	}
}

func TestAQueryLanguageMustFitTheTypeOfItsDatasource(t *testing.T) {
	t.Parallel()
	types := map[string]string{"loki": "loki", "prom": "prometheus", "es": "elasticsearch", "tempo": "tempo"}
	w := newWorld(t, WithDatasourceTypes(func(_ context.Context, _ auth.Principal, uid string) (string, bool) {
		kind, ok := types[uid]
		return kind, ok
	}))
	asks := 0
	ask := func(uid, language string) (int, map[string]any) {
		asks++
		return w.do(w.user(fmt.Sprintf("asker %d", asks), auth.RoleEditor), http.MethodPost, "/runs", map[string]any{"prompt": "x", "context": []map[string]any{
			{"kind": "query", "parent_id": uid, "language": language, "query": "up"},
		}})
	}

	for _, ok := range [][2]string{{"loki", "logql"}, {"prom", "promql"}, {"es", "kql"}, {"es", "lucene"}, {"tempo", "traceql"}, {"loki", ""}, {"other", "logql"}} {
		if code, body := ask(ok[0], ok[1]); code != http.StatusAccepted {
			t.Errorf("%s with %q = %d %v", ok[0], ok[1], code, body)
		}
	}
	for _, bad := range [][2]string{{"loki", "promql"}, {"prom", "logql"}, {"es", "traceql"}, {"tempo", "kql"}} {
		code, body := ask(bad[0], bad[1])
		message, _ := body["error"].(string)
		if code != http.StatusBadRequest || !strings.Contains(message, "does not fit "+bad[0]) {
			t.Errorf("%s with %q = %d %v", bad[0], bad[1], code, body)
		}
	}
}

func TestAReferenceTheRequesterCannotReadIsLeftOutTheSameWayWhateverTheReason(t *testing.T) {
	t.Parallel()
	w := newWorld(t, readableExcept("secret"), WithSpecs(specReader{}))
	ada, root := w.user("Ada", auth.RoleEditor), w.superuser("Root")
	hidden := w.dashboard("Payroll", w.restrictedFolder(root))
	visible := w.dashboard("Checkout", pgtype.UUID{})
	nothing := "00000000-0000-0000-0000-000000000000"

	for name, ref := range map[string]map[string]any{
		"datasource":    {"kind": "datasource", "id": "secret"},
		"service":       {"kind": "service", "id": "cart", "parent_id": "secret"},
		"hidden board":  {"kind": "dashboard", "id": hidden.String()},
		"missing board": {"kind": "dashboard", "id": nothing},
		"hidden panel":  {"kind": "panel", "id": "p1", "parent_id": hidden.String()},
		"stale panel":   {"kind": "panel", "id": "gone", "parent_id": visible.String()},
		"observation":   {"kind": "observation", "id": nothing},
		"saved search":  {"kind": "saved_search", "id": nothing},
		"query":         {"kind": "query", "parent_id": "secret", "query": "{app=\"cart\"}"},
	} {
		view := w.start(w.user("asker "+name, auth.RoleEditor), map[string]any{"prompt": "x", "context": []map[string]any{ref, {"kind": "service", "id": "cart"}}})
		if got := contextRefs(t, view); len(got) != 1 || got[0]["id"] != "cart" {
			t.Errorf("%s: the run records %v", name, got)
		}
		if view["context_dropped"] != float64(1) {
			t.Errorf("%s: context_dropped = %v", name, view["context_dropped"])
		}
	}

	for name, ref := range map[string]map[string]any{
		"unknown kind":    {"kind": "team", "id": "x"},
		"panel no board":  {"kind": "panel", "id": "p1"},
		"bad window":      {"kind": "time_range", "from": "now", "to": "now-1h"},
		"board not uuid":  {"kind": "dashboard", "id": "checkout"},
		"service no name": {"kind": "service", "id": ""},
		"query no text":   {"kind": "query", "parent_id": "prom", "query": "  "},
		"query no source": {"kind": "query", "query": "up"},
		"query language":  {"kind": "query", "parent_id": "prom", "query": "up", "language": "cobol"},
		"query too long":  {"kind": "query", "parent_id": "prom", "query": strings.Repeat("x", MaxContextQueryLength+1)},
		"query one end":   {"kind": "query", "parent_id": "prom", "query": "up", "from": "now-1h"},
	} {
		got := w.want(ada, http.MethodPost, "/runs", map[string]any{"prompt": "x", "context": []map[string]any{ref}}, http.StatusBadRequest)
		if message, _ := got["error"].(string); got["code"] != "invalid_request" || !strings.HasPrefix(message, "context") {
			t.Errorf("%s = %v", name, got)
		}
	}

	only := w.start(w.user("only", auth.RoleEditor), map[string]any{"prompt": "x", "context": []map[string]any{{"kind": "dashboard", "id": hidden.String()}}})
	if len(contextRefs(t, only)) != 0 || only["context_dropped"] != float64(1) {
		t.Errorf("a hidden dashboard alone leaves a run with no references: %v", only)
	}
	if view := w.start(w.user("plain", auth.RoleEditor), map[string]any{"prompt": "x"}); view["context_dropped"] != nil {
		t.Errorf("a run with nothing left out reports %v", view["context_dropped"])
	}
}

func TestContextTakesOneTimeRangeAndAtMostTwentyReferences(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	ada := w.user("Ada", auth.RoleEditor)

	two := []map[string]any{{"kind": "time_range", "from": "now-1h", "to": "now"}, {"kind": "time_range", "from": "now-6h", "to": "now"}}
	if got := w.want(ada, http.MethodPost, "/runs", map[string]any{"prompt": "x", "context": two}, http.StatusBadRequest); got["error"] != "context takes one time_range" {
		t.Errorf("two windows = %v", got)
	}
	var many []map[string]any
	for i := range MaxContextRefs + 1 {
		many = append(many, map[string]any{"kind": "service", "id": fmt.Sprintf("svc-%d", i)})
	}
	if got := w.want(ada, http.MethodPost, "/runs", map[string]any{"prompt": "x", "context": many}, http.StatusBadRequest); got["code"] != "invalid_request" {
		t.Errorf("too many = %v", got)
	}
	if view := w.start(ada, map[string]any{"prompt": "x"}); len(contextRefs(t, view)) != 0 {
		t.Errorf("a run with no context shows %v", view["context"])
	}
}

func TestARetryAndARerunKeepTheContext(t *testing.T) {
	t.Parallel()
	w := newWorld(t, readableExcept("secret"))
	ada := w.user("Ada", auth.RoleEditor)
	id := w.start(ada, map[string]any{"prompt": "Why is checkout slow?", "context": []map[string]any{
		{"kind": "service", "id": "cart"}, {"kind": "datasource", "id": "prom"},
	}})["id"].(string)
	w.failWith(id, FailureProviderError)

	retried := w.want(ada, http.MethodPost, "/runs/"+id+"/retry", nil, http.StatusAccepted)["request"].(map[string]any)
	if got := contextRefs(t, retried); len(got) != 2 || got[0]["id"] != "cart" || got[1]["id"] != "prom" {
		t.Errorf("a retry records %v", got)
	}
	w.failWith(retried["id"].(string), FailureProviderError)

	rerun := w.want(ada, http.MethodPost, "/runs/"+retried["id"].(string)+"/rerun", map[string]any{"time_zone": "UTC"}, http.StatusAccepted)["request"].(map[string]any)
	if got := contextRefs(t, rerun); len(got) != 2 {
		t.Errorf("a rerun records %v", got)
	}
}

func TestAReviseTakesNoWindowFromAContextTimeRange(t *testing.T) {
	t.Parallel()
	w := newWorld(t, WithPanels(panelChecker{"p1": true}))
	ada := w.user("Ada", auth.RoleEditor)
	dashboard := w.dashboard("Checkout", pgtype.UUID{})

	w.start(ada, map[string]any{"prompt": "Add a latency panel", "kind": "revise", "dashboard_id": dashboard.String(), "context": []map[string]any{{"kind": "time_range", "from": "now-6h", "to": "now"}}})
	held := w.claim(builtin)
	if held.Request.From != nil || held.Request.To != nil || len(held.Request.Context) != 1 {
		t.Errorf("a revise claims window %v %v and context %v", held.Request.From, held.Request.To, held.Request.Context)
	}
}

func TestAQueuedTurnKeepsItsContextAndLeavesOutAnUnreadableOne(t *testing.T) {
	t.Parallel()
	w := newWorld(t, readableExcept("secret"))
	ada := w.user("Ada", auth.RoleEditor)
	chat := w.start(ada, map[string]any{"prompt": "Why is checkout slow?"})["chat_id"].(string)
	path := "/chats/" + chat + "/queued-turn"

	kept := map[string]any{"prompt": "Then compare", "context": []map[string]any{{"kind": "datasource", "id": "secret"}, {"kind": "service", "id": "cart"}}}
	put := w.want(ada, http.MethodPut, path, kept, http.StatusOK)
	queued := put["queued_turn"].(map[string]any)
	if got := contextRefs(t, queued); len(got) != 1 || got[0]["id"] != "cart" || put["context_dropped"] != float64(1) {
		t.Errorf("the queued turn shows %v and drops %v", got, put["context_dropped"])
	}
	held := w.claim(builtin)
	if _, err := w.svc.End(t.Context(), held.Row, Ending{Failure: FailureProviderError}); err != nil {
		t.Fatal(err)
	}

	ws := workspace.Workspace{ID: uuid.MustParse(workspace.DefaultID)}
	if n, err := w.svc.StartDueQueuedTurns(workspace.With(t.Context(), ws)); err != nil || n != 1 {
		t.Fatalf("started = %d, %v", n, err)
	}
	next := w.claim(builtin)
	if got := next.Request.Context; len(got) != 1 || got[0].Kind != ContextService || got[0].ID != "cart" {
		t.Errorf("the started turn carries %v", got)
	}
}

func TestAUserOrAnAgentIsReferencedOnlyWhenTheRequesterMaySeeThem(t *testing.T) {
	t.Parallel()
	seen, unseen := uuid.NewString(), uuid.NewString()
	w := newWorld(t, WithMentionables(namedMentionables{seen: map[string]string{seen: "Ann", "observer": "Observer"}}))
	ada := w.user("Ada", auth.RoleEditor)
	dashboard := w.dashboard("Checkout", pgtype.UUID{})

	view := w.start(ada, map[string]any{"prompt": "Ask Ann", "dashboard_id": dashboard.String(), "context": []map[string]any{
		{"kind": "user", "id": seen}, {"kind": "agent", "id": "observer"},
	}})
	refs := contextRefs(t, view)
	if len(refs) != 2 || refs[0]["kind"] != "user" || refs[0]["name"] != "Ann" || refs[1]["name"] != "Observer" {
		t.Errorf("the run records %v", refs)
	}

	for name, body := range map[string]map[string]any{
		"unseen user":    {"prompt": "x", "dashboard_id": dashboard.String(), "context": []map[string]any{{"kind": "user", "id": unseen}}},
		"user no target": {"prompt": "x", "context": []map[string]any{{"kind": "user", "id": seen}}},
		"unknown agent":  {"prompt": "x", "dashboard_id": dashboard.String(), "context": []map[string]any{{"kind": "agent", "id": unseen}}},
	} {
		got := w.start(w.user("asker "+name, auth.RoleEditor), body)
		if len(contextRefs(t, got)) != 0 || got["context_dropped"] != float64(1) {
			t.Errorf("%s: the run records %v and drops %v", name, got["context"], got["context_dropped"])
		}
	}

	body := map[string]any{"prompt": "x", "dashboard_id": dashboard.String(), "context": []map[string]any{{"kind": "user", "id": "ann"}}}
	got := w.want(ada, http.MethodPost, "/runs", body, http.StatusBadRequest)
	if message, _ := got["error"].(string); got["code"] != "invalid_request" || !strings.HasPrefix(message, "context") {
		t.Errorf("a user id that is no uuid = %v", got)
	}
}

func TestARelativeTimeRangeIsResolvedOnceWhenTheRunIsAccepted(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	ada := w.user("Ada", auth.RoleEditor)

	view := w.start(ada, map[string]any{"prompt": "Why is checkout slow?", "context": []map[string]any{{"kind": "time_range", "from": "now-6h", "to": "now"}}})
	row := w.row(view["id"].(string))
	if !row.Input.ContextFrom.Valid || !row.Input.ContextTo.Valid || row.Input.ContextTo.Time.Sub(row.Input.ContextFrom.Time) != 6*time.Hour {
		t.Fatalf("the accepted run stores window %v to %v", row.Input.ContextFrom, row.Input.ContextTo)
	}
	if view["from"] == nil || view["to"] == nil {
		t.Errorf("the run view shows the resolved window: %v %v", view["from"], view["to"])
	}
	held := w.claim(builtin)
	if held.Request.From == nil || !held.Request.From.Equal(row.Input.ContextFrom.Time) || !held.Request.To.Equal(row.Input.ContextTo.Time) {
		t.Errorf("the claim reads the stored window %v %v, not a new now", held.Request.From, held.Request.To)
	}
}

func TestATimeRangeEndingAfterTheRunsAsOfIsRefused(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	ada := w.user("Ada", auth.RoleEditor)
	asOf := time.Now().Add(-48 * time.Hour)
	ctx := WithAsOf(t.Context(), asOf)

	later := []ContextRef{{Kind: ContextTimeRange, From: asOf.Add(-time.Hour).Format(time.RFC3339), To: asOf.Add(time.Hour).Format(time.RFC3339)}}
	if _, _, err := w.svc.CheckContext(ctx, ada, later); !errors.Is(err, errWindowAfterAsOf) && (err == nil || !strings.Contains(err.Error(), errWindowAfterAsOf.Error())) {
		t.Errorf("a window ending after as_of = %v", err)
	}
	if refs, _, err := w.svc.CheckContext(ctx, ada, []ContextRef{{Kind: ContextTimeRange, From: "now-6h", To: "now"}}); err != nil || len(refs) != 1 {
		t.Errorf("now under a pinned as_of is the as_of: %v, %v", refs, err)
	}
	before := []ContextRef{{Kind: ContextTimeRange, From: asOf.Add(-6 * time.Hour).Format(time.RFC3339), To: asOf.Add(-time.Hour).Format(time.RFC3339)}}
	if refs, _, err := w.svc.CheckContext(ctx, ada, before); err != nil || len(refs) != 1 {
		t.Errorf("a window ending before as_of = %v, %v", refs, err)
	}
}

func TestAQueuedTurnKeepsAUserNamedInTheChatsDashboard(t *testing.T) {
	t.Parallel()
	seen := uuid.NewString()
	w := newWorld(t, WithMentionables(namedMentionables{seen: map[string]string{seen: "Ann"}}))
	ada := w.user("Ada", auth.RoleEditor)
	dashboard := w.dashboard("Checkout", pgtype.UUID{})
	chat := w.start(ada, map[string]any{"prompt": "Why is checkout slow?", "dashboard_id": dashboard.String()})["chat_id"].(string)

	turn := map[string]any{"prompt": "Then ask Ann", "context": []map[string]any{{"kind": "user", "id": seen}}}
	put := w.want(ada, http.MethodPut, "/chats/"+chat+"/queued-turn", turn, http.StatusOK)
	if got := contextRefs(t, put["queued_turn"].(map[string]any)); len(got) != 1 || got[0]["name"] != "Ann" || put["context_dropped"] != nil {
		t.Errorf("the queued turn of a dashboard chat shows %v and drops %v", got, put["context_dropped"])
	}
}

type readability struct{ hidden atomic.Value }

func (r *readability) option() Option {
	return WithDatasourceCheck(func(_ context.Context, _ auth.Principal, uid string) bool { return uid != r.hidden.Load() })
}

func TestARetryDropsWhatTheRequesterCanNoLongerRead(t *testing.T) {
	t.Parallel()
	access := &readability{}
	access.hidden.Store("")
	w := newWorld(t, access.option())
	ada := w.user("Ada", auth.RoleEditor)
	id := w.start(ada, map[string]any{"prompt": "Why is checkout slow?", "context": []map[string]any{
		{"kind": "service", "id": "cart"}, {"kind": "datasource", "id": "prom"},
	}})["id"].(string)
	w.failWith(id, FailureProviderError)

	access.hidden.Store("prom")
	retried := w.want(ada, http.MethodPost, "/runs/"+id+"/retry", nil, http.StatusAccepted)["request"].(map[string]any)
	if got := contextRefs(t, retried); len(got) != 1 || got[0]["id"] != "cart" {
		t.Errorf("a retry after the datasource became unreadable records %v", got)
	}
}
