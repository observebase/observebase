package revisions

import (
	"net/http"
	"testing"

	"github.com/jackc/pgx/v5/pgtype"

	"github.com/observebase/observebase/internal/auth"
)

const savedCard = `{"signal":"logs","datasource_uid":"loki","language":"logql","query":"{app=\"shop\"}","from":"2026-12-12T09:00:00Z","to":"2026-12-12T10:00:00Z","summary":"3 lines","snapshot":{"histogram":[],"patterns":[],"lines":[]}}`

func TestASearchRunSucceedsWithItsCardsAndNoAnswer(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	ada := w.user("Ada", auth.RoleEditor)
	id := w.start(ada, map[string]any{"prompt": "show me the timeout lines", "kind": "search"})["id"].(string)
	held := w.claim(builtin)
	if held.Request.ID != id || held.Row.RunKind != KindSearch || !RequestOf(held.Row).Search {
		t.Fatalf("claimed %s of kind %s, want the search %s", held.Request.ID, held.Row.RunKind, id)
	}
	w.d.Exec(t, `INSERT INTO run_outputs (workspace_id, run_id, seq, kind, body) VALUES ('00000000-0000-0000-0000-000000000001', $1, 1, 'result', $2::jsonb)`, held.Row.ID, savedCard)
	ended, err := w.svc.End(t.Context(), held.Row, Ending{})
	if err != nil || ended.State != "succeeded" {
		t.Fatalf("a search with a card ended %s, %v", ended.State, err)
	}
	view := w.get(ada, id)
	cards, _ := view["results"].([]any)
	if len(cards) != 1 || view["finding"] != nil {
		t.Errorf("view = results %v, finding %v", view["results"], view["finding"])
	}
}

func TestASearchRunWithoutACardFails(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	ada := w.user("Ada", auth.RoleEditor)
	w.start(ada, map[string]any{"prompt": "show me the timeout lines", "kind": "search"})
	held := w.claim(builtin)
	ended, err := w.svc.End(t.Context(), held.Row, Ending{})
	if err != nil || ended.State != "failed" || ended.FailureCode.String != string(FailureNoFinding) {
		t.Errorf("a search without a card ended %s %s, %v", ended.State, ended.FailureCode.String, err)
	}
}

func TestAFailedSearchTriedAgainIsStillASearch(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	ada := w.user("Ada", auth.RoleEditor)
	id := w.start(ada, map[string]any{"prompt": "show me the timeout lines", "kind": "search"})["id"].(string)
	held := w.claim(builtin)
	if _, err := w.svc.End(t.Context(), held.Row, Ending{}); err != nil {
		t.Fatal(err)
	}
	w.want(ada, http.MethodPost, "/runs/"+id+"/retry", nil, http.StatusAccepted)
	again := w.claim(builtin)
	if again.Row.RunKind != KindSearch || again.Row.ChatID != held.Row.ChatID {
		t.Errorf("tried again as %s in chat %s, want a search in chat %s", again.Row.RunKind, again.Row.ChatID, held.Row.ChatID)
	}
}

func TestCardsShowOnlyForARunThatSucceeded(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	ada := w.user("Ada", auth.RoleEditor)
	w.start(ada, map[string]any{"prompt": "why is checkout slow", "kind": "investigate"})
	held := w.claim(builtin)
	for seq := 1; seq <= 3; seq++ {
		w.d.Exec(t, `INSERT INTO run_outputs (workspace_id, run_id, seq, kind, body) VALUES ('00000000-0000-0000-0000-000000000001', $1, $2, 'result', $3::jsonb)`, held.Row.ID, seq, savedCard)
	}
	results, err := w.svc.resultsOf(t.Context(), []pgtype.UUID{held.Row.ID})
	if err != nil {
		t.Fatal(err)
	}
	read := renderReads{results: results}
	for _, tc := range []struct {
		state string
		kind  string
		want  int
	}{
		{"running", KindInvestigate, 0},
		{"failed", KindInvestigate, 0},
		{"canceled", KindSearch, 0},
		{"succeeded", KindInvestigate, 3},
		{"succeeded", KindAsk, 3},
		{"succeeded", KindSearch, 3},
	} {
		row := held.Row
		row.State, row.RunKind = tc.state, tc.kind
		if cards := read.resultCards(row, viewFull); len(cards) != tc.want {
			t.Errorf("a %s %s run shows %d cards, want %d", tc.state, tc.kind, len(cards), tc.want)
		}
	}
}

func TestARunFromHomeWithCardsAndAnAnswerEndsAnsweredWithoutADashboard(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	ada := w.user("Ada", auth.RoleEditor)
	id := w.start(ada, map[string]any{"prompt": "checkout health by service, last hour", "kind": KindAuto})["id"].(string)
	held := w.claim(builtin)
	w.d.Exec(t, `INSERT INTO run_outputs (workspace_id, run_id, seq, kind, body) VALUES ('00000000-0000-0000-0000-000000000001', $1, 1, 'result', $2::jsonb)`, held.Row.ID, savedCard)
	w.finding(held.Row, nil)
	ended, err := w.svc.End(t.Context(), held.Row, Ending{})
	if err != nil || ended.State != "succeeded" || ended.ResultVersion.Valid || ended.DashboardID.Valid {
		t.Fatalf("the run ended %s with version %v of dashboard %v, %v", ended.State, ended.ResultVersion, ended.DashboardID, err)
	}
	if cards, _ := w.get(ada, id)["results"].([]any); len(cards) != 1 {
		t.Errorf("%d cards beside the answer, want 1", len(cards))
	}
}
