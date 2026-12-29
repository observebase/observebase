package runsession

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgtype"

	"github.com/observebase/observebase/internal/agent/brief"
	"github.com/observebase/observebase/internal/agent/tools"
	"github.com/observebase/observebase/internal/auth"
	"github.com/observebase/observebase/internal/db"
	"github.com/observebase/observebase/internal/db/dbsqlc"
	"github.com/observebase/observebase/internal/httpapi"
	"github.com/observebase/observebase/internal/revisions"
)

func environment(label string) revisions.Question {
	return revisions.Question{Label: label, Question: "Which " + label + "?", Options: []revisions.QuestionOption{
		{Label: "Production", Description: "Where customers are", Recommended: true},
		{Label: "Staging", Description: "Where we test"},
	}}
}

func (w *world) asks(req revisions.Request, conversation string, questions ...revisions.Question) error {
	w.t.Helper()
	return w.runs.AskPerson(w.t.Context(), w.id(req), req.ClaimEpoch, questions, []byte(conversation))
}

func (w *world) waits(req revisions.Request, conversation string, questions ...revisions.Question) {
	w.t.Helper()
	if err := w.asks(req, conversation, questions...); err != nil {
		w.t.Fatal(err)
	}
	if got := w.row(req).State; got != string(revisions.StateInputRequired) {
		w.t.Fatalf("a run that asked is %s", got)
	}
}

func (w *world) savedConversations(req revisions.Request) int {
	w.t.Helper()
	var n int
	if err := w.d.SQLDB(w.t).QueryRowContext(w.t.Context(), `SELECT count(conversation) FROM run_questions WHERE run_id = $1`, req.ID).Scan(&n); err != nil {
		w.t.Fatal(err)
	}
	return n
}

func (w *world) questionState(req revisions.Request) string {
	w.t.Helper()
	asked, err := revisions.AskedByRun(w.t.Context(), w.d.Queries(), w.id(req))
	if err != nil || len(asked) == 0 {
		w.t.Fatalf("the run asked %v, %v", asked, err)
	}
	return string(asked[len(asked)-1].State)
}

func TestAnAnsweredRunContinuesWithItsConversationAfterTheServerRestarts(t *testing.T) {
	t.Parallel()
	w := newWorld(t, nil)
	ada := w.user("Ada")
	first := w.claimed(ada, open("Why is checkout slow?"))
	if !first.MayAsk {
		t.Fatal("a question from Home may not ask back")
	}
	w.call(first, "query_datasource", tools.Result{Content: "rows"})
	if _, err := w.svc.NoteUsage(t.Context(), first, revisions.Usage{InputTokens: 100, ModelCalls: 1}); err != nil {
		t.Fatal(err)
	}
	several := environment("Regions")
	several.Multiple = true
	questions := []revisions.Question{environment("Environment"), several, environment("Cluster"), environment("Team")}
	w.waits(first, "saved words", questions...)
	if _, found, err := w.runs.Claim(t.Context(), revisions.Claimant{Kind: revisions.AssignBuiltin}); err != nil || found {
		t.Fatalf("a waiting run was claimed: %v, %v", found, err)
	}

	answers := []revisions.QuestionAnswer{{Choices: []string{"Staging"}}, {Choices: []string{"Production", "Staging"}}, {Text: "the blue one"}, {DecideForMe: true}}
	if _, err := w.runs.AnswerQuestions(t.Context(), w.id(first), ada, answers); err != nil {
		t.Fatal(err)
	}
	if _, err := w.runs.AnswerQuestions(t.Context(), w.id(first), ada, answers); !errors.Is(err, revisions.ErrQuestionSettled) {
		t.Errorf("a second answer = %v", err)
	}

	restarted := New(Config{DB: w.svc.db, Runs: w.runs, Claims: w.svc.claims, Builds: w.builds, Dashboards: w.dashes, Statuses: fakeStatuses{}, Datasources: fakeDatasources{}, Steps: w.svc.steps, Logger: w.svc.logger})
	second := w.claim()
	if second.ID != first.ID || second.Attempt != first.Attempt || second.ClaimEpoch != first.ClaimEpoch+1 {
		t.Fatalf("the answered run came back as attempt %d, claim %d", second.Attempt, second.ClaimEpoch)
	}
	got, err := restarted.Brief(t.Context(), second, "")
	if err != nil || got.Reason != string(brief.Answered) || got.Resume == nil || string(got.Resume.Conversation) != "saved words" {
		t.Fatalf("the brief = %+v, %v", got, err)
	}
	asked := got.Brief.Request.Questions
	if len(asked) != 1 || asked[0].AnsweredBy == nil || *asked[0].AnsweredBy != "Ada" || len(asked[0].Answers) != 4 {
		t.Fatalf("the brief tells of %+v", asked)
	}
	want, _ := json.Marshal([]revisions.QuestionAnswer{{Choices: []string{"Staging"}}, {Choices: []string{"Production", "Staging"}}, {Choices: []string{}, Text: "the blue one"}, {Choices: []string{}, DecideForMe: true}})
	if have, _ := json.Marshal(asked[0].Answers); string(have) != string(want) {
		t.Errorf("the answers arrived as %s, want %s", have, want)
	}

	if err := restarted.NoteAgent(t.Context(), second, tools.AgentReport{State: &tools.AgentState{Session: json.RawMessage(`{"a":1}`)}}); err != nil {
		t.Fatal(err)
	}
	if _, err := restarted.NoteUsage(t.Context(), second, revisions.Usage{InputTokens: 10, ModelCalls: 1}); err != nil {
		t.Fatal(err)
	}
	if n := w.savedConversations(first); n != 0 {
		t.Errorf("%d saved conversations are left once the run goes on", n)
	}
	if later, err := restarted.Brief(t.Context(), second, "renewed"); err != nil || later.Resume != nil || len(later.Brief.Request.Questions) != 1 {
		t.Errorf("a later brief = %+v, %v", later, err)
	}
	var again *revisions.AskedBeforeError
	if err := w.asks(second, "", revisions.Question{Label: "Env", Question: "which  environment", Options: questions[0].Options}); !errors.As(err, &again) || again.Answer != "Staging" {
		t.Errorf("asking the same again = %v", err)
	}
	w.finish(second, tools.RunFinish{Outcome: "failed", FailureCode: string(revisions.FailureProviderError)})
	var usage revisions.Usage
	if err := json.Unmarshal(w.row(second).RunUsage, &usage); err != nil || usage.InputTokens != 110 || usage.ModelCalls != 2 {
		t.Errorf("the run's usage = %+v, %v", usage, err)
	}
}

