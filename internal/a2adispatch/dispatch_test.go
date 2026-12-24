package a2adispatch

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/observebase/observebase/api/apitest"
	"github.com/observebase/observebase/internal/a2a"
	"github.com/observebase/observebase/internal/a2a/a2atest"
	"github.com/observebase/observebase/internal/agent/tools"
	"github.com/observebase/observebase/internal/auth"
	"github.com/observebase/observebase/internal/claims"
	"github.com/observebase/observebase/internal/conversations"
	"github.com/observebase/observebase/internal/dashboards"
	"github.com/observebase/observebase/internal/datasource"
	"github.com/observebase/observebase/internal/db"
	"github.com/observebase/observebase/internal/db/dbsqlc"
	"github.com/observebase/observebase/internal/db/dbtest"
	"github.com/observebase/observebase/internal/egress"
	"github.com/observebase/observebase/internal/egress/domains"
	"github.com/observebase/observebase/internal/egress/egresstest"
	"github.com/observebase/observebase/internal/folders"
	"github.com/observebase/observebase/internal/links"
	"github.com/observebase/observebase/internal/llm/catalogue"
	"github.com/observebase/observebase/internal/logtest"
	"github.com/observebase/observebase/internal/queryproxy"
	"github.com/observebase/observebase/internal/revisions"
	"github.com/observebase/observebase/internal/runsession"
	"github.com/observebase/observebase/internal/studio"
	"github.com/observebase/observebase/internal/workspace"
)

func TestMain(m *testing.M) { os.Exit(dbtest.Main(m)) }

const secret = "a2a-bearer-secret" //nolint:gosec // a test credential

type allowHosts []string

func (a allowHosts) Allowed(context.Context) (domains.List, error) {
	var list domains.List
	for _, h := range a {
		p, err := domains.ParsePattern(h)
		if err != nil {
			return nil, err
		}
		list = append(list, p)
	}
	return list, nil
}

type agents struct {
	d     *dbtest.Database
	t     *testing.T
	auth  a2a.Auth
	mu    sync.Mutex
	moved []bool
}

func (a *agents) A2AAuth(context.Context, dbsqlc.Agent) (a2a.Auth, error) { return a.auth, nil }

func (a *agents) SetReachable(_ context.Context, id pgtype.UUID, reachable bool) error {
	a.mu.Lock()
	a.moved = append(a.moved, reachable)
	a.mu.Unlock()
	from, to := "active", "unreachable"
	if reachable {
		from, to = to, from
	}
	a.d.Exec(a.t, `UPDATE agents SET state = $1, updated_at = clock_timestamp() WHERE id = $2 AND state = $3`, to, id, from)
	return nil
}

type finisher struct{ runs *revisions.Service }

func (f finisher) Finish(ctx context.Context, req revisions.Request, in tools.RunFinish) (tools.RunFinished, error) {
	id, err := pgtypeUUID(req.ID)
	if err != nil {
		return tools.RunFinished{}, err
	}
	row, err := f.runs.GetByID(ctx, id)
	if err != nil {
		return tools.RunFinished{}, err
	}
	ending := revisions.Ending{}
	if in.Outcome == string(revisions.StateFailed) {
		ending = revisions.Ending{Failure: revisions.FailureAgentFailed, Message: in.Message}
	}
	ended, err := f.runs.End(ctx, row, ending)
	return tools.RunFinished{State: ended.State}, err
}

func pgtypeUUID(s string) (pgtype.UUID, error) {
	var id pgtype.UUID
	return id, id.Scan(s)
}

type world struct {
	t      *testing.T
	d      *dbtest.Database
	runs   *revisions.Service
	claims *claims.Service
	agents *agents
	fake   *a2atest.Agent
	out    *egress.Client
	disp   *Dispatcher
	owner  auth.Principal
	agent  pgtype.UUID

	logs     *logtest.Capture
	logger   *slog.Logger
	finisher Finisher
	public   *url.URL
	served   *workspace.Served

	mu     sync.Mutex
	now    time.Time
	onCall func()
	refuse func(method string) bool
	drops  []context.CancelFunc
	broken func(http.ResponseWriter, *http.Request)

	streamed []context.Context
}

func newWorld(t *testing.T, script a2atest.Script, allow ...string) *world {
	t.Helper()
	d := dbtest.New(t)
	logger, logs := logtest.New()
	principals, err := auth.New(auth.Config{PublicURL: &url.URL{Scheme: "https", Host: "observebase.example"}, IssuerURL: "https://idp.example"}, d.Queries(), logger)
	if err != nil {
		t.Fatal(err)
	}
	models := catalogue.New(catalogue.Input{Provider: "anthropic", Models: []string{"claude"}, Efforts: []string{"medium"}, Effort: "medium", QuestionEffort: "medium"})
	runs := revisions.NewService(d.DB, logger, revisions.WithPrincipals(principals), revisions.WithAccess(folders.NewAccess(d.DB)), revisions.WithConversations(conversations.NewRuns()), revisions.WithBuiltInAgentWhen(func(context.Context) bool { return true }), revisions.WithClaimSweepEvery(0), revisions.WithCatalogue(models))
	fake := a2atest.New(t, script)
	if allow == nil {
		allow = []string{a2atest.Host}
	}
	w := &world{t: t, d: d, runs: runs, fake: fake, logs: logs, logger: logger, finisher: finisher{runs: runs}, now: time.Now()}
	w.serve(workspace.Default())
	w.out = egresstest.NewClient(t, allowHosts(allow), http.HandlerFunc(func(rw http.ResponseWriter, r *http.Request) {
		if r.URL.Path == a2atest.JSONRPCPath && w.refused(rw, r) {
			return
		}
		r = w.droppable(r)
		w.mu.Lock()
		broken := w.broken
		w.mu.Unlock()
		if r.URL.Path == a2atest.JSONRPCPath && broken != nil {
			broken(rw, r)
			return
		}
		w.mu.Lock()
		hook := w.onCall
		w.onCall = nil
		w.mu.Unlock()
		if hook != nil && (r.URL.Path == a2atest.JSONRPCPath || strings.HasPrefix(r.URL.Path, a2atest.RESTPath+"/")) {
			hook()
		}
		fake.ServeHTTP(rw, r)
	}), a2atest.Host)
	w.agents = &agents{d: d, t: t}
	if script.Bearer != "" {
		w.agents.auth = a2a.Auth{Kind: a2a.AuthBearer, Secret: script.Bearer}
	}
	w.rebuild()
	w.owner = w.user("Ada")
	w.agent = w.addAgent(workspace.Default())
	return w
}

