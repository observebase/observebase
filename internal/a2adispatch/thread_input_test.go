package a2adispatch

import (
	"context"
	"encoding/json"
	"net/url"
	"slices"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgtype"

	"github.com/observebase/observebase/internal/a2a"
	"github.com/observebase/observebase/internal/a2a/a2atest"
	"github.com/observebase/observebase/internal/anchor"
	"github.com/observebase/observebase/internal/annotations"
	"github.com/observebase/observebase/internal/auth"
	"github.com/observebase/observebase/internal/conversations"
	"github.com/observebase/observebase/internal/dashboards"
	"github.com/observebase/observebase/internal/datasource"
	"github.com/observebase/observebase/internal/folders"
	"github.com/observebase/observebase/internal/knowledge"
	"github.com/observebase/observebase/internal/links"
	"github.com/observebase/observebase/internal/observations"
	"github.com/observebase/observebase/internal/proposals"
	"github.com/observebase/observebase/internal/queryproxy"
	"github.com/observebase/observebase/internal/revisions"
	"github.com/observebase/observebase/pkg/spec"
)

type emptyFreezer struct{}

func (emptyFreezer) Freeze(context.Context, auth.Principal, *spec.Dashboard, string, time.Time, time.Time) (observations.Frozen, error) {
	return observations.Frozen{Data: json.RawMessage(`{"frames":[]}`)}, nil
}

type everyoneMayRun struct{}

func (everyoneMayRun) MayRunA2A(context.Context, auth.Principal, pgtype.UUID) (bool, error) {
	return true, nil
}

func (everyoneMayRun) A2ARunScope(_ context.Context, _ auth.Principal, id pgtype.UUID) (revisions.AgentScope, bool, error) {
	return revisions.AgentScope{ID: id.String(), Name: "Pager bot", CostCapUSD: 1, A2A: true}, true, nil
}

type commentWorld struct {
	*world
	dash     *dashboards.Service
	obs      *observations.Service
	comments *conversations.Service
	asks     *conversations.Asks
	by       auth.Principal
}

func (w *world) withComments() *commentWorld {
	w.t.Helper()
	logger := w.logger
	registry, err := datasource.NewRegistry(logger)
	if err != nil {
		w.t.Fatal(err)
	}
	w.t.Cleanup(func() { _ = registry.Close() })
	access := folders.NewAccess(w.d.DB)
	dash := dashboards.New(w.d.DB, queryproxy.NewRunner(registry, logger), access, logger)
	ann := annotations.New(w.d.DB, access, annotations.WithPanels(dash))
	obs := observations.New(w.d.DB, access, emptyFreezer{}, links.NewBase(&url.URL{Scheme: "https", Host: "observebase.example"}, nil, false), logger,
		observations.WithOutputs(dash, ann), observations.WithPlacement(dash.Placement()))
	props := proposals.New(w.d.DB, access, dash, knowledge.New(w.d.DB, access), logger)
	dash.SetProposer(props.Propose)
	svc := conversations.NewService(w.d.DB, access, dash, ann, obs, props)
	svc.A2AAgentsWith(everyoneMayRun{})
	starter := revisions.NewService(w.d.DB, logger, revisions.WithAccess(access), revisions.WithConversations(conversations.NewRuns()))
	starter.A2ARunnersWith(everyoneMayRun{})
	by := w.owner
	by.Role = auth.RoleAdmin
	return &commentWorld{world: w, dash: dash, obs: obs, comments: svc, asks: conversations.NewAsks(svc, starter), by: by}
}

func (c *commentWorld) ctx() context.Context {
	return datasource.WithAccess(auth.WithPrincipal(c.t.Context(), c.by), datasource.Access{By: c.by})
}

func (c *commentWorld) general() pgtype.UUID {
	c.t.Helper()
	var id pgtype.UUID
	if err := c.d.SQLDB(c.t).QueryRowContext(c.t.Context(), `SELECT general_folder_id()`).Scan(&id); err != nil {
		c.t.Fatal(err)
	}
	return id
}

func (c *commentWorld) mention() string {
	return "@[Pager bot](agent:" + c.agent.String() + ") why is checkout slow?"
}

func (c *commentWorld) open(in conversations.OpenInput) (conversations.Sent, pgtype.UUID) {
	c.t.Helper()
	in.Body = c.mention()
	sent, err := c.asks.OpenThread(c.ctx(), c.by, in, conversations.ToAuto)
	if err != nil {
		c.t.Fatal(err)
	}
	if sent.Run == nil {
		c.t.Fatalf("the mention started no run: %+v", sent.Refusal)
	}
	var run pgtype.UUID
	if err := run.Scan(sent.Run.ID); err != nil {
		c.t.Fatal(err)
	}
	return sent, run
}