func TestAnAnswerTypedAsAReplyReachesTheBriefInThePersonsWords(t *testing.T) {
	t.Parallel()
	w := newWorld(t, nil)
	ada := w.user("Ada")
	run := w.claimed(ada, open("Why is checkout slow?"))
	w.waits(run, "", environment("Environment"), environment("Cluster"))
	if _, err := w.runs.AnswerInWords(t.Context(), w.id(run), ada, "  Staging, on the blue one "); err != nil {
		t.Fatal(err)
	}
	got, err := w.svc.Brief(t.Context(), w.claim(), "")
	if err != nil || got.Reason != string(brief.Answered) {
		t.Fatalf("the brief = %+v, %v", got, err)
	}
	if got.Resume != nil {
		t.Errorf("a run that saved no conversation resumes %+v", got.Resume)
	}
	asked := got.Brief.Request.Questions
	if len(asked) != 1 || asked[0].Reply == nil || *asked[0].Reply != "Staging, on the blue one" || asked[0].Answers == nil || len(asked[0].Answers) != 0 || len(asked[0].Questions) != 2 {
		t.Errorf("the brief tells of %+v", asked)
	}
}

func TestAnAnsweredRunWhoseConversationCannotBeReadIsNotStartedAfresh(t *testing.T) {
	t.Parallel()
	w := newWorld(t, nil)
	ada := w.user("Ada")
	run := w.claimed(ada, open("Why is checkout slow?"))
	w.waits(run, "saved words", environment("Environment"))
	if _, err := w.runs.AnswerQuestions(t.Context(), w.id(run), ada, []revisions.QuestionAnswer{{DecideForMe: true}}); err != nil {
		t.Fatal(err)
	}
	run = w.claim()
	w.d.Exec(t, `ALTER TABLE run_questions RENAME COLUMN conversation TO gone_conversation`)
	if got, err := w.svc.Brief(t.Context(), run, ""); err == nil || !strings.Contains(err.Error(), "read the saved conversation of a run") {
		t.Errorf("the brief = %+v, %v", got, err)
	}
	w.d.Exec(t, `ALTER TABLE run_questions RENAME COLUMN gone_conversation TO conversation`)
	if got, err := w.svc.Brief(t.Context(), run, ""); err != nil || got.Resume == nil || string(got.Resume.Conversation) != "saved words" {
		t.Errorf("the brief once it can be read = %+v, %v", got, err)
	}
}