func (w *world) serve(ws ...workspace.Workspace) {
	w.served = workspace.NewServed(ws...)
	w.claims = claims.New(claims.Config{DB: w.d.DB, Runs: w.runs, Listen: w.d.Listen, Served: w.served, Links: links.NewBase(&url.URL{Scheme: "https", Host: "observebase.example"}, nil, false), InstanceID: "server-1", Logger: w.logger})
}

func (w *world) addAgent(in workspace.Workspace) pgtype.UUID {
	w.t.Helper()
	var id pgtype.UUID
	if err := w.d.SQLDB(w.t).QueryRowContext(w.t.Context(), `INSERT INTO agents (workspace_id, name, owner_kind, owner_id, instructions, cost_cap_usd, protocol, card_url, endpoint_url, card, allow_private, auth_kind, kind)
		VALUES ($1, 'Pager bot', 'user', $2, '', 1, 'a2a', $3, $4, $5, true, $6, 'a2a') RETURNING id`,
		in.ID, w.owner.ID, w.fake.CardURL(), "https://"+a2atest.Host+a2atest.JSONRPCPath, mustJSON(w.t, w.fake.Card("https://"+a2atest.Host)), pgtype.Text{String: string(w.agents.auth.Kind), Valid: w.agents.auth.Kind != ""}).Scan(&id); err != nil {
		w.t.Fatal(err)
	}
	return id
}

func (w *world) withWorkspace() (workspace.Workspace, pgtype.UUID) {
	w.t.Helper()
	b := workspace.Workspace{ID: uuid.New()}
	w.d.Exec(w.t, `INSERT INTO workspaces (id, slug, name) VALUES ($1, $2, 'B')`, b.ID, "b-"+b.ID.String()[:8])
	w.d.Exec(w.t, `INSERT INTO folders (workspace_id, title, general) VALUES ($1, 'General', true)`, b.ID)
	w.d.Exec(w.t, `INSERT INTO workspace_members (workspace_id, user_id, role) SELECT $1, user_id, role FROM workspace_members WHERE workspace_id = $2`, b.ID, workspace.DefaultID)
	w.serve(workspace.Default(), b)
	w.rebuild()
	return b, w.addAgent(b)
}

func (w *world) rebuild() {
	w.mu.Lock()
	defer w.mu.Unlock()
	w.disp = New(Config{DB: w.d.DB, Claims: w.claims, Runs: w.runs, Agents: w.agents, Finisher: w.finisher, Egress: w.out, PublicURL: w.public, Logger: w.logger, Now: w.clock})
	w.t.Cleanup(w.disp.Close)
}

func (w *world) dispatcher() *Dispatcher {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.disp
}

func (w *world) refused(rw http.ResponseWriter, r *http.Request) bool {
	w.mu.Lock()
	refuse := w.refuse
	w.mu.Unlock()
	if refuse == nil {
		return false
	}
	body, err := io.ReadAll(r.Body)
	if err != nil {
		w.t.Error(err)
		return false
	}
	r.Body = io.NopCloser(bytes.NewReader(body))
	var call struct {
		ID     json.RawMessage `json:"id"`
		Method string          `json:"method"`
	}
	if err := json.Unmarshal(body, &call); err != nil || !refuse(call.Method) {
		return false
	}
	rw.Header().Set("Content-Type", "application/json")
	_, _ = fmt.Fprintf(rw, `{"jsonrpc":"2.0","id":%s,"error":{"code":-32603,"message":"busy"}}`, call.ID)
	return true
}

func (w *world) refuseCalls(refuse func(method string) bool) {
	w.mu.Lock()
	w.refuse = refuse
	w.mu.Unlock()
}

func (w *world) withSessions() {
	w.t.Helper()
	logger, _ := logtest.New()
	registry, err := datasource.NewRegistry(logger)
	if err != nil {
		w.t.Fatal(err)
	}
	dash := dashboards.New(w.d.DB, queryproxy.NewRunner(registry, logger), folders.NewAccess(w.d.DB), logger)
	w.finisher = runsession.New(runsession.Config{DB: w.d.DB, Runs: w.runs, Claims: w.claims, Builds: dash, Dashboards: dash, Statuses: registry, Datasources: registry, Steps: w.claims, Logger: logger})
	w.rebuild()
}

func (w *world) agentRow() dbsqlc.Agent {
	w.t.Helper()
	rows, err := w.d.Queries().ListA2AAgents(w.t.Context())
	if err != nil || len(rows) != 1 {
		w.t.Fatalf("A2A agents: %d, %v", len(rows), err)
	}
	return rows[0]
}

func (w *world) leaseUntil(id pgtype.UUID) time.Time {
	w.t.Helper()
	var until time.Time
	if err := w.d.SQLDB(w.t).QueryRowContext(w.t.Context(), `SELECT lease_until FROM runs WHERE id = $1`, id).Scan(&until); err != nil {
		w.t.Fatal(err)
	}
	return until
}

func (w *world) tokens(id pgtype.UUID) int {
	w.t.Helper()
	var n int
	if err := w.d.SQLDB(w.t).QueryRowContext(w.t.Context(), `SELECT count(*) FROM run_tokens WHERE run_id = $1`, id).Scan(&n); err != nil {
		w.t.Fatal(err)
	}
	return n
}

func (w *world) waitForNoTokens(id pgtype.UUID) {
	w.t.Helper()
	eventually(w.t, "the ended run's tokens to be revoked", func() bool { return w.tokens(id) == 0 })
}

func (w *world) clock() time.Time {
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.now
}

func (w *world) later() {
	w.mu.Lock()
	w.now = w.now.Add(PollEvery)
	w.mu.Unlock()
}

