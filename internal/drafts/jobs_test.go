package drafts_test

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"math"
	"os"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/observebase/observebase/internal/agent/tools"
	"github.com/observebase/observebase/internal/audit"
	"github.com/observebase/observebase/internal/auth"
	"github.com/observebase/observebase/internal/db/dbtest"
	"github.com/observebase/observebase/internal/draftbudget"
	"github.com/observebase/observebase/internal/drafts"
	"github.com/observebase/observebase/internal/studio"
	"github.com/observebase/observebase/internal/workspace"
)

func TestMain(m *testing.M) { os.Exit(dbtest.Main(m)) }

type writer struct {
	check error
	mu    sync.Mutex
	query func(ctx context.Context, in tools.DraftInput, charge tools.DraftCharge) (tools.Draft, error)
	agent func(ctx context.Context, in tools.AgentDraftInput, charge tools.DraftCharge) (tools.AgentDraftResult, error)
}

func (w *writer) CheckQueryDraft(context.Context, tools.DraftInput) error { return w.check }

func (w *writer) CheckAgentDraft(context.Context, tools.AgentDraftInput) error { return w.check }

func (w *writer) WriteQueryDraft(ctx context.Context, in tools.DraftInput, charge tools.DraftCharge) (tools.Draft, error) {
	w.mu.Lock()
	write := w.query
	w.mu.Unlock()
	return write(ctx, in, charge)
}

func (w *writer) WriteAgentDraft(ctx context.Context, in tools.AgentDraftInput, charge tools.DraftCharge) (tools.AgentDraftResult, error) {
	w.mu.Lock()
	write := w.agent
	w.mu.Unlock()
	return write(ctx, in, charge)
}

func (w *writer) becomes(other *writer) {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.query, w.agent = other.query, other.agent
}

func failing(err error) *writer {
	return &writer{
		query: func(context.Context, tools.DraftInput, tools.DraftCharge) (tools.Draft, error) {
			return tools.Draft{}, err
		},
		agent: func(context.Context, tools.AgentDraftInput, tools.DraftCharge) (tools.AgentDraftResult, error) {
			return tools.AgentDraftResult{}, err
		},
	}
}

func answering(query string) *writer {
	return &writer{query: func(context.Context, tools.DraftInput, tools.DraftCharge) (tools.Draft, error) {
		return tools.Draft{Query: query}, nil
	}}
}

func askingTheModel(q *drafts.Queue) *writer {
	return &writer{query: func(ctx context.Context, in tools.DraftInput, charge tools.DraftCharge) (tools.Draft, error) {
		s, err := q.Start(ctx, tools.DraftRequest{Prompt: in.Question, Charge: charge})
		if err != nil {
			return tools.Draft{}, err
		}
		defer s.Close()
		turn, err := s.Next(ctx, nil)
		return tools.Draft{Query: turn.Stop}, err
	}}
}

type listener func() bool

func (l listener) Available() bool { return l() }

func (l listener) Start(context.Context, tools.DraftRequest) (tools.DraftSession, error) {
	return nil, tools.ErrDraftUnavailable
}

type people struct {
	role auth.Role
	err  error
}

func (p people) Principal(_ context.Context, kind auth.PrincipalKind, id string) (auth.Principal, error) {
	return auth.Principal{Kind: kind, ID: id, Name: "Ishan", Role: p.role}, p.err
}

type desk struct {
	t   *testing.T
	d   *dbtest.Database
	ada auth.Principal
}

func newDesk(t *testing.T) desk {
	t.Helper()
	return desk{t: t, d: dbtest.New(t), ada: person(auth.RoleEditor)}
}

func person(role auth.Role) auth.Principal {
	return auth.Principal{Kind: auth.KindUser, ID: uuid.NewString(), Name: "Ishan", Role: role}
}

func (d desk) as(p auth.Principal) context.Context {
	return auth.WithPrincipal(workspace.With(d.t.Context(), workspace.Default()), p)
}

func quick() drafts.Pace {
	return drafts.Pace{Lease: time.Minute, Renew: 20 * time.Millisecond, Look: 20 * time.Millisecond, Lifetime: time.Hour}
}

func (d desk) server(w *writer, tune ...func(*drafts.JobsConfig)) *drafts.Jobs {
	cfg := drafts.JobsConfig{
		DB: d.d.DB, Model: listener(func() bool { return true }), On: func(context.Context) bool { return true },
		Principals: people{role: auth.RoleAdmin}, Pace: quick(), Logger: slog.New(slog.NewTextHandler(d.t.Output(), nil)),
	}
	for _, fn := range tune {
		fn(&cfg)
	}
	jobs := drafts.NewJobs(cfg)
	jobs.WriteWith(w)
	return jobs
}

func (d desk) run(jobs *drafts.Jobs) (stop func()) {
	ctx, cancel := context.WithCancel(d.t.Context())
	done := make(chan struct{})
	go func() {
		defer close(done)
		jobs.Run(ctx, workspace.NewServed(workspace.Default()))
	}()
	stop = func() {
		cancel()
		<-done
	}
	d.t.Cleanup(stop)
	return stop
}

func (d desk) ask(jobs *drafts.Jobs) drafts.Job {
	d.t.Helper()
	job, err := jobs.QueueQuery(d.as(d.ada), tools.DraftInput{DatasourceUID: "prom", Question: "how many targets are up"})
	if err != nil {
		d.t.Fatal(err)
	}
	if job.State != drafts.StateQueued || job.Request != "how many targets are up" || job.FinishedAt != nil {
		d.t.Fatalf("a queued draft = %+v", job)
	}
	return job
}

func (d desk) until(jobs *drafts.Jobs, id, state string) drafts.Job {
	d.t.Helper()
	for deadline := time.Now().Add(20 * time.Second); ; time.Sleep(5 * time.Millisecond) {
		job, err := jobs.Read(d.as(d.ada), id)
		if err != nil {
			d.t.Fatal(err)
		}
		if job.State == state {
			return job
		}
		if time.Now().After(deadline) {
			d.t.Fatalf("the draft is %s (%+v), want %s", job.State, job.Failure, state)
		}
	}
}

