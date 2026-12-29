package revisions

import (
	"net/http"
	"slices"
	"testing"

	"github.com/observebase/observebase/internal/auth"
)

func TestAQueuedTurnLeftToTheAgentIsStillOpenWhenItStarts(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	ada := w.user("Ada", auth.RoleEditor)
	for _, tc := range []struct {
		kind string
		want []string
	}{{KindAuto, []string{KindInvestigate, KindBuild}}, {KindAsk, nil}} {
		first := w.start(ada, map[string]any{"prompt": "Why is checkout slow?"})
		queued := w.want(ada, http.MethodPut, "/chats/"+first["chat_id"].(string)+"/queued-turn", map[string]any{"prompt": "And what broke?", "kind": tc.kind}, http.StatusOK)["queued_turn"].(map[string]any)
		if queued["kind"] != tc.kind {
			t.Errorf("the queued turn reads back as %v, want %s", queued["kind"], tc.kind)
		}
		w.failWith(first["id"].(string), FailureProviderError)
		if n, err := w.svc.StartDueQueuedTurns(t.Context()); err != nil || n != 1 {
			t.Fatalf("started = %d, %v", n, err)
		}
		held := w.claim(builtin)
		if got := held.Request.KindChanges(); held.Request.Prompt != "And what broke?" || !slices.Equal(got, tc.want) {
			t.Errorf("a turn queued as %s runs %q and may change to %v", tc.kind, held.Request.Prompt, got)
		}
		if _, err := w.svc.End(t.Context(), held.Row, Ending{Failure: FailureProviderError}); err != nil {
			t.Fatal(err)
		}
	}
}

func TestAQuestionInAChatsThreadIsLeftToTheAgentToo(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	ada := w.user("Ada", auth.RoleEditor)
	first := w.start(ada, map[string]any{"prompt": "Why is checkout slow?"})
	w.endNext(t)
	w.start(ada, map[string]any{"prompt": "And what broke payments?", "chat_id": first["chat_id"], "thread_id": first["id"], "kind": KindAuto})
	held := w.claim(builtin)
	if got := held.Request.KindChanges(); !slices.Equal(got, []string{KindInvestigate}) {
		t.Errorf("a question in a thread may change to %v", got)
	}
	if err := w.svc.ChangeKind(t.Context(), held.Request.RequestedBy, held.Row.ID, held.Request.ClaimEpoch, KindInvestigate, ThreadOpener{}); err != nil {
		t.Fatal(err)
	}
	if again := w.claim(builtin); again.Request.ID != held.Request.ID || !again.Request.Investigation || again.Row.ThreadID != held.Row.ThreadID {
		t.Errorf("the changed question came back as %+v", again.Request)
	}
}

func TestAQuestionToAPickedAgentMayBecomeAnInvestigation(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	ada := w.user("Ada", auth.RoleEditor)
	prompt, kind := "Why is checkout slow?", KindAuto
	picked := WithPickedAgent(t.Context(), mustUUID(t, w.customAgent(ada, "Watcher")))
	started, err := w.svc.Start(picked, ada, StartRequest{Prompt: &prompt, Kind: &kind})
	if err != nil {
		t.Fatal(err)
	}
	row, err := LoadRun(t.Context(), w.d.Queries(), started.ID)
	if err != nil || !row.Input.AgentID.Valid || !row.Input.KindOpen {
		t.Errorf("the run's input = %+v, %v", row.Input, err)
	}
	request := Request{KindOpen: true, ChatID: "c", Intent: IntentAsk, CustomAgent: &AgentScope{}, DashboardID: "d"}
	if got := request.KindChanges(); !slices.Equal(got, []string{KindInvestigate}) {
		t.Errorf("a question to a custom agent may change to %v", got)
	}
}

func TestAQuestionThatBecomesLongWorkMovesToAThreadAndFreesTheChat(t *testing.T) {
	t.Parallel()
	for _, kind := range []string{KindInvestigate, KindBuild} {
		t.Run(kind, func(t *testing.T) {
			t.Parallel()
			w := newWorld(t)
			ada := w.user("Ada", auth.RoleEditor)
			first := w.start(ada, map[string]any{"prompt": "Checkout health, last hour", "kind": KindAuto})
			chat := first["chat_id"].(string)
			held := w.claim(builtin)
			w.want(ada, http.MethodPut, "/chats/"+chat+"/queued-turn", map[string]any{"prompt": "What is an SLO?"}, http.StatusOK)

			if err := w.svc.ChangeKind(t.Context(), ada, held.Row.ID, held.Request.ClaimEpoch, kind, ThreadOpener{}); err != nil {
				t.Fatal(err)
			}
			moved := w.row(held.Request.ID)
			if moved.ThreadID != moved.MessageID || moved.RunKind != kind || moved.Input.BuildNew || moved.Input.KindOpen || moved.Input.Prompt != "Checkout health, last hour" {
				t.Errorf("the changed run = %+v", moved)
			}
			if n, err := w.svc.StartDueQueuedTurns(t.Context()); err != nil || n != 1 {
				t.Errorf("the queued question waited for the thread: started %d, %v", n, err)
			}
			if next := w.claim(builtin).Request.Prompt; next != "What is an SLO?" {
				t.Errorf("claimed %q first, want the question in the main chat before the thread", next)
			}
			if next := w.claim(builtin); next.Request.ID != held.Request.ID || !next.Request.InThread || len(next.Request.KindChanges()) != 0 {
				t.Errorf("then claimed %+v", next.Request)
			}
		})
	}
}
