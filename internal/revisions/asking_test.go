package revisions

import (
	"context"
	"errors"
	"net/http"
	"sync/atomic"
	"testing"

	"github.com/jackc/pgx/v5/pgtype"

	"github.com/observebase/observebase/internal/auth"
	"github.com/observebase/observebase/internal/config"
	"github.com/observebase/observebase/internal/db"
	"github.com/observebase/observebase/internal/db/dbsqlc"
)

var region = Question{Label: "Region", Question: "which  REGION", Options: []QuestionOption{option("eu-west"), option("us-east")}}

func (w *world) askingRun(by auth.Principal, kind string) Run {
	w.t.Helper()
	w.start(by, map[string]any{"prompt": "Why is checkout slow?", "kind": kind})
	run := w.claim(builtin).Row
	w.asks(run)
	return run
}

func (w *world) askedLast(run Run) Asked {
	w.t.Helper()
	asked, err := AskedByRun(w.t.Context(), w.d.Queries(), run.ID)
	if err != nil || len(asked) == 0 {
		w.t.Fatalf("the run asked %v, %v", asked, err)
	}
	return asked[len(asked)-1]
}

func (w *world) wantAsking(run Run, state State, question QuestionState) {
	w.t.Helper()
	if got, asked := w.row(run.ID.String()).State, w.askedLast(run).State; got != string(state) || asked != question {
		w.t.Errorf("the run is %s with a question that is %s, want %s and %s", got, asked, state, question)
	}
}

type agentSwitch struct {
	available, on atomic.Bool
}

func (s *agentSwitch) For(context.Context) (config.WorkspaceSettings, error) {
	return config.WorkspaceSettings{BuiltinAgent: s.on.Load()}, nil
}

func switchedWorld(t *testing.T) (*world, *agentSwitch) {
	t.Helper()
	s := &agentSwitch{}
	s.available.Store(true)
	s.on.Store(true)
	return newWorld(t, WithSettings(s), WithBuiltInAgentWhen(func(context.Context) bool { return s.available.Load() })), s
}

func TestAnAnswerOverHTTPResumesTheWaitingRunOnce(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	ada := w.user("Ada", auth.RoleEditor)
	run := w.askingRun(ada, KindAuto)
	w.noClaim(builtin)
	id := run.ID.String()
	open := w.get(ada, id)["question"].(map[string]any)
	if open["state"] != "open" || open["can_answer"] != true || open["reply"] != nil || open["answered_by"] != nil || len(open["answers"].([]any)) != 0 {
		t.Errorf("the open question reads %v", open)
	}
	if text, err := w.svc.OpenQuestionText(t.Context(), run.ID); err != nil || text != "Which region?\n- eu-west: Ireland\n- us-east: Virginia" {
		t.Errorf("the open question in words = %q, %v", text, err)
	}

	path := "/runs/" + id + "/question/answer"
	if got := w.want(ada, http.MethodPost, path, map[string]any{"answers": []QuestionAnswer{{Choices: []string{"the moon"}}}}, http.StatusBadRequest); got["code"] != "invalid_request" {
		t.Errorf("a choice nobody offered = %v", got)
	}
	w.wantAsking(run, StateInputRequired, QuestionOpen)

	answer := map[string]any{"answers": []QuestionAnswer{{Choices: []string{"eu-west"}}}}
	if got := w.want(ada, http.MethodPost, path, answer, http.StatusOK)["request"].(map[string]any); got["state"] != "queued" {
		t.Errorf("the answered run is %v", got["state"])
	}
	settled := w.get(ada, id)["question"].(map[string]any)
	by, _ := settled["answered_by"].(map[string]any)
	if settled["state"] != "answered" || settled["can_answer"] != false || settled["settled_at"] == nil || by["id"] != ada.ID || by["name"] != "Ada" {
		t.Errorf("the answered question reads %v", settled)
	}
	if got := w.want(ada, http.MethodPost, path, answer, http.StatusConflict); got["code"] != "question_settled" {
		t.Errorf("a second answer = %v", got)
	}
	if text, err := w.svc.OpenQuestionText(t.Context(), run.ID); err != nil || text != "" {
		t.Errorf("an answered run still asks %q, %v", text, err)
	}
	if next := w.claim(builtin).Row; next.ID != run.ID || next.ClaimEpoch != run.ClaimEpoch+1 {
		t.Errorf("claimed %s at epoch %d, want the answered run again", next.ID, next.ClaimEpoch)
	}
}