func (d desk) text(query string, args ...any) string {
	d.t.Helper()
	var v string
	if err := d.d.SQLDB(d.t).QueryRow(query, args...).Scan(&v); err != nil {
		d.t.Fatalf("%s: %v", query, err)
	}
	return v
}

func (d desk) claimedBy(q *drafts.Queue) *tools.DraftJob {
	d.t.Helper()
	job, err := q.Claim(d.t.Context(), 20*time.Second)
	if err != nil || job == nil {
		d.t.Fatalf("Claim = %v, %v", job, err)
	}
	return job
}

func turnOf(stop string) *tools.DraftTurn {
	return &tools.DraftTurn{Stop: stop, Usage: tools.DraftUsage{InputTokens: 100, OutputTokens: 10}}
}

func TestADraftOutlivesTheServerThatWasWritingIt(t *testing.T) {
	t.Parallel()
	d := newDesk(t)
	firstQueue, secondQueue := listening(t, drafts.Config{Model: model}), listening(t, drafts.Config{Model: model})
	first, second := d.server(askingTheModel(firstQueue)), d.server(askingTheModel(secondQueue))
	stopFirst := d.run(first)
	asked := d.ask(first)
	lost := d.claimedBy(firstQueue)
	stopFirst()
	if got := d.text(`SELECT state || ' ' || attempt FROM draft_jobs WHERE id = $1`, asked.ID); got != "queued 0" {
		t.Errorf("after the server stopped the draft is %s, want queued with its attempt handed back", got)
	}

	d.run(second)
	again := d.claimedBy(secondQueue)
	if again.Prompt != "how many targets are up" {
		t.Errorf("the second server asked %q", again.Prompt)
	}
	if _, err := secondQueue.Finish(t.Context(), tools.DraftReport{ID: again.ID, Turn: turnOf("second")}); err != nil {
		t.Fatal(err)
	}
	if job := d.until(second, asked.ID, drafts.StateSucceeded); job.Query.Query != "second" || job.FinishedAt == nil {
		t.Errorf("the finished draft = %+v", job)
	}
	if _, err := firstQueue.Finish(t.Context(), tools.DraftReport{ID: lost.ID, Turn: turnOf("first")}); err != nil {
		t.Fatal(err)
	}
	if got := d.text(`SELECT (usage->>'model_calls') || ' ' || (usage->>'input_tokens') || ' ' || kind || ' ' || origin FROM runs WHERE id = (SELECT run_id FROM draft_jobs WHERE id = $1)`, asked.ID); got != "2 200 draft system" {
		t.Errorf("the draft's run holds %s, want each of the two calls once on one hidden run", got)
	}
	if got := d.text(`SELECT (SELECT sum(calls) FROM draft_query_spend) || ' ' || (SELECT count(*) FROM runs)`); got != "1 1" {
		t.Errorf("budget and runs = %s, want one question spent and one run", got)
	}
	if job := d.until(second, asked.ID, drafts.StateSucceeded); job.Query.Query != "second" {
		t.Errorf("a late turn changed the draft to %q", job.Query.Query)
	}
}

func TestALostWorkersLateWriteIsRefused(t *testing.T) {
	t.Parallel()
	for name, failure := range map[string]error{"an answer": nil, "a failure": tools.ErrDraftProvider, "a stopped agent": tools.ErrDraftStopped} {
		d := newDesk(t)
		started, goOn := make(chan struct{}), make(chan struct{})
		slow := &writer{query: func(context.Context, tools.DraftInput, tools.DraftCharge) (tools.Draft, error) {
			close(started)
			<-goOn
			return tools.Draft{Query: "late"}, failure
		}}
		asleep := d.server(slow, func(c *drafts.JobsConfig) {
			c.Pace = drafts.Pace{Lease: time.Hour, Renew: time.Hour, Look: time.Hour, Lifetime: time.Hour}
		})
		stopAsleep := d.run(asleep)
		asked := d.ask(asleep)
		<-started
		d.d.Exec(t, `UPDATE draft_jobs SET lease_until = now() - interval '1 second'`)
		awake := d.server(answering("fresh"))
		d.run(awake)
		d.until(awake, asked.ID, drafts.StateSucceeded)
		close(goOn)
		time.Sleep(200 * time.Millisecond)
		stopAsleep()
		if job := d.until(awake, asked.ID, drafts.StateSucceeded); job.Query.Query != "fresh" {
			t.Errorf("%s of the lost worker was written over the draft: %q", name, job.Query.Query)
		}
		if got := d.text(`SELECT state || ' ' || attempt || ' ' || claim_epoch FROM draft_jobs WHERE id = $1`, asked.ID); got != "succeeded 2 2" {
			t.Errorf("after %s of a lost worker the row is %s, want succeeded on the second claim", name, got)
		}
	}
}

func TestAWorkerThatLosesItsLeaseStopsWriting(t *testing.T) {
	t.Parallel()
	d := newDesk(t)
	started, stopped := make(chan struct{}), make(chan error, 1)
	w := &writer{query: func(ctx context.Context, _ tools.DraftInput, _ tools.DraftCharge) (tools.Draft, error) {
		close(started)
		<-ctx.Done()
		stopped <- ctx.Err()
		return tools.Draft{}, ctx.Err()
	}}
	jobs := d.server(w)
	d.run(jobs)
	asked := d.ask(jobs)
	<-started
	d.d.Exec(t, `UPDATE draft_jobs SET claim_epoch = claim_epoch + 1 WHERE id = $1`, asked.ID)
	if err := <-stopped; !errors.Is(err, context.Canceled) {
		t.Errorf("the worker went on: %v", err)
	}
	if job := d.until(jobs, asked.ID, drafts.StateRunning); job.Failure != nil {
		t.Errorf("the worker that lost its hold wrote %+v", job.Failure)
	}
}