func (w *world) user(name string) auth.Principal {
	w.t.Helper()
	row, err := w.d.Queries().UpsertUser(w.t.Context(), dbsqlc.UpsertUserParams{OidcIssuer: "https://idp.example", OidcSubject: name, Email: strings.ToLower(name) + "@example.com", Name: name})
	if err != nil {
		w.t.Fatal(err)
	}
	w.d.Exec(w.t, `INSERT INTO workspace_members (workspace_id, user_id, role) SELECT id, $1, 'editor' FROM workspaces ON CONFLICT (workspace_id, user_id) DO UPDATE SET role = EXCLUDED.role`, row.ID)
	return auth.Principal{Kind: auth.KindUser, ID: row.ID.String(), Name: name, Email: row.Email, Role: auth.RoleEditor}
}

func (w *world) ask(by auth.Principal, prompt string) revisions.Run {
	w.t.Helper()
	return w.askIn(w.t.Context(), w.agent, by, prompt)
}

func (w *world) askIn(ctx context.Context, agent pgtype.UUID, by auth.Principal, prompt string) revisions.Run {
	w.t.Helper()
	ctx = revisions.WithAgent(ctx, revisions.AgentScope{ID: agent.String(), Name: "Pager bot", CostCapUSD: 1, A2A: true})
	started, err := w.runs.Start(ctx, by, revisions.StartRequest{Prompt: &prompt})
	if err != nil {
		w.t.Fatal(err)
	}
	return started.Run
}

func (w *world) pass() {
	w.t.Helper()
	if err := w.dispatcher().Pass(w.t.Context()); err != nil {
		w.t.Fatal(err)
	}
}

func (w *world) state(id pgtype.UUID) revisions.Run {
	w.t.Helper()
	row, err := w.runs.GetByID(w.t.Context(), id)
	if err != nil {
		w.t.Fatal(err)
	}
	return row
}

func (w *world) settled(id pgtype.UUID) revisions.Run {
	w.t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for {
		w.later()
		w.pass()
		row := w.state(id)
		if revisions.State(row.State).Terminal() || time.Now().After(deadline) {
			return row
		}
		time.Sleep(20 * time.Millisecond)
	}
}

func (w *world) agentState() string {
	w.t.Helper()
	var state string
	if err := w.d.SQLDB(w.t).QueryRowContext(w.t.Context(), `SELECT state FROM agents WHERE id = $1`, w.agent).Scan(&state); err != nil {
		w.t.Fatal(err)
	}
	return state
}

func (w *world) taskOf(run revisions.Run) string {
	w.t.Helper()
	rec, err := w.disp.taskOf(w.t.Context(), w.state(run.ID))
	if err != nil {
		w.t.Fatal(err)
	}
	return rec.TaskID
}

func (w *world) saveFinding(run revisions.Run) {
	w.t.Helper()
	w.d.Exec(w.t, `INSERT INTO answers (workspace_id, answer_id, run_id, title, markdown, time_from, time_to, created_by_kind, created_by_id, created_by_name)
		SELECT workspace_id, id, id, 'Slow checkout', 'The cache is cold.', now() - interval '1 hour', now(), 'user', $2::uuid, 'Ada' FROM runs WHERE id = $1`, run.ID, run.RequestedByID)
}

func (w *world) dialFake() a2a.Agent {
	w.t.Helper()
	card, err := a2a.ParseCard(mustJSON(w.t, w.fake.Card("https://"+a2atest.Host)), true)
	if err != nil {
		w.t.Fatal(err)
	}
	agent, err := a2a.Dial(w.t.Context(), w.out, card, a2a.Options{Auth: w.agents.auth, Reach: egress.ReachPrivate})
	if err != nil {
		w.t.Fatal(err)
	}
	return agent
}

func mustJSON(t *testing.T, v any) []byte {
	t.Helper()
	raw, err := json.Marshal(v)
	if err != nil {
		t.Fatal(err)
	}
	return raw
}

func TestAnA2AAgentIsHandedItsRunWithTheThreadTheCauseTheInputAndASession(t *testing.T) {
	t.Parallel()
	w := newWorld(t, a2atest.Script{States: []a2a.State{a2a.StateWorking}, Bearer: secret})
	run := w.ask(w.owner, "Why is checkout slow?")
	w.pass()

	got := w.fake.Received()
	if len(got) != 1 {
		t.Fatalf("the agent received %d messages", len(got))
	}
	held := w.state(run.ID)
	if held.State != string(revisions.StateRunning) || got[0].ContextID != threadOf(held) || got[0].Text != "Why is checkout slow?" {
		t.Errorf("run %s; message context %q, text %q", held.State, got[0].ContextID, got[0].Text)
	}
	var input map[string]any
	if err := json.Unmarshal(got[0].Data[a2a.SchemaRunInput], &input); err != nil {
		t.Fatal(err)
	}
	if err := apitest.Load(t).Components.Schemas["RunInputV1"].Value.VisitJSON(input); err != nil {
		t.Errorf("the run input breaks the contract: %v", err)
	}
	if input["run"].(map[string]any)["id"] != run.ID.String() || input["layers"].(map[string]any)["definition"].(map[string]any)["kind"] != "a2a" {
		t.Errorf("run input %v", input)
	}
	var session a2a.Session
	if err := json.Unmarshal(got[0].Data[a2a.SchemaMCPSession], &session); err != nil {
		t.Fatal(err)
	}
	access, found, err := w.claims.Authenticate(t.Context(), "Bearer "+session.Token)
	if err != nil || !found || access.Request.ID != run.ID.String() || session.URL != "https://observebase.example/mcp" || session.ExpiresAt.IsZero() {
		t.Errorf("session %s with expiry %v authenticates as %+v, %v, %v", session.URL, session.ExpiresAt, access.Request, found, err)
	}
	if w.taskOf(run) == "" {
		t.Error("the run keeps no task")
	}
	for _, r := range w.fake.Requests() {
		if r.Path == a2atest.JSONRPCPath && r.Header.Get("Authorization") != "Bearer "+secret {
			t.Errorf("a call without the agent's credential: %v", r.Header)
		}
	}
}