func TestACallThatAsksEndsTheWorkersTurn(t *testing.T) {
	t.Parallel()
	w := newWorld(t, nil)
	run := w.claimed(w.user("Ada"), open("Why is checkout slow?"))
	answer, err := w.svc.Call(t.Context(), run, Call{Name: revisions.AskPersonTool}, func(context.Context) (tools.Result, error) {
		return tools.Result{Content: "asked"}, w.asks(run, "x", environment("Environment"))
	})
	if err != nil || answer.Meta.Settled == nil || *answer.Meta.Settled != settledEnded {
		t.Fatalf("the call = %+v, %v", answer, err)
	}
	if steps := w.messages(run); strings.Count(steps, "ask_person:ok:") != 1 {
		t.Errorf("steps:\n%s", steps)
	}
}

func TestOnlyThePersonWhoStartedTheRunCanAnswerIt(t *testing.T) {
	t.Parallel()
	w := newWorld(t, nil)
	ada, bob := w.user("Ada"), w.user("Bob")
	run := w.claimed(ada, open("Why is checkout slow?"))
	w.waits(run, "x", environment("Environment"))
	answers := []revisions.QuestionAnswer{{DecideForMe: true}}
	unknown := pgtype.UUID{Bytes: [16]byte{1}, Valid: true}
	_, missing := w.runs.AnswerQuestions(t.Context(), unknown, bob, answers)
	if _, err := w.runs.AnswerQuestions(t.Context(), w.id(run), bob, answers); err == nil || missing == nil || err.Error() != missing.Error() {
		t.Errorf("someone who can't see the chat gets %v, and %v for an unknown run", err, missing)
	}
	root := bob
	root.Role = auth.RoleAdmin
	if _, err := w.runs.AnswerQuestions(t.Context(), w.id(run), root, answers); err == nil {
		t.Error("an Admin answered for Ada")
	}
	if got := w.questionState(run); got != "open" {
		t.Errorf("the question is %s", got)
	}
}

func TestTwoAnswersAtOnceCountOnce(t *testing.T) {
	t.Parallel()
	w := newWorld(t, nil)
	ada := w.user("Ada")
	run := w.claimed(ada, open("Why is checkout slow?"))
	w.waits(run, "x", environment("Environment"))
	var group sync.WaitGroup
	results := make([]error, 2)
	for i := range results {
		group.Go(func() {
			_, results[i] = w.runs.AnswerQuestions(t.Context(), w.id(run), ada, []revisions.QuestionAnswer{{DecideForMe: true}})
		})
	}
	group.Wait()
	taken := 0
	for _, err := range results {
		if err == nil {
			taken++
		} else if !errors.Is(err, revisions.ErrQuestionSettled) {
			t.Error(err)
		}
	}
	if taken != 1 {
		t.Errorf("%d answers counted", taken)
	}
}

func TestStopEndsAWaitingRunAndDropsItsConversation(t *testing.T) {
	t.Parallel()
	w := newWorld(t, nil)
	ada := w.user("Ada")
	run := w.claimed(ada, open("Why is checkout slow?"))
	w.waits(run, "x", environment("Environment"))
	if _, err := w.runs.Cancel(t.Context(), w.id(run), ada); err != nil {
		t.Fatal(err)
	}
	if state, kept := w.row(run).State, w.savedConversations(run); state != "canceled" || kept != 0 || w.questionState(run) != "withdrawn" {
		t.Errorf("after Stop the run is %s with %d conversations and a question that is %s", state, kept, w.questionState(run))
	}
}