func TestADraftIsTriedOnceMoreWhenTheAgentStopsAndThenFails(t *testing.T) {
	t.Parallel()
	d := newDesk(t)
	var tries atomic.Int32
	w := &writer{query: func(context.Context, tools.DraftInput, tools.DraftCharge) (tools.Draft, error) {
		if tries.Add(1) == 1 {
			return tools.Draft{}, tools.ErrDraftStopped
		}
		return tools.Draft{Query: "up"}, nil
	}}
	jobs := d.server(w)
	d.run(jobs)
	if job := d.until(jobs, d.ask(jobs).ID, drafts.StateSucceeded); job.Query.Query != "up" || tries.Load() != 2 {
		t.Errorf("after a restart of the agent the draft is %+v in %d tries", job.Query, tries.Load())
	}
	w.becomes(failing(tools.ErrDraftStopped))
	asked := d.ask(jobs)
	job := d.until(jobs, asked.ID, drafts.StateFailed)
	if *job.Failure != (drafts.Failure{Code: "agent_unavailable", Error: tools.ErrDraftStopped.Error()}) {
		t.Errorf("an agent that keeps stopping leaves %+v", job.Failure)
	}
	if got := d.text(`SELECT attempt FROM draft_jobs WHERE id = $1`, asked.ID); got != "2" {
		t.Errorf("it failed after %s attempts, want 2", got)
	}
}

func TestAWorkerTakesNothingWhileNoAgentListens(t *testing.T) {
	t.Parallel()
	d := newDesk(t)
	var listens atomic.Bool
	w := &writer{query: func(context.Context, tools.DraftInput, tools.DraftCharge) (tools.Draft, error) {
		if listens.Swap(false) {
			return tools.Draft{}, tools.ErrDraftUnavailable
		}
		return tools.Draft{Query: "up"}, nil
	}}
	jobs := d.server(w, func(c *drafts.JobsConfig) { c.Model = listener(listens.Load) })
	d.run(jobs)
	asked := d.ask(jobs)
	time.Sleep(100 * time.Millisecond)
	d.until(jobs, asked.ID, drafts.StateQueued)
	listens.Store(true)
	for listens.Load() {
		time.Sleep(time.Millisecond)
	}
	d.until(jobs, asked.ID, drafts.StateQueued)
	w.becomes(answering("up"))
	listens.Store(true)
	d.until(jobs, asked.ID, drafts.StateSucceeded)
}

func TestCancelingEndsADraftAndStillCountsItsModelCall(t *testing.T) {
	t.Parallel()
	d := newDesk(t)
	queue := listening(t, drafts.Config{Model: model})
	jobs := d.server(askingTheModel(queue))
	stop := d.run(jobs)
	asked := d.ask(jobs)
	claimed := d.claimedBy(queue)
	if err := jobs.Cancel(d.as(d.ada), asked.ID); err != nil {
		t.Fatal(err)
	}
	stop()
	if _, err := queue.Finish(t.Context(), tools.DraftReport{ID: claimed.ID, Turn: turnOf("late")}); err != nil {
		t.Fatal(err)
	}
	job := d.until(jobs, asked.ID, drafts.StateCanceled)
	if job.Query != nil || job.Failure != nil || job.FinishedAt == nil {
		t.Errorf("a canceled draft = %+v", job)
	}
	if got := d.text(`SELECT usage->>'model_calls' FROM runs`); got != "1" {
		t.Errorf("%s calls counted for a canceled draft, want 1", got)
	}
	if err := jobs.Cancel(d.as(d.ada), asked.ID); err != nil {
		t.Errorf("a second cancel = %v", err)
	}
}

func TestOnlyThePersonWhoAskedReadsOrCancelsADraft(t *testing.T) {
	t.Parallel()
	d := newDesk(t)
	jobs := d.server(answering("up"))
	asked := d.ask(jobs)
	for name, who := range map[string]auth.Principal{
		"another person":         person(auth.RoleSuperuser),
		"a key with the same id": {Kind: auth.KindServiceAccount, ID: d.ada.ID, Role: auth.RoleAdmin},
	} {
		if _, err := jobs.Read(d.as(who), asked.ID); !errors.Is(err, drafts.ErrNotFound) {
			t.Errorf("%s read the draft: %v", name, err)
		}
		if err := jobs.Cancel(d.as(who), asked.ID); !errors.Is(err, drafts.ErrNotFound) {
			t.Errorf("%s canceled the draft: %v", name, err)
		}
	}
	if _, err := jobs.Read(d.as(d.ada), "nope"); !errors.Is(err, drafts.ErrNotFound) {
		t.Errorf("a malformed id = %v", err)
	}
	if _, err := jobs.Read(d.as(auth.Principal{Kind: auth.KindUser, ID: "nobody"}), asked.ID); err == nil {
		t.Error("a caller without an id read the draft")
	}
	if _, err := jobs.QueueQuery(d.as(auth.Principal{Kind: auth.KindUser, ID: "nobody"}), tools.DraftInput{}); err == nil {
		t.Error("a caller without an id asked for a draft")
	}
	d.until(jobs, asked.ID, drafts.StateQueued)
}