func TestAQuestionAskedAgainReturnsWhatThePersonSaidBefore(t *testing.T) {
	t.Parallel()
	for name, tc := range map[string]struct {
		settle func(w *world, by auth.Principal, run pgtype.UUID) error
		want   string
	}{
		"a choice": {func(w *world, by auth.Principal, run pgtype.UUID) error {
			_, err := w.svc.AnswerQuestions(w.t.Context(), run, by, []QuestionAnswer{{Choices: []string{"us-east"}}})
			return err
		}, "us-east"},
		"own words": {func(w *world, by auth.Principal, run pgtype.UUID) error {
			_, err := w.svc.AnswerInWords(w.t.Context(), run, by, "the one in Mumbai")
			return err
		}, "the one in Mumbai"},
		"told to finish instead": {func(w *world, by auth.Principal, run pgtype.UUID) error {
			_, err := w.svc.Conclude(w.t.Context(), run, by)
			return err
		}, noAnswerText},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			w := newWorld(t)
			ada := w.user("Ada", auth.RoleEditor)
			run := w.askingRun(ada, KindInvestigate)
			if err := tc.settle(w, ada, run.ID); err != nil {
				t.Fatal(err)
			}
			next := w.claim(builtin).Row
			var before *AskedBeforeError
			if err := w.svc.AskPerson(t.Context(), next.ID, int(next.ClaimEpoch), []Question{region}, nil); !errors.As(err, &before) || before.Answer != tc.want {
				t.Errorf("asking the same again = %v (%+v), want the answer %q", err, before, tc.want)
			}
			if state := w.row(next.ID.String()).State; state != string(StateRunning) {
				t.Errorf("a refused question left the run %s", state)
			}
		})
	}
}

func TestARunToldToFinishCannotAskAnythingNew(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	ada := w.user("Ada", auth.RoleEditor)
	run := w.askingRun(ada, KindInvestigate)
	if _, err := w.svc.Conclude(t.Context(), run.ID, ada); err != nil {
		t.Fatal(err)
	}
	w.wantAsking(run, StateQueued, QuestionWithdrawn)
	next := w.claim(builtin).Row
	if err := w.svc.AskPerson(t.Context(), next.ID, int(next.ClaimEpoch), []Question{question("Which cluster?")}, nil); !errors.Is(err, ErrAskSettled) {
		t.Errorf("a new question = %v, want %v", err, ErrAskSettled)
	}
}

func TestOnlyThePersonWhoStartedTheRunMayAnswerIt(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	ada, grace, root := w.user("Ada", auth.RoleEditor), w.user("Grace", auth.RoleEditor), w.superuser("Root")
	run := w.askingRun(ada, KindAuto)
	answer := map[string]any{"answers": []QuestionAnswer{{DecideForMe: true}}}
	hidden := w.want(grace, http.MethodPost, "/runs/"+run.ID.String()+"/question/answer", answer, http.StatusNotFound)
	missing := w.want(grace, http.MethodPost, "/runs/0190a5c0-0000-7000-8000-000000000001/question/answer", answer, http.StatusNotFound)
	if hidden["code"] != missing["code"] || hidden["error"] != missing["error"] {
		t.Errorf("a run Grace can't see answers %v, an unknown one %v", hidden, missing)
	}
	if got := w.want(root, http.MethodPost, "/runs/"+run.ID.String()+"/question/answer", answer, http.StatusForbidden); got["error"] != ErrNotAskedOfYou.Error() {
		t.Errorf("someone who reads the run but did not start it = %v", got)
	}
	if view := w.askedLast(run).View(root); view.CanAnswer {
		t.Error("the question offers itself to someone who may not answer")
	}
	w.wantAsking(run, StateInputRequired, QuestionOpen)
}