func TestEachTaskStateMovesTheRun(t *testing.T) {
	t.Parallel()
	for _, c := range []struct {
		name     string
		script   a2atest.Script
		saved    bool
		sessions bool
		state    revisions.State
		failure  revisions.FailureCode
		message  string
		canceled bool
	}{
		{name: "working", script: a2atest.Script{States: []a2a.State{a2a.StateWorking}}, state: revisions.StateRunning},
		{name: "auth required", script: a2atest.Script{States: []a2a.State{a2a.StateAuthRequired}}, state: revisions.StateFailed, failure: revisions.FailureA2AAuthRequired, canceled: true},
		{name: "completed with a finding", script: a2atest.Script{States: []a2a.State{a2a.StateWorking, a2a.StateCompleted}}, saved: true, state: revisions.StateSucceeded},
		{name: "completed with a finding through the run session", script: a2atest.Script{States: []a2a.State{a2a.StateWorking, a2a.StateCompleted}}, saved: true, sessions: true, state: revisions.StateSucceeded},
		{name: "completed with nothing saved", script: a2atest.Script{States: []a2a.State{a2a.StateWorking, a2a.StateCompleted}}, state: revisions.StateFailed, failure: revisions.FailureNoToolCall},
		{name: "failed", script: a2atest.Script{States: []a2a.State{a2a.StateFailed}, Message: "the database is down"}, state: revisions.StateFailed, failure: revisions.FailureAgentFailed, message: "the database is down"},
		{name: "rejected", script: a2atest.Script{States: []a2a.State{a2a.StateRejected}}, state: revisions.StateFailed, failure: revisions.FailureAgentFailed, message: messageAgentRejected},
		{name: "canceled by the agent", script: a2atest.Script{States: []a2a.State{a2a.StateCanceled}}, state: revisions.StateFailed, failure: revisions.FailureAgentFailed, message: messageAgentCanceled},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			w := newWorld(t, c.script)
			if c.sessions {
				w.withSessions()
			}
			run := w.ask(w.owner, "Why is checkout slow?")
			if c.saved {
				w.onCall = func() { w.saveFinding(run) }
			}
			w.pass()
			var got revisions.Run
			if c.state == revisions.StateRunning {
				for range 3 {
					w.d.Exec(t, `UPDATE runs SET lease_until = clock_timestamp() + interval '5 seconds' WHERE id = $1`, run.ID)
					w.later()
					w.pass()
					if until := w.leaseUntil(run.ID); !until.After(time.Now().Add(30 * time.Second)) {
						t.Errorf("lease until %v after a poll, want renewed", until)
					}
				}
				got = w.state(run.ID)
			} else {
				got = w.settled(run.ID)
			}
			if got.State != string(c.state) || got.FailureCode.String != string(c.failure) {
				t.Errorf("run %s with failure %q, want %s %q", got.State, got.FailureCode.String, c.state, c.failure)
			}
			if c.message != "" && got.Error.String != c.message {
				t.Errorf("message %q, want %q", got.Error.String, c.message)
			}
			if c.canceled {
				if task, err := w.dialFake().Get(t.Context(), w.taskOf(run)); err != nil || task.State != a2a.StateCanceled {
					t.Errorf("task %s, %v; want canceled", task.State, err)
				}
			}
			if c.sessions {
				w.waitForNoTokens(run.ID)
			}
		})
	}
}

func TestAnAgentThatCannotBeReachedIsMarkedAndItsRunHandedBack(t *testing.T) {
	t.Parallel()
	w := newWorld(t, a2atest.Script{States: []a2a.State{a2a.StateWorking}}, "elsewhere.example")
	run := w.ask(w.owner, "Why is checkout slow?")
	w.pass()
	if got := w.state(run.ID); got.State != string(revisions.StateQueued) || w.agentState() != string(studio.StateUnreachable) {
		t.Fatalf("run %s, agent %s; want the run queued again and the agent unreachable", got.State, w.agentState())
	}
	if _, found, err := w.claims.Take(t.Context(), claimerOf(dbsqlc.Agent{ID: w.agent})); found || err == nil {
		t.Errorf("an unreachable agent took a run: %v, %v", found, err)
	}

	back := New(Config{DB: w.d.DB, Claims: w.claims, Runs: w.runs, Agents: w.agents, Finisher: finisher{runs: w.runs}, Egress: w.fake.Serve(t, allowHosts{a2atest.Host}), Now: w.clock})
	if err := back.Pass(t.Context()); err != nil {
		t.Fatal(err)
	}
	if w.agentState() != string(studio.StateActive) {
		t.Fatalf("an agent that answers its card again is %s", w.agentState())
	}
	if err := back.Pass(t.Context()); err != nil {
		t.Fatal(err)
	}
	if got := w.state(run.ID); got.State != string(revisions.StateRunning) || len(w.fake.Received()) != 1 {
		t.Errorf("run %s after the agent answered, %d messages", got.State, len(w.fake.Received()))
	}
}

func TestAnAgentThatAnswersAboutItsTaskIsReachableAgain(t *testing.T) {
	t.Parallel()
	w := newWorld(t, a2atest.Script{States: []a2a.State{a2a.StateWorking}})
	run := w.ask(w.owner, "Why is checkout slow?")
	w.pass()
	w.d.Exec(t, `UPDATE agents SET state = 'unreachable', updated_at = clock_timestamp() WHERE id = $1`, w.agent)
	w.later()
	w.pass()
	if w.agentState() != string(studio.StateActive) || w.state(run.ID).State != string(revisions.StateRunning) {
		t.Errorf("agent %s, run %s", w.agentState(), w.state(run.ID).State)
	}
}

func TestRefusedCredentialsEndTheRun(t *testing.T) {
	t.Parallel()
	w := newWorld(t, a2atest.Script{States: []a2a.State{a2a.StateWorking}, Bearer: secret})
	w.agents.auth.Secret = "wrong"
	run := w.ask(w.owner, "Why is checkout slow?")
	w.pass()
	if got := w.state(run.ID); got.State != string(revisions.StateFailed) || got.FailureCode.String != string(revisions.FailureA2AAuthRequired) || w.agentState() != string(studio.StateActive) {
		t.Errorf("run %s %q, agent %s", got.State, got.FailureCode.String, w.agentState())
	}
}