func TestAPersonHasThreeDraftsInFlightAndSixtyAnHour(t *testing.T) {
	t.Parallel()
	d := newDesk(t)
	jobs := d.server(answering("up"))
	for range tools.MaxDraftsPerCaller {
		d.ask(jobs)
	}
	ask := func(p auth.Principal) error {
		_, err := jobs.QueueQuery(d.as(p), tools.DraftInput{Question: "q"})
		return err
	}
	if err := ask(d.ada); !errors.Is(err, tools.ErrDraftTooMany) || !strings.Contains(err.Error(), "3 questions in flight") {
		t.Errorf("a fourth draft = %v", err)
	}
	if err := ask(person(auth.RoleViewer)); err != nil {
		t.Errorf("another person's draft = %v", err)
	}
	if got := d.text(`SELECT calls FROM draft_query_spend WHERE principal_key = 'user:' || $1`, d.ada.ID); got != "3" {
		t.Errorf("%s questions spent, want the refused one free", got)
	}
	stop := d.run(jobs)
	for d.text(`SELECT count(*) FROM draft_jobs WHERE state <> 'succeeded'`) != "0" {
		time.Sleep(5 * time.Millisecond)
	}
	stop()
	d.d.Exec(t, `UPDATE draft_query_spend SET calls = $1`, draftbudget.MaxPerWindow)
	if err := ask(d.ada); !errors.Is(err, tools.ErrDraftTooMany) || !strings.Contains(err.Error(), "this hour allows") {
		t.Errorf("a draft past the hour's budget = %v", err)
	}
	refusal := errors.New("no such datasource")
	refused := d.server(&writer{check: refusal})
	if _, err := refused.QueueQuery(d.as(d.ada), tools.DraftInput{}); !errors.Is(err, refusal) {
		t.Errorf("a refused question = %v", err)
	}
	if _, err := refused.QueueAgent(d.as(d.ada), tools.AgentDraftInput{}); !errors.Is(err, refusal) {
		t.Errorf("a refused agent = %v", err)
	}
}

func TestADraftIsWrittenAsItsPersonWithNoMoreRoleThanTheyAskedWith(t *testing.T) {
	t.Parallel()
	d := newDesk(t)
	seen := make(chan auth.Principal, 1)
	w := &writer{query: func(ctx context.Context, _ tools.DraftInput, _ tools.DraftCharge) (tools.Draft, error) {
		p, _ := auth.FromContext(ctx)
		seen <- p
		return tools.Draft{}, nil
	}}
	for _, tc := range []struct{ now, want auth.Role }{{auth.RoleAdmin, auth.RoleEditor}, {auth.RoleViewer, auth.RoleViewer}} {
		jobs := d.server(w, func(c *drafts.JobsConfig) { c.Principals = people{role: tc.now} })
		stop := d.run(jobs)
		d.ask(jobs)
		if got := <-seen; got.Role != tc.want || got.ID != d.ada.ID {
			t.Errorf("asked as an editor and now %s: written as %+v, want %s", tc.now, got, tc.want)
		}
		stop()
	}
}

func TestADraftThatCannotBeWrittenSaysWhy(t *testing.T) {
	t.Parallel()
	d := newDesk(t)
	failing := func(err error) *writer {
		return &writer{query: func(context.Context, tools.DraftInput, tools.DraftCharge) (tools.Draft, error) {
			return tools.Draft{}, err
		}}
	}
	for name, tc := range map[string]struct {
		w    *writer
		tune func(*drafts.JobsConfig)
		want drafts.Failure
	}{
		"no answer":           {failing(&tools.CannotTranslate{Reason: "Nothing measures that."}), nil, drafts.Failure{Code: "cannot_translate", Error: "Nothing measures that."}},
		"a provider failure":  {failing(tools.ErrDraftProvider), nil, drafts.Failure{Code: "provider_error", Error: "the model provider failed"}},
		"no model":            {failing(tools.ErrDraftUnavailable), nil, drafts.Failure{Code: "agent_unavailable", Error: "No model is connected, so Ask is off."}},
		"an unexpected error": {failing(errors.New("secret")), nil, drafts.Failure{Code: "internal", Error: "internal error"}},
		"a panic":             {&writer{}, nil, drafts.Failure{Code: "internal", Error: "internal error"}},
		"an agent turned off": {answering("up"), func(c *drafts.JobsConfig) { c.On = func(context.Context) bool { return false } }, drafts.Failure{Code: "agent_off", Error: "the built-in agent is off"}},
		"a person who left":   {answering("up"), func(c *drafts.JobsConfig) { c.Principals = people{err: auth.ErrPrincipalGone} }, drafts.Failure{Code: "forbidden_role", Error: "you no longer have access"}},
		"a failed lookup":     {answering("up"), func(c *drafts.JobsConfig) { c.Principals = people{err: errors.New("down")} }, drafts.Failure{Code: "internal", Error: "internal error"}},
	} {
		tune := tc.tune
		if tune == nil {
			tune = func(*drafts.JobsConfig) {}
		}
		jobs := d.server(tc.w, tune)
		stop := d.run(jobs)
		if job := d.until(jobs, d.ask(jobs).ID, drafts.StateFailed); *job.Failure != tc.want {
			t.Errorf("%s: %+v, want %+v", name, *job.Failure, tc.want)
		}
		stop()
	}
}

