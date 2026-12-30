package revisions

import (
	"context"
	"maps"
	"net/http"
	"testing"

	"github.com/jackc/pgx/v5/pgtype"

	"github.com/observebase/observebase/internal/auth"
)

func withSources(types map[string]string) Option {
	return WithSourceTypes(func(context.Context, auth.Principal) map[string]string { return types })
}

func TestAMessageLeftToObserverStartsAsASearchOnlyWhenItIsPlainlyALookup(t *testing.T) {
	t.Parallel()
	w := newWorld(t, withSources(map[string]string{"loki": "loki", "prom": "prometheus"}))
	ada := w.user("Ada", auth.RoleEditor)
	dashboard := w.dashboard("Shop", pgtype.UUID{}).String()
	observation := w.observation(pgtype.UUID{}, ada).String()
	const lookup = "show me the error lines from checkout"
	for name, tc := range map[string]struct {
		body map[string]any
		want string
	}{
		"a lookup from Home":                {map[string]any{"prompt": lookup, "kind": KindAuto}, KindSearch},
		"a lookup about a dashboard":        {map[string]any{"prompt": lookup, "kind": KindAuto, "dashboard_id": dashboard}, KindSearch},
		"a lookup about an observation":     {map[string]any{"prompt": lookup, "kind": KindAuto, "observation_id": observation}, KindSearch},
		"a refinement on Home":              {map[string]any{"prompt": "only the errors", "kind": KindAuto}, KindSearch},
		"a refinement about a dashboard":    {map[string]any{"prompt": "only the errors", "kind": KindAuto, "dashboard_id": dashboard}, KindAsk},
		"a why question":                    {map[string]any{"prompt": "why did errors rise at 10?", "kind": KindAuto}, KindBuild},
		"a build":                           {map[string]any{"prompt": "build a dashboard of the error lines from checkout", "kind": KindAuto}, KindBuild},
		"a lookup in a source out of scope": {map[string]any{"prompt": lookup, "kind": KindAuto, "datasource_uids": []string{"prom"}}, KindBuild},
		"traces that no source holds":       {map[string]any{"prompt": "find a trace of checkout", "kind": KindAuto}, KindBuild},
		"a lookup that must build":          {map[string]any{"prompt": lookup, "kind": KindAuto, "build_new": true}, KindBuild},
		"an explicit ask":                   {map[string]any{"prompt": lookup, "kind": KindAsk}, KindBuild},
		"no kind":                           {map[string]any{"prompt": lookup}, KindBuild},
	} {
		body := maps.Clone(tc.body)
		body["new_chat"] = true
		id := w.start(ada, body)["id"].(string)
		row := w.row(id)
		if row.RunKind != tc.want {
			t.Errorf("%s starts as %s, want %s", name, row.RunKind, tc.want)
		}
		w.failWith(id, FailureProviderError)
	}
}

func TestALookupInAThreadOrAQueueIsASearchInItsChat(t *testing.T) {
	t.Parallel()
	w := newWorld(t, withSources(map[string]string{"loki": "loki"}))
	ada := w.user("Ada", auth.RoleEditor)
	first := w.start(ada, map[string]any{"prompt": "What is an SLO?"})
	chat := first["chat_id"].(string)
	w.want(ada, http.MethodPut, "/chats/"+chat+"/queued-turn", map[string]any{"prompt": "error lines from checkout", "kind": KindAuto}, http.StatusOK)
	w.failWith(first["id"].(string), FailureProviderError)
	if n, err := w.svc.StartDueQueuedTurns(t.Context()); err != nil || n != 1 {
		t.Fatalf("started = %d, %v", n, err)
	}
	queued := w.claim(builtin)
	if queued.Row.RunKind != KindSearch || queued.Request.ChatID != chat || len(queued.Request.KindChanges()) != 0 {
		t.Errorf("the queued lookup runs as %s in chat %s", queued.Row.RunKind, queued.Request.ChatID)
	}
	if _, err := w.svc.End(t.Context(), queued.Row, Ending{Failure: FailureProviderError}); err != nil {
		t.Fatal(err)
	}
	w.start(ada, map[string]any{"prompt": "error lines from checkout", "kind": KindAuto, "chat_id": chat, "thread_id": first["id"]})
	threaded := w.claim(builtin)
	if threaded.Row.RunKind != KindSearch || threaded.Row.ThreadID.String() != first["id"] {
		t.Errorf("the lookup in a thread runs as %s in thread %s", threaded.Row.RunKind, threaded.Row.ThreadID)
	}
}

func TestALookupSentToAPickedAgentStaysAQuestion(t *testing.T) {
	t.Parallel()
	w := newWorld(t, withSources(map[string]string{"loki": "loki"}))
	ada := w.user("Ada", auth.RoleEditor)
	prompt, kind := "show me the error lines from checkout", KindAuto
	started, err := w.svc.Start(WithPickedAgent(t.Context(), mustUUID(t, w.customAgent(ada, "Watcher"))), ada, StartRequest{Prompt: &prompt, Kind: &kind})
	if err != nil {
		t.Fatal(err)
	}
	if started.RunKind == KindSearch {
		t.Error("a question to a custom agent started as a search")
	}
}