func TestAnAnsweredRunKeepsItsConversationUntilTheModelUsedTheAnswer(t *testing.T) {
	t.Parallel()
	usage := func(calls, failed int) *revisions.Usage {
		return &revisions.Usage{InputTokens: 10, ModelCalls: calls, FailedCalls: failed}
	}
	for name, use := range map[string]func(*world, revisions.Request) error{
		"told by a report": func(w *world, run revisions.Request) error {
			_, err := w.svc.NoteUsage(w.t.Context(), run, *usage(1, 0))
			return err
		},
		"told by a tool call": func(w *world, run revisions.Request) error {
			_, err := w.svc.Call(w.t.Context(), run, Call{Name: "query_datasource", Turn: &Turn{ID: "t1", Calls: 1, Usage: usage(1, 0)}}, func(context.Context) (tools.Result, error) {
				return tools.Result{Content: "rows"}, nil
			})
			return err
		},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			w := newWorld(t, nil)
			ada := w.user("Ada")
			run := w.claimed(ada, open("Why is checkout slow?"))
			if _, err := w.svc.NoteUsage(t.Context(), run, *usage(3, 0)); err != nil {
				t.Fatal(err)
			}
			w.waits(run, "saved words", environment("Environment"))
			if _, err := w.runs.AnswerQuestions(t.Context(), w.id(run), ada, []revisions.QuestionAnswer{{Choices: []string{"Staging"}}}); err != nil {
				t.Fatal(err)
			}
			resumes := func(run revisions.Request) {
				t.Helper()
				got, err := w.svc.Brief(t.Context(), run, "")
				if err != nil || got.Reason != string(brief.Answered) || got.Resume == nil || string(got.Resume.Conversation) != "saved words" {
					t.Fatalf("the brief of attempt %d = %+v, %v", run.Attempt, got, err)
				}
				if asked := got.Brief.Request.Questions; len(asked) != 1 || len(asked[0].Answers) != 1 {
					t.Fatalf("the brief of attempt %d tells of %+v", run.Attempt, asked)
				}
			}
			run = w.claim()
			resumes(run)
			if err := w.svc.NoteAgent(t.Context(), run, tools.AgentReport{State: &tools.AgentState{Session: json.RawMessage(`{"a":1}`)}}); err != nil {
				t.Fatal(err)
			}
			if _, err := w.svc.NoteUsage(t.Context(), run, *usage(0, 1)); err != nil {
				t.Fatal(err)
			}
			run = w.lost(run)
			resumes(run)
			if err := use(w, run); err != nil {
				t.Fatal(err)
			}
			if kept := w.savedConversations(run); kept != 0 {
				t.Errorf("%d conversations are kept after the model used the answer", kept)
			}
			got, err := w.svc.Brief(t.Context(), run, "")
			if err != nil || got.Reason == string(brief.Answered) || got.Resume != nil {
				t.Errorf("the brief after the answer was used = %+v, %v", got, err)
			}
		})
	}
}

func TestARunThatEndsBeforeItGoesOnKeepsNoConversation(t *testing.T) {
	t.Parallel()
	stop := func(w *world, run revisions.Request, ada auth.Principal) error {
		_, err := w.runs.Cancel(w.t.Context(), w.id(run), ada)
		return err
	}
	turnOff := func(w *world, _ revisions.Request, _ auth.Principal) error {
		return w.d.InTxWithSavepoints(w.t.Context(), func(q *dbsqlc.Queries, savepoint db.Savepoint) error {
			return w.runs.RefuseUnheldBuiltIn(w.t.Context(), q, savepoint)
		})
	}
	expire := func(w *world, run revisions.Request, _ auth.Principal) error {
		w.d.Exec(w.t, `UPDATE run_questions SET expires_at = now() - interval '1 second' WHERE run_id = $1`, run.ID)
		_, _, err := w.runs.Claim(w.t.Context(), revisions.Claimant{Kind: revisions.AssignBuiltin})
		return err
	}
	failAtOnce := func(w *world, _ revisions.Request, _ auth.Principal) error {
		w.finish(w.claim(), tools.RunFinish{Outcome: outcomeFailed})
		return nil
	}
	for name, way := range map[string]struct {
		answered bool
		end      func(*world, revisions.Request, auth.Principal) error
		run      revisions.State
		question revisions.QuestionState
	}{
		"stopped while it waits":                  {false, stop, revisions.StateCanceled, revisions.QuestionWithdrawn},
		"agent turned off while it waits":         {false, turnOff, revisions.StateFailed, revisions.QuestionWithdrawn},
		"nobody answered":                         {false, expire, revisions.StateFailed, revisions.QuestionExpired},
		"stopped after its answer":                {true, stop, revisions.StateCanceled, revisions.QuestionAnswered},
		"agent turned off after its answer":       {true, turnOff, revisions.StateFailed, revisions.QuestionAnswered},
		"failed before the model used the answer": {true, failAtOnce, revisions.StateFailed, revisions.QuestionAnswered},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			w := newWorld(t, nil)
			ada := w.user("Ada")
			run := w.claimed(ada, open("Why is checkout slow?"))
			w.waits(run, "saved words", environment("Environment"))
			if way.answered {
				if _, err := w.runs.AnswerQuestions(t.Context(), w.id(run), ada, []revisions.QuestionAnswer{{DecideForMe: true}}); err != nil {
					t.Fatal(err)
				}
			}
			if kept := w.savedConversations(run); kept != 1 {
				t.Fatalf("%d conversations are kept before the run ends", kept)
			}
			if err := way.end(w, run, ada); err != nil {
				t.Fatal(err)
			}
			if state, question, kept := w.row(run).State, w.questionState(run), w.savedConversations(run); state != string(way.run) || question != string(way.question) || kept != 0 {
				t.Errorf("the run is %s, its question %s, with %d conversations", state, question, kept)
			}
		})
	}
}