func TestAnAskerWaitsForItsDraft(t *testing.T) {
	t.Parallel()
	d := newDesk(t)
	w := answering("up")
	w.agent = func(context.Context, tools.AgentDraftInput, tools.DraftCharge) (tools.AgentDraftResult, error) {
		return tools.AgentDraftResult{Existing: []tools.ExistingAgent{{Name: "Same"}}}, nil
	}
	jobs := d.server(w, func(c *drafts.JobsConfig) { c.Pace.Look = time.Hour })
	d.run(jobs)
	ctx := d.as(d.ada)
	if draft, err := jobs.AskQuery(ctx, tools.DraftInput{Question: "q"}); err != nil || draft.Query != "up" {
		t.Errorf("AskQuery = %+v, %v", draft, err)
	}
	if result, err := jobs.AskAgent(ctx, tools.AgentDraftInput{Request: "r"}); err != nil || result.Draft != nil || len(result.Existing) != 1 {
		t.Errorf("AskAgent = %+v, %v", result, err)
	}

	for _, tc := range []struct {
		err  error
		code string
	}{{tools.ErrDraftProviderAuth, "provider_auth"}, {errors.New("secret"), ""}} {
		w.query = func(context.Context, tools.DraftInput, tools.DraftCharge) (tools.Draft, error) {
			return tools.Draft{}, tc.err
		}
		w.agent = func(context.Context, tools.AgentDraftInput, tools.DraftCharge) (tools.AgentDraftResult, error) {
			return tools.AgentDraftResult{}, tc.err
		}
		_, queryErr := jobs.AskQuery(ctx, tools.DraftInput{Question: "q"})
		_, agentErr := jobs.AskAgent(ctx, tools.AgentDraftInput{Request: "r"})
		for _, err := range []error{queryErr, agentErr} {
			var ended *tools.DraftEndedError
			if errors.As(err, &ended) {
				if ended.Code != tc.code {
					t.Errorf("a failure %v was answered as %+v", tc.err, ended)
				}
			} else if tc.code != "" || err == nil || strings.Contains(err.Error(), "secret") {
				t.Errorf("a failure %v was answered as %v", tc.err, err)
			}
		}
	}

	refused := d.server(&writer{check: tools.ErrDraftNotFound})
	if _, err := refused.AskQuery(ctx, tools.DraftInput{}); !errors.Is(err, tools.ErrDraftNotFound) {
		t.Errorf("a refused question = %v", err)
	}
	if _, err := refused.AskAgent(ctx, tools.AgentDraftInput{}); !errors.Is(err, tools.ErrDraftNotFound) {
		t.Errorf("a refused agent = %v", err)
	}
}

func TestADraftWhoseAskerGoesAwayIsCanceled(t *testing.T) {
	t.Parallel()
	d := newDesk(t)
	started := make(chan struct{}, 1)
	w := &writer{query: func(ctx context.Context, _ tools.DraftInput, _ tools.DraftCharge) (tools.Draft, error) {
		started <- struct{}{}
		<-ctx.Done()
		return tools.Draft{}, ctx.Err()
	}}
	jobs := d.server(w)
	d.run(jobs)
	ask := func(ctx context.Context) chan error {
		waited := make(chan error, 1)
		go func() {
			_, err := jobs.AskQuery(ctx, tools.DraftInput{Question: "q"})
			waited <- err
		}()
		<-started
		return waited
	}
	ctx, leave := context.WithCancel(d.as(d.ada))
	waited := ask(ctx)
	leave()
	if err := <-waited; !errors.Is(err, context.Canceled) {
		t.Errorf("AskQuery = %v", err)
	}
	if got := d.text(`SELECT state FROM draft_jobs`); got != drafts.StateCanceled {
		t.Errorf("the draft is %s after its caller left, want canceled", got)
	}

	waited = ask(d.as(d.ada))
	if err := jobs.Cancel(d.as(d.ada), d.text(`SELECT id FROM draft_jobs WHERE state = 'running'`)); err != nil {
		t.Fatal(err)
	}
	if err := <-waited; !errors.Is(err, context.Canceled) {
		t.Errorf("AskQuery of a draft canceled elsewhere = %v", err)
	}
}

func agentDraft(patch func(*tools.AgentDraft)) *writer {
	return &writer{agent: func(_ context.Context, _ tools.AgentDraftInput, charge tools.DraftCharge) (tools.AgentDraftResult, error) {
		cost := 0.02
		if err := errors.Join(charge(tools.DraftUsage{InputTokens: 5}, &cost), charge(tools.DraftUsage{InputTokens: 5}, &cost)); err != nil {
			return tools.AgentDraftResult{}, err
		}
		draft := tools.AgentDraft{Number: 1, Name: "Checkout watcher"}
		if patch != nil {
			patch(&draft)
		}
		return tools.AgentDraftResult{Draft: &draft, WindowSeconds: 3600, Backtests: []tools.DraftBacktest{{TriggerIndex: 0}}}, nil
	}}
}

func TestADraftedAgentIsKeptOnTheRunThatHoldsItsCost(t *testing.T) {
	t.Parallel()
	d := newDesk(t)
	jobs := d.server(agentDraft(nil))
	d.run(jobs)
	previous := &tools.AgentDraft{Number: 3}
	asked, err := jobs.QueueAgent(d.as(d.ada), tools.AgentDraftInput{Request: "watch checkout", Previous: previous})
	if err != nil {
		t.Fatal(err)
	}
	job := d.until(jobs, asked.ID, drafts.StateSucceeded)
	if job.Request != "watch checkout" || job.Previous == nil || job.Previous.Number != 3 || job.Agent.Draft.Name != "Checkout watcher" || len(job.Agent.Backtests) != 1 {
		t.Errorf("the drafted agent = %+v", job)
	}
	if got := d.text(`SELECT (r.usage->>'cost_usd') || ' ' || (r.usage->>'model_calls') || ' ' || (o.body #>> '{agent,name}') FROM runs r JOIN run_drafts o ON o.run_id = r.id WHERE r.id = $1`, job.Agent.Draft.RunID); got != "0.04 2 Checkout watcher" {
		t.Errorf("the run holds %s", got)
	}

	d.d.Exec(t, `UPDATE run_drafts SET body = '{"agent": {"number": 2, "name": "Renamed"}}'`)
	if job = d.until(jobs, asked.ID, drafts.StateSucceeded); job.Agent.Draft.Name != "Renamed" || job.Agent.Draft.RunID == "" || len(job.Agent.Backtests) != 0 {
		t.Errorf("after an edit by hand the draft = %+v with %d backtests of the old one", job.Agent.Draft, len(job.Agent.Backtests))
	}
	d.d.Exec(t, `UPDATE run_drafts SET body = '{"agent": 7}'`)
	if _, err := jobs.Read(d.as(d.ada), asked.ID); err == nil {
		t.Error("a stored draft that is not one was read")
	}
	d.d.Exec(t, `DELETE FROM run_drafts`)
	if _, err := jobs.Read(d.as(d.ada), asked.ID); !errors.Is(err, drafts.ErrNotFound) {
		t.Errorf("a draft that went with its agent = %v", err)
	}
}