func (c *commentWorld) observationWithABlock() (observations.Observation, string) {
	c.t.Helper()
	o, err := c.obs.Create(c.ctx(), c.by, observations.CreateInput{FolderID: c.general(), Title: "Outage", Blocks: []observations.BlockInput{
		{Kind: observations.KindText, Body: json.RawMessage(`{"markdown":"checkout failed"}`)},
	}})
	if err != nil {
		c.t.Fatal(err)
	}
	return o, o.Blocks[0].ID
}

func (c *commentWorld) blockThread(o observations.Observation, block string) conversations.OpenInput {
	return conversations.OpenInput{
		Target:  conversations.Target{Kind: conversations.KindObservation, ID: parseID(c.t, o.ID)},
		BlockID: &block,
		Anchor:  &anchor.Anchor{Kind: anchor.Text, Pos: anchor.Pos{X: 0.5, Y: 0.5}, Quote: "checkout"},
	}
}

func parseID(t *testing.T, raw string) pgtype.UUID {
	t.Helper()
	var id pgtype.UUID
	if err := id.Scan(raw); err != nil {
		t.Fatal(err)
	}
	return id
}

func (c *commentWorld) requireQuestionPosted(thread pgtype.UUID) {
	c.t.Helper()
	var message pgtype.UUID
	if err := c.d.SQLDB(c.t).QueryRowContext(c.t.Context(), `SELECT id FROM messages WHERE thread_id = $1 AND body = $2`, thread, question).Scan(&message); err != nil {
		c.t.Fatalf("the agent's question is not in the thread: %v", err)
	}
	if n := c.count(`SELECT count(*) FROM activity WHERE type = 'thread.replied' AND target_id = $1 AND data ->> 'message_id' = $2`, thread, message.String()); n != 1 {
		c.t.Errorf("thread.replied written %d times for the question, want 1", n)
	}
}

func TestAnA2AAgentAsksInADashboardCommentThreadAndParksItsRun(t *testing.T) {
	t.Parallel()
	w := newWorld(t, a2atest.Script{States: []a2a.State{a2a.StateWorking, a2a.StateInputRequired}, Question: question})
	c := w.withComments()
	board, _, err := c.dash.Create(c.ctx(), c.by, c.general(), []byte(`{"specVersion":"0","title":"Checkout","time":{"from":"now-1h","to":"now"},"panels":[{"id":"note","type":"text","gridPos":{"x":0,"y":0,"w":12,"h":4},"content":"hello"}]}`), "")
	if err != nil {
		t.Fatal(err)
	}
	sent, run := c.open(conversations.OpenInput{Target: conversations.Target{Kind: conversations.KindDashboard, ID: parseID(t, board.ID)}})

	if got := w.until(run, revisions.StateInputRequired); got.State != string(revisions.StateInputRequired) {
		t.Fatalf("run %s (%s), want it parked", got.State, got.Error.String)
	}
	c.requireQuestionPosted(parseID(t, sent.Thread.ID))
}

func TestAnA2AAgentAsksInAnObservationsBlockThreadAndInAMainMessagesThread(t *testing.T) {
	t.Parallel()
	w := newWorld(t, a2atest.Script{States: []a2a.State{a2a.StateWorking, a2a.StateInputRequired}, Question: question})
	c := w.withComments()
	o, block := c.observationWithABlock()
	mainSent, mainRun := c.open(conversations.OpenInput{Target: conversations.Target{Kind: conversations.KindObservation, ID: parseID(t, o.ID)}})
	blockSent, blockRun := c.open(c.blockThread(o, block))

	for name, asked := range map[string]struct {
		sent conversations.Sent
		run  pgtype.UUID
	}{"main message": {mainSent, mainRun}, "block": {blockSent, blockRun}} {
		if got := w.until(asked.run, revisions.StateInputRequired); got.State != string(revisions.StateInputRequired) {
			t.Fatalf("%s thread run %s (%s), want it parked", name, got.State, got.Error.String)
		}
		c.requireQuestionPosted(parseID(t, asked.sent.Thread.ID))
	}
	read, err := c.comments.List(c.ctx(), c.by, conversations.ListQuery{Target: conversations.Target{Kind: conversations.KindObservation, ID: parseID(t, o.ID)}, Limit: 50})
	if err != nil {
		t.Fatal(err)
	}
	if !slices.ContainsFunc(read.Messages, func(m conversations.Message) bool { return m.ThreadID == mainSent.Thread.ID && m.Body == question }) {
		t.Errorf("the discussion does not show the question: %+v", read.Messages)
	}
}