func TestTwoPassesAtOnceHandARunOverOnce(t *testing.T) {
	t.Parallel()
	w := newWorld(t, a2atest.Script{States: []a2a.State{a2a.StateWorking}})
	run := w.ask(w.owner, "Why is checkout slow?")
	other := New(Config{DB: w.d.DB, Claims: w.claims, Runs: w.runs, Agents: w.agents, Finisher: finisher{runs: w.runs}, Egress: w.out, Now: w.clock})
	var wg sync.WaitGroup
	for _, d := range []*Dispatcher{w.disp, other} {
		wg.Go(func() {
			if err := d.Pass(t.Context()); err != nil {
				t.Error(err)
			}
		})
	}
	wg.Wait()
	if got := w.state(run.ID); len(w.fake.Received()) != 1 || got.ClaimEpoch != 1 {
		t.Errorf("%d messages, claim epoch %d", len(w.fake.Received()), got.ClaimEpoch)
	}
}

func TestAUsersCancelCancelsTheTask(t *testing.T) {
	t.Parallel()
	w := newWorld(t, a2atest.Script{States: []a2a.State{a2a.StateWorking}})
	run := w.ask(w.owner, "Why is checkout slow?")
	w.pass()
	task := w.taskOf(run)
	if _, err := w.runs.Cancel(t.Context(), run.ID, w.owner); err != nil {
		t.Fatal(err)
	}
	w.later()
	w.pass()
	if got := w.state(run.ID); got.State != string(revisions.StateCanceled) {
		t.Errorf("run %s, want canceled", got.State)
	}
	if got, err := w.dialFake().Get(t.Context(), task); err != nil || got.State != a2a.StateCanceled {
		t.Errorf("task %s, %v; want canceled", got.State, err)
	}
}

func TestAnEleventhRunWaitsForOneOfTen(t *testing.T) {
	t.Parallel()
	w := newWorld(t, a2atest.Script{States: []a2a.State{a2a.StateWorking}})
	ids := make([]pgtype.UUID, revisions.MaxA2AInFlight+1)
	for i := range ids {
		ids[i] = w.ask(w.user(fmt.Sprintf("Asker %d", i/3)), "Why is checkout slow?").ID
	}
	w.pass()
	if got := len(w.fake.Received()); got != revisions.MaxA2AInFlight {
		t.Fatalf("the agent received %d runs", got)
	}
	queued := 0
	for _, id := range ids {
		if w.state(id).State == string(revisions.StateQueued) {
			queued++
		}
	}
	if queued != 1 {
		t.Errorf("%d runs wait, want 1", queued)
	}
}

func TestFollowingARunAnswersForTheTaskItKeeps(t *testing.T) {
	t.Parallel()
	w := newWorld(t, a2atest.Script{States: []a2a.State{a2a.StateWorking}})
	lost, unknown, unreachable, busy := w.ask(w.owner, "Lost task"), w.ask(w.owner, "Unknown task"), w.ask(w.owner, "Unreachable agent"), w.ask(w.user("Bo"), "Busy agent")
	w.pass()
	w.d.Exec(t, `UPDATE runs SET session = jsonb_set(session, '{a2a}', jsonb_build_object('claim_epoch', claim_epoch)) WHERE id = $1`, lost.ID)
	w.d.Exec(t, `UPDATE runs SET session = jsonb_set(session, '{a2a,task_id}', '"no-such-task"') WHERE id = $1`, unknown.ID)

	blocked := New(Config{DB: w.d.DB, Claims: w.claims, Runs: w.runs, Agents: w.agents, Finisher: finisher{runs: w.runs}, Egress: w.fake.Serve(t, allowHosts{"elsewhere.example"}), Now: w.clock})
	if err := blocked.Pass(t.Context()); err != nil {
		t.Fatal(err)
	}
	if got := w.state(lost.ID); got.State != string(revisions.StateQueued) {
		t.Errorf("a run whose task was never kept is %s, want handed back", got.State)
	}
	if got := w.state(unreachable.ID); got.State != string(revisions.StateRunning) || w.agentState() != string(studio.StateUnreachable) {
		t.Errorf("a run whose agent cannot be reached is %s, agent %s", got.State, w.agentState())
	}
	w.d.Exec(t, `UPDATE agents SET state = 'active' WHERE id = $1`, w.agent)
	w.refuseCalls(func(method string) bool { return method == "GetTask" })
	w.later()
	w.pass()
	if got := w.state(busy.ID); got.State != string(revisions.StateRunning) {
		t.Errorf("a run whose task the agent could not read once is %s, want running", got.State)
	}
	if got := w.state(unknown.ID); got.State != string(revisions.StateRunning) {
		t.Errorf("a run whose agent failed to answer is %s, want running", got.State)
	}
	w.refuseCalls(nil)
	w.later()
	w.pass()
	if got := w.state(unknown.ID); got.State != string(revisions.StateFailed) || got.Error.String != messageUnknownTask {
		t.Errorf("a run whose task the agent does not know is %s: %q", got.State, got.Error.String)
	}
	if got := w.state(busy.ID); got.State != string(revisions.StateRunning) {
		t.Errorf("a run whose agent answers again is %s, want running", got.State)
	}
}