func TestADraftOfAChangeNamesItsAgentAndFailsWhenTheAgentIsGone(t *testing.T) {
	t.Parallel()
	d := newDesk(t)
	agent := uuid.NewString()
	d.d.Exec(t, `INSERT INTO agents (workspace_id, id, name, owner_kind, owner_id, instructions, cost_cap_usd, kind) VALUES ($1, $2, 'Checkout', 'user', $3, 'x', 1, 'custom')`, workspace.DefaultID, agent, uuid.NewString())
	for id, want := range map[string]string{agent: drafts.StateSucceeded, uuid.NewString(): drafts.StateFailed, "nope": drafts.StateFailed} {
		jobs := d.server(agentDraft(func(a *tools.AgentDraft) { a.Change = &tools.AgentChange{AgentID: id, BaseVersion: 4} }))
		stop := d.run(jobs)
		asked, err := jobs.QueueAgent(d.as(d.ada), tools.AgentDraftInput{Request: "spend less"})
		if err != nil {
			t.Fatal(err)
		}
		job := d.until(jobs, asked.ID, want)
		if want == drafts.StateFailed && id != "nope" && (job.Failure.Code != "not_found" || job.Failure.Error != studio.ErrNotFound.Error()) {
			t.Errorf("a change to an agent that is gone = %+v", job.Failure)
		}
		stop()
	}
	if got := d.text(`SELECT agent_id || ' ' || base_version FROM run_drafts`); got != agent+" 4" {
		t.Errorf("the kept change points at %s", got)
	}
}

func TestTheCostOfADraftIsUnknownOnceOneCallHasNoPrice(t *testing.T) {
	t.Parallel()
	d := newDesk(t)
	cost := 0.5
	w := &writer{query: func(_ context.Context, _ tools.DraftInput, charge tools.DraftCharge) (tools.Draft, error) {
		return tools.Draft{}, errors.Join(charge(tools.DraftUsage{}, &cost), charge(tools.DraftUsage{}, nil))
	}}
	jobs := d.server(w)
	d.run(jobs)
	d.until(jobs, d.ask(jobs).ID, drafts.StateSucceeded)
	if got := d.text(`SELECT coalesce(usage->>'cost_usd', 'unknown') FROM runs`); got != "unknown" {
		t.Errorf("cost = %s, want unknown", got)
	}
}

func TestTheSweepFailsDeadDraftsAndDropsOldOnes(t *testing.T) {
	t.Parallel()
	d := newDesk(t)
	jobs := d.server(answering("up"))
	spent, old, live, canceled := d.ask(jobs), d.ask(jobs), d.ask(jobs), ""
	d.d.Exec(t, `UPDATE draft_jobs SET state = 'running', attempt = 2, lease_until = now() - interval '1 second' WHERE id = $1`, spent.ID)
	d.d.Exec(t, `UPDATE draft_jobs SET created_at = now() - interval '2 hours' WHERE id = $1`, old.ID)
	if err := jobs.Sweep(d.as(d.ada)); err != nil {
		t.Fatal(err)
	}
	for _, id := range []string{spent.ID, old.ID} {
		if job := d.until(jobs, id, drafts.StateFailed); job.Failure.Code != "agent_unavailable" {
			t.Errorf("a dead draft failed as %+v", job.Failure)
		}
	}
	d.until(jobs, live.ID, drafts.StateQueued)
	canceled = d.ask(jobs).ID
	if err := jobs.Cancel(d.as(d.ada), canceled); err != nil {
		t.Fatal(err)
	}
	d.d.Exec(t, `UPDATE draft_jobs SET finished_at = now() - interval '25 hours' WHERE id = $1`, spent.ID)
	d.d.Exec(t, `UPDATE draft_jobs SET finished_at = now() - interval '23 hours' WHERE id = ANY($1::uuid[])`, "{"+old.ID+","+canceled+"}")
	if err := jobs.Sweep(d.as(d.ada)); err != nil {
		t.Fatal(err)
	}
	if _, err := jobs.Read(d.as(d.ada), spent.ID); !errors.Is(err, drafts.ErrNotFound) {
		t.Errorf("a draft finished a day ago = %v, want it gone", err)
	}
	if got := d.text(`SELECT count(*) FROM draft_jobs`); got != "3" {
		t.Errorf("%s drafts left, want the three newer ones", got)
	}
}

func TestAFinishedDraftIsAnnouncedToItsPerson(t *testing.T) {
	t.Parallel()
	d := newDesk(t)
	heard := make(chan string, 4)
	listening := make(chan struct{})
	go func() {
		_ = d.d.Listen(t.Context(), "observebase_events", func() { close(listening) }, func(payload string) { heard <- payload })
	}()
	<-listening
	jobs := d.server(answering("up"))
	d.run(jobs)
	asked := d.ask(jobs)
	var got struct{ Type, Workspace, UserID, DraftID string }
	payload := <-heard
	if err := json.Unmarshal([]byte(strings.NewReplacer("user_id", "UserID", "draft_id", "DraftID").Replace(payload)), &got); err != nil {
		t.Fatal(err)
	}
	if got.Type != "draft.finished" || got.UserID != d.ada.ID || got.DraftID != asked.ID || got.Workspace != workspace.DefaultID {
		t.Errorf("announced %s", payload)
	}
	d.until(jobs, asked.ID, drafts.StateSucceeded)
}