func TestAStartedThreadAsksUnderItsNameAndEndsWithTheRunThatStartedIt(t *testing.T) {
	t.Parallel()
	w := newWorld(t, nil)
	ada := w.user("Ada")
	parent := w.claimed(ada, open("Look at checkout"))
	started, err := w.runs.StartThreads(t.Context(), ada, w.id(parent), httpapi.Int32(parent.ClaimEpoch), []revisions.ThreadRequest{{Title: "Checkout errors", Request: "Find out why checkout fails"}})
	if err != nil {
		t.Fatal(err)
	}
	thread := w.claim()
	if thread.ID != started[0].RunID.String() || !thread.MayAsk {
		t.Fatalf("claimed %s, which may ask: %v", thread.ID, thread.MayAsk)
	}
	w.waits(thread, "x", environment("Environment"))
	asked, err := revisions.AskedByRun(t.Context(), w.d.Queries(), w.id(thread))
	if err != nil || len(asked) != 1 {
		t.Fatalf("the thread asked %+v, %v", asked, err)
	}
	if view := asked[0].View(ada); view.Thread == nil || view.Thread.ID != started[0].ThreadID.String() || view.Thread.Title != "Checkout errors" || !view.CanAnswer {
		t.Errorf("the question reads %+v from thread %+v", view, view.Thread)
	}

	w.waits(parent, "y", environment("Cluster"))
	asked, err = revisions.AskedByRun(t.Context(), w.d.Queries(), w.id(parent))
	if err != nil || len(asked) != 1 || asked[0].View(ada).Thread != nil {
		t.Errorf("the main chat's own question = %+v, %v, want no thread", asked, err)
	}
	if _, err := w.runs.Cancel(t.Context(), w.id(parent), ada); err != nil {
		t.Fatal(err)
	}
	if state, kept := w.row(thread).State, w.savedConversations(thread); state != "canceled" || kept != 0 || w.questionState(thread) != "withdrawn" {
		t.Errorf("after Stop on its parent the thread is %s with %d conversations and a question that is %s", state, kept, w.questionState(thread))
	}
}

func TestConcludeOnAWaitingInvestigationWithdrawsTheQuestionAndGoesOn(t *testing.T) {
	t.Parallel()
	w := newWorld(t, nil)
	ada := w.user("Ada")
	first := w.claimed(ada, open("Why did checkout errors rise?"))
	if err := w.changeKind(first, revisions.KindInvestigate); err != nil {
		t.Fatal(err)
	}
	run := w.claim()
	w.waits(run, "saved words", environment("Environment"))
	if _, err := w.runs.Conclude(t.Context(), w.id(run), ada); err != nil {
		t.Fatal(err)
	}
	next := w.claim()
	got, err := w.svc.Brief(t.Context(), next, "")
	if err != nil || got.Resume == nil || len(got.Brief.Request.Questions) != 1 || got.Brief.Request.Questions[0].State != revisions.QuestionWithdrawn || !w.row(next).ConcludeRequestedAt.Valid {
		t.Errorf("the brief = %+v, %v", got, err)
	}
	if err := w.asks(next, "", environment("Cluster")); !errors.Is(err, revisions.ErrAskSettled) {
		t.Errorf("a run told to conclude asks: %v", err)
	}
}