func TestAHandoffThatFailsAfterTheAgentMayHaveTakenItIsNeverSentAgain(t *testing.T) {
	t.Parallel()
	for _, c := range []struct {
		name     string
		received int
		breaker  func(w *world) func(http.ResponseWriter, *http.Request)
	}{
		{"a gateway error", 0, func(*world) func(http.ResponseWriter, *http.Request) {
			return func(rw http.ResponseWriter, _ *http.Request) { rw.WriteHeader(http.StatusBadGateway) }
		}},
		{"an answer cut off after the agent took the message", 1, func(w *world) func(http.ResponseWriter, *http.Request) {
			return func(rw http.ResponseWriter, r *http.Request) {
				w.fake.ServeHTTP(httptest.NewRecorder(), r)
				conn, buf, err := rw.(http.Hijacker).Hijack()
				if err != nil {
					w.t.Error(err)
					return
				}
				_, _ = buf.WriteString("HTTP/1.1 200 OK\r\nContent-Type: application/json\r\nContent-Length: 1000\r\n\r\n{")
				_ = buf.Flush()
				_ = conn.Close()
			}
		}},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			w := newWorld(t, a2atest.Script{States: []a2a.State{a2a.StateWorking}})
			run := w.ask(w.owner, "Why is checkout slow?")
			w.mu.Lock()
			w.broken = c.breaker(w)
			w.mu.Unlock()
			w.pass()
			got := w.state(run.ID)
			if got.State != string(revisions.StateFailed) || got.Error.String != messageNoAnswer || w.agentState() != string(studio.StateUnreachable) {
				t.Errorf("run %s %q, agent %s; want the run ended without an answer and the agent unreachable", got.State, got.Error.String, w.agentState())
			}
			w.mu.Lock()
			w.broken = nil
			w.mu.Unlock()
			for range 2 {
				w.later()
				w.pass()
			}
			if got := w.state(run.ID); got.State != string(revisions.StateFailed) || got.ClaimEpoch != 1 || len(w.fake.Received()) != c.received {
				t.Errorf("run %s at epoch %d, %d messages; want it ended, never claimed again, %d messages", got.State, got.ClaimEpoch, len(w.fake.Received()), c.received)
			}
		})
	}
}

func TestAHandoffThatGetsNoAnswerInTimeIsNeverSentAgain(t *testing.T) {
	t.Parallel()
	w := newWorld(t, a2atest.Script{States: []a2a.State{a2a.StateWorking}})
	w.disp.sendFor = 200 * time.Millisecond
	run := w.ask(w.owner, "Why is checkout slow?")
	w.onCall = func() { time.Sleep(600 * time.Millisecond) }
	w.pass()
	if w.agentState() != string(studio.StateUnreachable) {
		t.Errorf("an agent that did not answer in time is %s, want unreachable", w.agentState())
	}
	got := w.state(run.ID)
	if got.State != string(revisions.StateFailed) || got.FailureCode.String != string(revisions.FailureAgentFailed) || got.Error.String != messageNoAnswer {
		t.Errorf("a handoff cut off by its deadline left the run %s %q: %q", got.State, got.FailureCode.String, got.Error.String)
	}
	w.waitForNoTokens(run.ID)
	deadline := time.Now().Add(5 * time.Second)
	for len(w.fake.Received()) == 0 && time.Now().Before(deadline) {
		time.Sleep(20 * time.Millisecond)
	}
	w.later()
	w.pass()
	if got := len(w.fake.Received()); got != 1 {
		t.Errorf("the agent received %d messages, want the one it was too slow to answer", got)
	}

	held := w.ask(w.owner, "What is failing?")
	taken, found, err := w.claims.Take(t.Context(), claimerOf(w.agentRow()))
	if err != nil || !found || taken.Claimed.Row.ID != held.ID {
		t.Fatalf("take = %v, %v", found, err)
	}
	if stored, err := w.disp.keepRecord(t.Context(), taken.Claimed.Row, record{SentAt: w.clock()}); err != nil || !stored {
		t.Fatalf("mark the run as sent: %v, %v", stored, err)
	}
	w.pass()
	if got := w.state(held.ID); got.State != string(revisions.StateRunning) {
		t.Errorf("a run whose handoff may still be answered is %s, want running", got.State)
	}
	w.later()
	w.pass()
	if got := w.state(held.ID); got.State != string(revisions.StateFailed) || got.Error.String != messageNoAnswer {
		t.Errorf("a run whose handoff was never answered is %s: %q", got.State, got.Error.String)
	}
	if got := len(w.fake.Received()); got != 1 {
		t.Errorf("the agent received %d messages, want no second handoff", got)
	}
}

func TestAFollowerLeavesARunWhoseClaimItDoesNotOwn(t *testing.T) {
	t.Parallel()
	w := newWorld(t, a2atest.Script{States: []a2a.State{a2a.StateWorking}})
	run := w.ask(w.owner, "Why is checkout slow?")
	taken, found, err := w.claims.Take(t.Context(), claimerOf(w.agentRow()))
	if err != nil || !found || taken.Claimed.Row.ID != run.ID {
		t.Fatalf("take = %v, %v", found, err)
	}
	w.pass()
	if got := w.state(run.ID); got.State != string(revisions.StateRunning) || got.ClaimEpoch != 1 || len(w.fake.Received()) != 0 {
		t.Errorf("a run another pass is handing over is %s at epoch %d with %d messages", got.State, got.ClaimEpoch, len(w.fake.Received()))
	}
	w.d.Exec(t, `UPDATE runs SET session = jsonb_set(session, '{a2a}', jsonb_build_object('claim_epoch', 0, 'task_id', 'earlier-task')) WHERE id = $1`, run.ID)
	w.later()
	w.pass()
	if got := w.state(run.ID); got.State != string(revisions.StateRunning) || got.ClaimEpoch != 1 || len(w.fake.Received()) != 0 {
		t.Errorf("a run with the task of an earlier claim is %s at epoch %d with %d messages", got.State, got.ClaimEpoch, len(w.fake.Received()))
	}
}

func TestARunTakenAgainCancelsTheTaskOfItsEarlierClaim(t *testing.T) {
	t.Parallel()
	w := newWorld(t, a2atest.Script{States: []a2a.State{a2a.StateWorking}})
	run := w.ask(w.owner, "Why is checkout slow?")
	w.pass()
	first := w.taskOf(run)
	w.d.Exec(t, `UPDATE runs SET lease_until = clock_timestamp() - interval '1 second' WHERE id = $1`, run.ID)
	taken, found, err := w.claims.Take(t.Context(), claimerOf(w.agentRow()))
	if err != nil || !found || taken.Claimed.Row.ClaimEpoch != 2 {
		t.Fatalf("take again = %+v, %v, %v", taken.Claimed.Row.ClaimEpoch, found, err)
	}
	if !w.disp.handOff(t.Context(), w.agentRow(), w.dialFake(), a2a.Card{}, taken) {
		t.Fatal("the handoff stopped the pass")
	}
	if task, err := w.dialFake().Get(t.Context(), first); err != nil || task.State != a2a.StateCanceled {
		t.Errorf("the earlier task is %s, %v; want canceled", task.State, err)
	}
	if second := w.taskOf(run); second == "" || second == first || len(w.fake.Received()) != 2 {
		t.Errorf("task %q after %q, %d messages", second, first, len(w.fake.Received()))
	}
	if got := w.state(run.ID); got.State != string(revisions.StateRunning) {
		t.Errorf("run %s", got.State)
	}
}