func TestDatabaseTroubleIsReportedAndNeverLeavesAHalfWrittenDraft(t *testing.T) {
	t.Parallel()
	for name, trouble := range map[string]string{
		"the asker's lock":     `ALTER TABLE draft_jobs RENAME TO gone`,
		"the hour's budget":    `ALTER TABLE draft_query_spend RENAME TO gone`,
		"the row of the draft": `ALTER TABLE draft_jobs ADD CONSTRAINT no_more CHECK (false) NOT VALID`,
	} {
		d := newDesk(t)
		jobs := d.server(answering("up"))
		d.d.Exec(t, trouble)
		if _, err := jobs.QueueQuery(d.as(d.ada), tools.DraftInput{}); err == nil || errors.Is(err, tools.ErrDraftTooMany) {
			t.Errorf("%s: QueueQuery = %v", name, err)
		}
	}

	for name, tc := range map[string]struct {
		w       *writer
		trouble string
	}{
		"an answer that cannot be saved": {agentDraft(nil), `ALTER TABLE draft_jobs ADD CONSTRAINT no_success CHECK (state <> 'succeeded')`},
		"an agent that cannot be kept":   {agentDraft(nil), `ALTER TABLE run_drafts RENAME TO gone`},
		"a run that cannot be made":      {agentDraft(nil), `ALTER TABLE runs ADD CONSTRAINT no_drafts CHECK (kind <> 'draft') NOT VALID`},
		"a run that cannot be made for a free agent": {&writer{agent: func(context.Context, tools.AgentDraftInput, tools.DraftCharge) (tools.AgentDraftResult, error) {
			return tools.AgentDraftResult{Draft: &tools.AgentDraft{Number: 1}}, nil
		}}, `ALTER TABLE runs ADD CONSTRAINT no_drafts CHECK (kind <> 'draft') NOT VALID`},
		"an agent that cannot be stored as JSON": {agentDraft(func(a *tools.AgentDraft) { notANumber := math.NaN(); a.CostCapUSD = studio.LimitOf(&notANumber) }), `SELECT 1`},
		"a question that is not one":             {answering("up"), `UPDATE draft_jobs SET request = '[]'`},
		"a request for an agent that is not one": {agentDraft(nil), `UPDATE draft_jobs SET request = '[]'`},
		"an agent to change that is no more":     {agentDraft(func(a *tools.AgentDraft) { a.Change = &tools.AgentChange{AgentID: uuid.NewString()} }), `ALTER TABLE agents RENAME COLUMN card_url TO gone`},
	} {
		d := newDesk(t)
		jobs := d.server(tc.w)
		var id string
		if tc.w.query != nil {
			id = d.ask(jobs).ID
		} else {
			asked, err := jobs.QueueAgent(d.as(d.ada), tools.AgentDraftInput{Request: "r"})
			if err != nil {
				t.Fatal(err)
			}
			id = asked.ID
		}
		d.d.Exec(t, tc.trouble)
		d.run(jobs)
		for d.text(`SELECT state FROM draft_jobs WHERE id = $1`, id) != drafts.StateFailed {
			time.Sleep(5 * time.Millisecond)
		}
		if got := d.text(`SELECT failure_code FROM draft_jobs WHERE id = $1`, id); got != "internal" {
			t.Errorf("%s: failed as %s", name, got)
		}
	}
}

func TestADraftThatCannotBeSettledIsLoggedAndLeftForItsLease(t *testing.T) {
	t.Parallel()
	for name, w := range map[string]*writer{"finished": answering("up"), "stopped": failing(tools.ErrDraftStopped)} {
		d := newDesk(t)
		var logged syncedLog
		jobs := d.server(w, func(c *drafts.JobsConfig) {
			c.Logger = slog.New(slog.NewTextHandler(&logged, nil))
			c.Pace.Renew = time.Hour
		})
		d.ask(jobs)
		d.d.Exec(t, `ALTER TABLE draft_jobs ADD CONSTRAINT stuck CHECK (state = 'running') NOT VALID`)
		stop := d.run(jobs)
		for !strings.Contains(logged.String(), "draft_settle_failed") {
			time.Sleep(5 * time.Millisecond)
		}
		d.d.Exec(t, `ALTER TABLE draft_jobs RENAME TO gone`)
		for !strings.Contains(logged.String(), "draft_claim_failed") {
			time.Sleep(5 * time.Millisecond)
		}
		stop()
		if got := d.text(`SELECT state FROM gone`); got != drafts.StateRunning {
			t.Errorf("%s: the draft is %s, want it left running until its lease ends", name, got)
		}
	}
}

func TestAnAnswerWhoseRowCannotBeReadAgainIsLoggedAndLeftForItsLease(t *testing.T) {
	t.Parallel()
	d := newDesk(t)
	var logged syncedLog
	jobs := d.server(&writer{query: func(context.Context, tools.DraftInput, tools.DraftCharge) (tools.Draft, error) {
		d.d.Exec(t, `ALTER TABLE draft_jobs RENAME TO gone`)
		return tools.Draft{Query: "up"}, nil
	}}, func(c *drafts.JobsConfig) {
		c.Logger = slog.New(slog.NewTextHandler(&logged, nil))
		c.Pace.Renew = time.Hour
	})
	d.ask(jobs)
	stop := d.run(jobs)
	for !strings.Contains(logged.String(), "draft_settle_failed") {
		time.Sleep(5 * time.Millisecond)
	}
	stop()
	if got := d.text(`SELECT state || ' ' || (result IS NULL) FROM gone`); got != drafts.StateRunning+" true" {
		t.Errorf("the draft is %s, want it left running with no answer until its lease ends", got)
	}
}

type syncedLog struct {
	mu sync.Mutex
	b  strings.Builder
}

func (l *syncedLog) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.b.Write(p)
}

func (l *syncedLog) String() string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.b.String()
}