func TestAPlainMessageAnswersTheQuestionOpenInItsPlace(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	ada, grace := w.user("Ada", auth.RoleEditor), w.user("Grace", auth.RoleEditor)
	run := w.askingRun(ada, KindAuto)
	key := ada
	key.Kind = auth.KindServiceAccount
	for name, tc := range map[string]struct {
		by     auth.Principal
		thread pgtype.UUID
		want   bool
	}{
		"the person in the chat": {ada, pgtype.UUID{}, true},
		"the person in a thread": {ada, run.ID, false},
		"someone else":           {grace, pgtype.UUID{}, false},
		"a service account":      {key, pgtype.UUID{}, false},
	} {
		asking, found, err := w.svc.AskingIn(t.Context(), tc.by, run.ConversationID, tc.thread)
		if err != nil || found != tc.want || found && asking.AgentName != "Observer" {
			t.Errorf("%s is asked by %+v, %v, %v; want found %v", name, asking, found, err, tc.want)
		}
		if tc.want {
			continue
		}
		if _, err := w.svc.LockAskingIn(t.Context(), w.d.Queries(), tc.by, run.ConversationID, tc.thread); !errors.Is(err, ErrNothingAsked) {
			t.Errorf("%s locks %v, want %v", name, err, ErrNothingAsked)
		}
	}

	var waiting Run
	if err := w.d.InTx(t.Context(), func(q *dbsqlc.Queries) error {
		var err error
		if waiting, err = w.svc.LockAskingIn(t.Context(), q, ada, run.ConversationID, pgtype.UUID{}); err != nil {
			return err
		}
		if _, err := w.svc.LockAskingIn(t.Context(), w.d.Queries(), ada, run.ConversationID, pgtype.UUID{}); !errors.Is(err, ErrAskedBusy) {
			t.Errorf("a second message at the same time = %v, want %v", err, ErrAskedBusy)
		}
		_, err = w.svc.AnswerWithMessage(t.Context(), q, ada, waiting, "eu-west, I think")
		return err
	}); err != nil {
		t.Fatal(err)
	}
	w.wantAsking(run, StateQueued, QuestionAnswered)
	if view := w.askedLast(run).View(ada); view.Reply == nil || *view.Reply != "eu-west, I think" || view.AnsweredBy == nil || view.AnsweredBy.Name != "Ada" {
		t.Errorf("the message is kept as %+v", view)
	}
	if err := w.d.InTx(t.Context(), func(q *dbsqlc.Queries) error {
		_, err := w.svc.AnswerWithMessage(t.Context(), q, ada, waiting, "no, us-east")
		return err
	}); !errors.Is(err, ErrNothingAsked) {
		t.Errorf("a later message = %v, want %v", err, ErrNothingAsked)
	}
}