func TestARefusedHandoffStopsTheAgentsTakesForThePass(t *testing.T) {
	t.Parallel()
	w := newWorld(t, a2atest.Script{States: []a2a.State{a2a.StateWorking}})
	first, second := w.ask(w.owner, "Why is checkout slow?"), w.ask(w.owner, "What is failing?")
	w.refuseCalls(func(method string) bool { return method == "SendMessage" })
	w.pass()
	ended, waiting := w.state(first.ID), w.state(second.ID)
	if ended.State != string(revisions.StateFailed) || ended.Error.String != messageRefused || waiting.State != string(revisions.StateQueued) {
		t.Errorf("after a refused handoff the runs are %s %q and %s", ended.State, ended.Error.String, waiting.State)
	}
	w.refuseCalls(nil)
	w.pass()
	if got := w.state(second.ID); got.State != string(revisions.StateRunning) {
		t.Errorf("the waiting run is %s on the next pass", got.State)
	}
}

func TestAHolderThatLostTheRunLeavesTheNextHoldersToken(t *testing.T) {
	t.Parallel()
	w := newWorld(t, a2atest.Script{States: []a2a.State{a2a.StateWorking}})
	run := w.ask(w.owner, "Why is checkout slow?")
	w.pass()
	stale := w.state(run.ID)
	w.d.Exec(t, `UPDATE runs SET lease_until = clock_timestamp() - interval '1 second' WHERE id = $1`, run.ID)
	taken, found, err := w.claims.Take(t.Context(), claimerOf(w.agentRow()))
	if err != nil || !found {
		t.Fatalf("take again = %v, %v", found, err)
	}
	w.disp.end(t.Context(), stale, revisions.FailureAgentFailed, messageRefused)
	w.disp.finish(t.Context(), w.agentRow(), stale, tools.RunFinish{Outcome: string(revisions.StateSucceeded)})
	if _, found, err := w.claims.Authenticate(t.Context(), "Bearer "+taken.Session.Token); err != nil || !found {
		t.Errorf("the next holder's token = %v, %v", found, err)
	}
	if got := w.state(run.ID); got.State != string(revisions.StateRunning) || got.ClaimEpoch != taken.Claimed.Row.ClaimEpoch {
		t.Errorf("run %s at epoch %d", got.State, got.ClaimEpoch)
	}
}

func TestAnAgentThatCannotBeDialedIsLoggedOnceAndADeletedAgentIsForgotten(t *testing.T) {
	t.Parallel()
	w := newWorld(t, a2atest.Script{States: []a2a.State{a2a.StateWorking}})
	w.pass()
	w.d.Exec(t, `UPDATE agents SET card = '{}', updated_at = clock_timestamp() WHERE id = $1`, w.agent)
	for range 3 {
		w.later()
		w.pass()
	}
	if w.agentState() != string(studio.StateActive) {
		t.Errorf("an agent this server cannot dial is %s, want active: nothing was asked of the agent", w.agentState())
	}
	if got := strings.Count(w.logs.String(), "a2a_dial_failed"); got != 1 {
		t.Errorf("a dial that keeps failing was logged %d times, want once", got)
	}
	k := w.disp.known.For(t.Context())
	if len(k.failing) != 1 || len(k.polled) != 1 {
		t.Fatalf("known %d failing, %d polled", len(k.failing), len(k.polled))
	}
	w.d.Exec(t, `DELETE FROM agents WHERE id = $1`, w.agent)
	w.pass()
	if len(k.failing)+len(k.polled)+len(k.dialed)+len(k.probed) != 0 {
		t.Errorf("a deleted agent is still known: %+v", k)
	}
}

func TestOnlyATimeoutOfTheCallItselfCountsAsTheAgentNotAnswering(t *testing.T) {
	t.Parallel()
	expired, stop := context.WithDeadline(t.Context(), time.Now().Add(-time.Second))
	defer stop()
	canceled, cancel := context.WithCancel(t.Context())
	cancel()
	for _, c := range []struct {
		name string
		ctx  context.Context
		err  error
		want bool
	}{
		{"a call that timed out under a live pass", t.Context(), context.DeadlineExceeded, true},
		{"a wrapped timeout", t.Context(), fmt.Errorf("get: %w", context.DeadlineExceeded), true},
		{"a pass past its deadline", expired, context.DeadlineExceeded, false},
		{"a canceled pass", canceled, context.DeadlineExceeded, false},
		{"a canceled call", t.Context(), context.Canceled, false},
		{"no error", t.Context(), nil, false},
	} {
		if got := timedOut(c.ctx, c.err); got != c.want {
			t.Errorf("%s: timedOut = %v, want %v", c.name, got, c.want)
		}
	}
}