func TestAClosedDatabaseIsAnErrorEverywhere(t *testing.T) {
	t.Parallel()
	d := newDesk(t)
	var charge tools.DraftCharge
	charged := make(chan struct{})
	jobs := d.server(&writer{query: func(_ context.Context, _ tools.DraftInput, c tools.DraftCharge) (tools.Draft, error) {
		charge = c
		close(charged)
		return tools.Draft{}, nil
	}})
	stop := d.run(jobs)
	asked := d.ask(jobs)
	<-charged
	d.until(jobs, asked.ID, drafts.StateSucceeded)
	stop()
	d.d.Exec(t, `UPDATE draft_jobs SET request = '[]'`)
	if _, err := jobs.Read(d.as(d.ada), asked.ID); err == nil {
		t.Error("a request that is not one was read")
	}
	ctx := d.as(d.ada)
	d.d.Exec(t, `ALTER TABLE draft_jobs RENAME TO gone`)
	if err := jobs.Sweep(ctx); err == nil {
		t.Error("a sweep without its table succeeded")
	}
	d.d.Close()
	_, queued := jobs.QueueQuery(ctx, tools.DraftInput{})
	_, read := jobs.Read(ctx, asked.ID)
	for name, err := range map[string]error{"queue": queued, "read": read, "cancel": jobs.Cancel(ctx, asked.ID), "sweep": jobs.Sweep(ctx), "charge": charge(tools.DraftUsage{}, nil)} {
		if err == nil || errors.Is(err, drafts.ErrNotFound) {
			t.Errorf("%s with the database closed = %v", name, err)
		}
	}
}

func TestTheDefaultPaceRenewsWellInsideItsLease(t *testing.T) {
	t.Parallel()
	if p := drafts.DefaultPace(); p.Lease < 3*p.Renew || p.Lifetime < 2*tools.DraftDeadline {
		t.Errorf("DefaultPace() = %+v, want room for missed renewals and two attempts", p)
	}
}

func TestAServerWritesTenDraftsAtOnce(t *testing.T) {
	t.Parallel()
	d := newDesk(t)
	goOn := make(chan struct{})
	var writing atomic.Int32
	jobs := d.server(&writer{query: func(context.Context, tools.DraftInput, tools.DraftCharge) (tools.Draft, error) {
		writing.Add(1)
		<-goOn
		return tools.Draft{}, nil
	}})
	for range 12 {
		if _, err := jobs.QueueQuery(d.as(person(auth.RoleViewer)), tools.DraftInput{Question: "q"}); err != nil {
			t.Fatal(err)
		}
	}
	stop := d.run(jobs)
	for writing.Load() < 10 {
		time.Sleep(time.Millisecond)
	}
	time.Sleep(3 * quick().Look)
	if got := d.text(`SELECT string_agg(state || ' ' || n, ', ' ORDER BY state) FROM (SELECT state, count(*) AS n FROM draft_jobs GROUP BY state) s`); got != "queued 2, running 10" {
		t.Errorf("with 12 drafts asked: %s, want 10 written and 2 waiting", got)
	}
	close(goOn)
	for d.text(`SELECT count(*) FROM draft_jobs WHERE state = 'succeeded'`) != "12" {
		time.Sleep(5 * time.Millisecond)
	}
	stop()
}

func TestADraftWhoseRowIsGoneIsNeitherChargedNorAwaited(t *testing.T) {
	t.Parallel()
	d := newDesk(t)
	refused := make(chan error, 1)
	jobs := d.server(&writer{query: func(_ context.Context, _ tools.DraftInput, charge tools.DraftCharge) (tools.Draft, error) {
		d.d.Exec(t, `DELETE FROM draft_jobs`)
		refused <- charge(tools.DraftUsage{}, nil)
		return tools.Draft{}, nil
	}})
	d.run(jobs)
	if _, err := jobs.AskQuery(d.as(d.ada), tools.DraftInput{Question: "q"}); !errors.Is(err, drafts.ErrNotFound) {
		t.Errorf("AskQuery = %v", err)
	}
	if err := <-refused; err == nil {
		t.Error("a draft with no row was charged")
	}
}

func TestAnUnreadableAgentDraftAndAFailedCancelAreErrors(t *testing.T) {
	t.Parallel()
	d := newDesk(t)
	jobs := d.server(agentDraft(nil))
	stop := d.run(jobs)
	asked, err := jobs.QueueAgent(d.as(d.ada), tools.AgentDraftInput{Request: "r"})
	if err != nil {
		t.Fatal(err)
	}
	d.until(jobs, asked.ID, drafts.StateSucceeded)
	stop()
	d.d.Exec(t, `ALTER TABLE run_drafts RENAME TO gone`)
	if _, err := jobs.Read(d.as(d.ada), asked.ID); err == nil || errors.Is(err, drafts.ErrNotFound) {
		t.Errorf("Read = %v", err)
	}
	waiting := d.ask(jobs)
	d.d.Exec(t, `ALTER TABLE draft_jobs ADD CONSTRAINT no_cancel CHECK (state <> 'canceled')`)
	if err := jobs.Cancel(d.as(d.ada), waiting.ID); err == nil || errors.Is(err, drafts.ErrNotFound) {
		t.Errorf("Cancel = %v", err)
	}
}

func TestTheReadsOfADraftAreRecordedForItsPerson(t *testing.T) {
	d := newDesk(t)
	recorder := audit.New(audit.Config{DB: d.d.DB})
	audit.Install(recorder)
	defer audit.Install(nil)
	jobs := d.server(&writer{query: func(ctx context.Context, _ tools.DraftInput, _ tools.DraftCharge) (tools.Draft, error) {
		audit.NoteQuery(ctx, audit.Query{Datasource: "prom", Text: "up"})
		return tools.Draft{}, nil
	}})
	stop := d.run(jobs)
	d.until(jobs, d.ask(jobs).ID, drafts.StateSucceeded)
	stop()
	flushed, flush := context.WithCancel(t.Context())
	flush()
	recorder.Run(flushed)
	if got := d.text(`SELECT action || ' ' || actor_id || ' ' || actor_role || ' ' || tool || ' ' || outcome FROM audit_events`); got != "query.run "+d.ada.ID+" editor draft_query success" {
		t.Errorf("recorded %s", got)
	}
}