func TestAnAnswerToAnAgentThatIsOffEndsTheRunAndToOneThatIsAwayKeepsIt(t *testing.T) {
	t.Parallel()
	for name, answer := range map[string]func(w *world, by auth.Principal, run Run) error{
		"an answer": func(w *world, by auth.Principal, run Run) error {
			_, err := w.svc.AnswerQuestions(w.t.Context(), run.ID, by, []QuestionAnswer{{DecideForMe: true}})
			return err
		},
		"a request to finish": func(w *world, by auth.Principal, run Run) error {
			_, err := w.svc.Conclude(w.t.Context(), run.ID, by)
			return err
		},
		"a message": func(w *world, by auth.Principal, run Run) error {
			if err := w.svc.EndAskingWhileOff(w.t.Context(), by, run.ConversationID, run.ThreadID); err != nil {
				return err
			}
			if err := w.svc.EndAskingWhileOff(w.t.Context(), by, run.ConversationID, run.ThreadID); err != nil {
				w.t.Errorf("a message where nothing is asked = %v", err)
			}
			return ErrUnavailable
		},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			w, agent := switchedWorld(t)
			ada := w.user("Ada", auth.RoleEditor)
			run := w.askingRun(ada, KindInvestigate)

			agent.available.Store(false)
			if err := answer(w, ada, run); !errors.Is(err, ErrUnavailable) {
				t.Errorf("while the agent is away = %v, want %v", err, ErrUnavailable)
			}
			w.wantAsking(run, StateInputRequired, QuestionOpen)

			agent.on.Store(false)
			if err := answer(w, ada, run); !errors.Is(err, ErrUnavailable) {
				t.Errorf("while the agent is off = %v, want %v", err, ErrUnavailable)
			}
			w.wantAsking(run, StateFailed, QuestionWithdrawn)
			if code := w.row(run.ID.String()).FailureCode.String; code != string(FailureAgentOff) {
				t.Errorf("the run ended with %q, want %q", code, FailureAgentOff)
			}
		})
	}
}

func TestDeletingTheMessageThatAsksStopsTheRunAndTheThreadsItStarted(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	ada := w.user("Ada", auth.RoleEditor)
	parent := w.mainRun(ada, "Look at checkout")
	thread := w.mustStartThreads(ada, parent, "Checkout errors")[0]
	w.asks(parent.Row)
	message, other := w.messageAs(parent.Row.ConversationID, nil, "message", "sent", ada), w.messageAs(parent.Row.ConversationID, nil, "message", "sent", ada)
	w.d.Exec(t, `UPDATE run_questions SET message_id = $1 WHERE run_id = $2`, message, parent.Row.ID)
	if asked, err := AskedInMessages(t.Context(), w.d.Queries(), []pgtype.UUID{message, other}); err != nil || len(asked) != 1 || asked[message].RunID != parent.Row.ID {
		t.Fatalf("the messages ask %+v, %v", asked, err)
	}

	if err := w.d.InTxWithSavepoints(t.Context(), func(q *dbsqlc.Queries, savepoint db.Savepoint) error {
		if runs, err := w.svc.LockAskingInMessages(t.Context(), q, other); err != nil || len(runs) != 0 {
			t.Errorf("a message that asks nothing holds %v, %v", runs, err)
		}
		runs, err := w.svc.LockAskingInMessages(t.Context(), q, message)
		if err != nil {
			return err
		}
		if _, err := w.svc.LockAskingInMessages(t.Context(), w.d.Queries(), message); !errors.Is(err, ErrAskedBusy) {
			t.Errorf("deleting it twice at once = %v, want %v", err, ErrAskedBusy)
		}
		return w.svc.CancelLocked(t.Context(), q, savepoint, ada, runs)
	}); err != nil {
		t.Fatal(err)
	}
	w.wantAsking(parent.Row, StateCanceled, QuestionWithdrawn)
	if state := w.row(thread.RunID.String()).State; state != string(StateCanceled) {
		t.Errorf("the thread it started is %s", state)
	}
}

func TestCancelingAWaitingRunWithdrawsItsQuestion(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	ada := w.user("Ada", auth.RoleEditor)
	run := w.askingRun(ada, KindAuto)
	w.want(ada, http.MethodPost, "/runs/"+run.ID.String()+"/cancel", nil, http.StatusOK)
	w.wantAsking(run, StateCanceled, QuestionWithdrawn)
	if _, err := w.svc.AnswerInWords(t.Context(), run.ID, ada, "eu-west"); !errors.Is(err, ErrQuestionSettled) {
		t.Errorf("an answer after Stop = %v, want %v", err, ErrQuestionSettled)
	}
}