func TestAtOnceRunsEachAtMostLimitAtATimeAndStopsWhenCut(t *testing.T) {
	t.Parallel()
	var mu sync.Mutex
	running, most, ran := 0, 0, 0
	err := atOnce(t.Context(), 12, 3, func(int) error {
		mu.Lock()
		running++
		ran++
		most = max(most, running)
		mu.Unlock()
		time.Sleep(5 * time.Millisecond)
		mu.Lock()
		running--
		mu.Unlock()
		return nil
	})
	if err != nil || ran != 12 || most > 3 {
		t.Errorf("ran %d, at most %d at once, %v", ran, most, err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	boom := errors.New("boom")
	if err := atOnce(ctx, 3, 1, func(int) error { return boom }); !errors.Is(err, context.Canceled) {
		t.Errorf("a cut pass = %v", err)
	}
	if err := atOnce(t.Context(), 0, 4, func(int) error { return boom }); err != nil {
		t.Errorf("nothing to do = %v", err)
	}
}

func TestEveryServedWorkspaceGetsAPass(t *testing.T) {
	t.Parallel()
	w := newWorld(t, a2atest.Script{States: []a2a.State{a2a.StateWorking}})
	run := w.ask(w.owner, "Why is checkout slow?")
	ctx, cancel := context.WithTimeout(t.Context(), Every)
	defer cancel()
	job := w.disp.InEveryWorkspace(workspace.NewServed(workspace.Default()))
	if err := job(ctx); err != nil {
		t.Fatal(err)
	}
	if got := w.state(run.ID); got.State != string(revisions.StateRunning) {
		t.Errorf("run %s after the job", got.State)
	}
	if err := w.disp.InEveryWorkspace(workspace.NewServed())(ctx); err != nil {
		t.Errorf("no workspace = %v", err)
	}
	short, stop := context.WithTimeout(t.Context(), w.disp.sendFor/2)
	defer stop()
	other := w.ask(w.owner, "What is failing?")
	if err := job(short); err != nil {
		t.Fatal(err)
	}
	if got := w.state(other.ID); got.State != string(revisions.StateQueued) {
		t.Errorf("a pass without time to wait for an answer handed a run over: %s", got.State)
	}
}

func TestTheRunInputNamesWhereTheRunAnswersAndWhatEndsIt(t *testing.T) {
	t.Parallel()
	thread, message, chat := pgtype.UUID{Bytes: [16]byte{1}, Valid: true}, pgtype.UUID{Bytes: [16]byte{2}, Valid: true}, pgtype.UUID{Bytes: [16]byte{3}, Valid: true}
	run := revisions.Run{ID: pgtype.UUID{Bytes: [16]byte{4}, Valid: true}, ChatID: chat, Kind: "investigate", Intent: "ask", CreatedAt: pgtype.Timestamptz{Time: time.Unix(0, 0), Valid: true}}
	if threadOf(run) != run.ID.String() || messageOf(run) != run.ID.String() {
		t.Errorf("a run outside a thread answers at %s, %s", threadOf(run), messageOf(run))
	}
	run.MessageID = message
	if messageOf(run) != message.String() {
		t.Errorf("message %s, want the run's message", messageOf(run))
	}
	run.ThreadID, run.ThreadMessageID = thread, thread
	req := revisions.Request{Prompt: "Woken: p99 above 800ms", Source: revisions.SourceInvestigate, ObservationID: chat.String(), CustomAgent: &revisions.AgentScope{TriggerID: "trigger-1", Hop: 2}}
	in := runInput(run, req, dbsqlc.Agent{Name: "Pager bot"})
	if in.Run.Place.ThreadID == nil || *in.Run.Place.ThreadID != thread.String() || in.Run.Place.MessageID != thread.String() || threadOf(run) != thread.String() {
		t.Errorf("place %+v", in.Run.Place)
	}
	if in.Layers.Cause.Kind != "wake" || in.Layers.Cause.Wake == nil || in.Layers.Cause.Wake.Hop != 2 || *in.Layers.Cause.Pointer.ObservationID != chat.String() || in.Finish.Result != "save_answer" {
		t.Errorf("cause %+v, finish %+v", in.Layers.Cause, in.Finish)
	}
	for _, c := range []struct {
		req  revisions.Request
		want string
	}{
		{revisions.Request{Source: revisions.SourceSuggest}, "proposal"},
		{revisions.Request{Source: revisions.SourceObservebase, Intent: revisions.IntentAsk}, "version"},
		{revisions.Request{Source: revisions.SourcePrompt, Intent: revisions.IntentAsk}, "save_answer"},
	} {
		if got := resultOf(c.req); got != c.want {
			t.Errorf("result of %+v = %s, want %s", c.req, got, c.want)
		}
	}
}

func TestTheTasksOfADeletedAgentsRunsAreCanceled(t *testing.T) {
	t.Parallel()
	w := newWorld(t, a2atest.Script{States: []a2a.State{a2a.StateWorking}})
	run, other := w.ask(w.owner, "Why is checkout slow?"), w.ask(w.owner, "What is failing?")
	w.pass()
	task := w.taskOf(run)
	row := w.agentRow()
	var ended []revisions.Run
	if err := w.d.InTxWithSavepoints(t.Context(), func(q *dbsqlc.Queries, savepoint db.Savepoint) error {
		var err error
		ended, err = w.runs.EndRunsOfDeletedAgent(t.Context(), q, savepoint, row.ID)
		return err
	}); err != nil {
		t.Fatal(err)
	}
	w.d.Exec(t, `DELETE FROM agents WHERE id = $1`, row.ID)
	w.disp.CancelTasks(t.Context(), row, ended)
	if got, err := w.dialFake().Get(t.Context(), task); err != nil || got.State != a2a.StateCanceled {
		t.Errorf("the deleted agent's task is %s, %v; want canceled", got.State, err)
	}
	for _, id := range []pgtype.UUID{run.ID, other.ID} {
		if got := w.state(id); got.State != string(revisions.StateFailed) || got.Error.String != revisions.AgentDeletedMessage {
			t.Errorf("run %v is %s %q", id, got.State, got.Error.String)
		}
	}
}

func TestADeletedA2AAgentIsHandedNothingAndForgotten(t *testing.T) {
	t.Parallel()
	w := newWorld(t, a2atest.Script{States: []a2a.State{a2a.StateWorking}})
	w.pass()
	w.ask(w.owner, "Why is checkout slow?")
	w.d.Exec(t, `UPDATE agents SET deleted_at = clock_timestamp() WHERE id = $1`, w.agent)
	w.later()
	w.pass()
	if got := w.fake.Received(); len(got) != 0 {
		t.Errorf("a deleted agent was handed %d messages", len(got))
	}
	k := w.disp.known.For(t.Context())
	if len(k.failing)+len(k.polled)+len(k.dialed)+len(k.probed) != 0 {
		t.Errorf("a deleted agent is still known: %+v", k)
	}
}