func TestARunNobodyAnswersEndsAfterSevenDays(t *testing.T) {
	t.Parallel()
	w := newWorld(t, nil)
	run := w.claimed(w.user("Ada"), open("Why is checkout slow?"))
	w.waits(run, "x", environment("Environment"))
	asked, err := revisions.AskedByRun(t.Context(), w.d.Queries(), w.id(run))
	if err != nil || asked[0].ExpiresAt.Sub(asked[0].AskedAt).Round(time.Hour) != 7*24*time.Hour {
		t.Fatalf("the question waits %v, %v", asked, err)
	}
	w.d.Exec(t, `UPDATE run_questions SET expires_at = now() - interval '1 second' WHERE run_id = $1`, run.ID)
	if _, _, err := w.runs.Claim(t.Context(), revisions.Claimant{Kind: revisions.AssignBuiltin}); err != nil {
		t.Fatal(err)
	}
	row := w.row(run)
	if row.State != "failed" || row.FailureCode.String != string(revisions.FailureQuestionUnanswered) || w.questionState(run) != "expired" || w.savedConversations(run) != 0 {
		t.Errorf("the run is %s with %s, its question %s", row.State, row.FailureCode.String, w.questionState(run))
	}
}

func TestARunWhoseRequesterLostAccessWhileItWaitedEndsWhenItGoesOn(t *testing.T) {
	t.Parallel()
	w := newWorld(t, nil)
	ada := w.user("Ada")
	run := w.claimed(ada, open("Why is checkout slow?"))
	w.waits(run, "x", environment("Environment"))
	if _, err := w.runs.AnswerQuestions(t.Context(), w.id(run), ada, []revisions.QuestionAnswer{{DecideForMe: true}}); err != nil {
		t.Fatal(err)
	}
	w.d.Exec(t, `DELETE FROM workspace_members WHERE user_id = $1`, ada.ID)
	if _, found, err := w.runs.Claim(t.Context(), revisions.Claimant{Kind: revisions.AssignBuiltin}); err != nil || found {
		t.Fatalf("the run was claimed: %v, %v", found, err)
	}
	if state := w.row(run).State; state != "failed" || w.savedConversations(run) != 0 {
		t.Errorf("the run is %s with %d conversations", state, w.savedConversations(run))
	}
}

func TestOnlyAPersonsOwnRequestMayAsk(t *testing.T) {
	t.Parallel()
	w := newWorld(t, nil)
	run := w.claimed(w.user("Ada"), open("Why is checkout slow?"))
	for name, change := range map[string]string{
		"started by a trigger":           `UPDATE runs SET origin = 'agent' WHERE id = $1`,
		"started by the server":          `UPDATE runs SET origin = 'system' WHERE id = $1`,
		"started with a service account": `UPDATE runs SET origin = 'user', requested_by_kind = 'service_account' WHERE id = $1`,
	} {
		w.d.Exec(t, change, run.ID)
		if err := w.asks(run, "", environment("Environment")); !errors.Is(err, revisions.ErrMayNotAsk) {
			t.Errorf("a run %s asks: %v", name, err)
		}
	}
}

func TestAnAgentsCostLimitCountsWhatTheRunSpentBeforeItsAnswer(t *testing.T) {
	t.Parallel()
	w := newWorld(t, func(c *Config) { c.Prices = pricedPerToken(t) })
	ada := w.user("Ada")
	limited := func(req revisions.Request) revisions.Request {
		req.CustomAgent = &revisions.AgentScope{CostCapUSD: 5}
		return req
	}
	first := limited(w.claimed(ada, open("Why is checkout slow?")))
	if stop, err := w.svc.NoteUsage(t.Context(), first, revisions.Usage{Model: "m1", InputTokens: 3}); stop || err != nil {
		t.Fatalf("usage under the limit = %v, %v", stop, err)
	}
	w.waits(first, "saved words", environment("Environment"))
	if _, err := w.runs.AnswerQuestions(t.Context(), w.id(first), ada, []revisions.QuestionAnswer{{Choices: []string{"Staging"}}}); err != nil {
		t.Fatal(err)
	}

	second := limited(w.claim())
	if stop, err := w.svc.NoteUsage(t.Context(), second, revisions.Usage{Model: "m1", InputTokens: 1}); stop || err != nil {
		t.Errorf("$4 of $5 = %v, %v; want the run to go on", stop, err)
	}
	if stop, err := w.svc.NoteUsage(t.Context(), second, revisions.Usage{Model: "m1", InputTokens: 2}); !stop || err != nil {
		t.Errorf("$5 of $5 = %v, %v; want the run stopped", stop, err)
	}
}
