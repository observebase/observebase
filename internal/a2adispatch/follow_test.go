package a2adispatch

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"net/url"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/observebase/observebase/internal/a2a"
	"github.com/observebase/observebase/internal/a2a/a2atest"
	"github.com/observebase/observebase/internal/agent/tools"
	"github.com/observebase/observebase/internal/answers"
	"github.com/observebase/observebase/internal/audit"
	"github.com/observebase/observebase/internal/claims"
	"github.com/observebase/observebase/internal/dashboards"
	"github.com/observebase/observebase/internal/datasource"
	"github.com/observebase/observebase/internal/db"
	"github.com/observebase/observebase/internal/db/dbsqlc"
	"github.com/observebase/observebase/internal/folders"
	"github.com/observebase/observebase/internal/links"
	"github.com/observebase/observebase/internal/observations"
	"github.com/observebase/observebase/internal/queryproxy"
	"github.com/observebase/observebase/internal/queryproxy/proxyhttp"
	"github.com/observebase/observebase/internal/ratelimit"
	"github.com/observebase/observebase/internal/revisions"
	"github.com/observebase/observebase/internal/runsession"
	"github.com/observebase/observebase/internal/server/mcp"
	"github.com/observebase/observebase/internal/studio"
	"github.com/observebase/observebase/internal/workspace"
)

var bindings = []a2a.Binding{a2a.BindingJSONRPC, a2a.BindingHTTPJSON}

func (w *world) droppable(r *http.Request) *http.Request {
	streaming := strings.HasSuffix(r.URL.Path, "/message:stream")
	if r.URL.Path == a2atest.JSONRPCPath {
		body, err := io.ReadAll(r.Body)
		if err != nil {
			w.t.Error(err)
			return r
		}
		r.Body = io.NopCloser(bytes.NewReader(body))
		var call struct {
			Method string `json:"method"`
		}
		streaming = json.Unmarshal(body, &call) == nil && call.Method == "SendStreamingMessage"
	}
	if !streaming {
		return r
	}
	ctx, cancel := context.WithCancel(r.Context())
	w.mu.Lock()
	w.drops = append(w.drops, cancel)
	w.streamed = append(w.streamed, r.Context())
	w.mu.Unlock()
	return r.WithContext(ctx)
}

func (w *world) streamRequests() []context.Context {
	w.mu.Lock()
	defer w.mu.Unlock()
	return append([]context.Context(nil), w.streamed...)
}

func (w *world) followersEnd() {
	w.t.Helper()
	ended := make(chan struct{})
	go func() {
		w.dispatcher().streams.wg.Wait()
		close(ended)
	}()
	select {
	case <-ended:
	case <-time.After(10 * time.Second):
		w.t.Fatal("a stream's follower is still running")
	}
	for _, ctx := range w.streamRequests() {
		select {
		case <-ctx.Done():
		case <-time.After(10 * time.Second):
			w.t.Fatal("the agent still holds a streamed request open")
		}
	}
}

func (w *world) dropStreams() {
	w.mu.Lock()
	defer w.mu.Unlock()
	for _, drop := range w.drops {
		drop()
	}
}

type pushed struct {
	path          string
	authorization string
	body          []byte
	status        int
}

type pushServer struct {
	w   *world
	srv *httptest.Server

	mu  sync.Mutex
	got []pushed
}

func (w *world) withPushes() *pushServer {
	w.t.Helper()
	p := &pushServer{w: w}
	served := w.served
	p.srv = httptest.NewServer(http.HandlerFunc(func(rw http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		r.Body = io.NopCloser(bytes.NewReader(body))
		rec := httptest.NewRecorder()
		r = r.WithContext(audit.Open(r.Context(), audit.Scope{Method: r.Method, Route: PushRoute, IP: netip.MustParseAddr("203.0.113.7")}))
		w.dispatcher().Pushes(w.t.Context(), served).ServeHTTP(rec, r)
		p.mu.Lock()
		p.got = append(p.got, pushed{path: r.URL.Path, authorization: r.Header.Get("Authorization"), body: body, status: rec.Code})
		p.mu.Unlock()
		for k, v := range rec.Header() {
			rw.Header()[k] = v
		}
		rw.WriteHeader(rec.Code)
		_, _ = rw.Write(rec.Body.Bytes())
	}))
	w.t.Cleanup(p.srv.Close)
	public, err := url.Parse(p.srv.URL)
	if err != nil {
		w.t.Fatal(err)
	}
	w.public = public
	w.rebuild()
	return p
}

func (p *pushServer) bearerOf(run pgtype.UUID) string {
	p.w.t.Helper()
	eventually(p.w.t, "a push", func() bool {
		for _, d := range p.deliveries() {
			if strings.HasSuffix(d.path, "/"+run.String()) {
				return true
			}
		}
		return false
	})
	for _, d := range p.deliveries() {
		if strings.HasSuffix(d.path, "/"+run.String()) {
			return d.authorization
		}
	}
	return ""
}

func (p *pushServer) deliveries() []pushed {
	p.mu.Lock()
	defer p.mu.Unlock()
	return append([]pushed(nil), p.got...)
}

type pushAnswer struct {
	StatusCode int
	Header     http.Header
}

func pushPath(in workspace.Workspace, run pgtype.UUID) string {
	return "/a2a/push/" + in.ID.String() + "/" + run.String()
}

func (p *pushServer) post(run pgtype.UUID, authorization string, body string) pushAnswer {
	p.w.t.Helper()
	return p.postTo(pushPath(workspace.Default(), run), authorization, body)
}

func (p *pushServer) postTo(path, authorization string, body string) pushAnswer {
	p.w.t.Helper()
	req, err := http.NewRequestWithContext(p.w.t.Context(), http.MethodPost, p.srv.URL+path, strings.NewReader(body))
	if err != nil {
		p.w.t.Fatal(err)
	}
	if authorization != "" {
		req.Header.Set("Authorization", authorization)
	}
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		p.w.t.Fatal(err)
	}
	_ = resp.Body.Close()
	return pushAnswer{StatusCode: resp.StatusCode, Header: resp.Header}
}

func statusBody(task, state string) string {
	return fmt.Sprintf(`{"statusUpdate":{"taskId":%q,"contextId":"c1","status":{"state":%q,"timestamp":%q}}}`, task, state, time.Now().UTC().Format(time.RFC3339Nano))
}

type runTokens struct{ claims *claims.Service }

func (r runTokens) Authenticate(ctx context.Context, header string) (mcp.Credential, bool, error) {
	run, ok, err := r.claims.Authenticate(ctx, header)
	if err != nil || !ok {
		return mcp.Credential{}, ok, err
	}
	return mcp.Credential{Principal: run.Request.RequestedBy, Run: &run.Request, Agent: run.Agent, Mode: run.Mode, Workspace: &run.Workspace}, true, nil
}

func (w *world) withMCP() *httptest.Server {
	w.t.Helper()
	logger := w.logger
	base := links.NewBase(&url.URL{Scheme: "https", Host: "observebase.example"}, nil, false)
	registry, err := datasource.NewRegistry(logger)
	if err != nil {
		w.t.Fatal(err)
	}
	access := folders.NewAccess(w.d.DB)
	runner := queryproxy.NewRunner(registry, logger)
	dash := dashboards.New(w.d.DB, runner, access, logger)
	obs := observations.New(w.d.DB, access, proxyhttp.NewHandler(runner, dash, dash, access, registry, logger), base, logger)
	findings, err := answers.New(w.d.DB, access, dash, obs, logger)
	if err != nil {
		w.t.Fatal(err)
	}
	sessions := runsession.New(runsession.Config{DB: w.d.DB, Runs: w.runs, Claims: w.claims, Builds: dash, Dashboards: dash, Statuses: registry, Datasources: registry, Steps: w.claims, Logger: logger})
	reg := tools.New(tools.Deps{Datasources: registry, Runner: runner, Dashboards: dash, Folders: access, Findings: findings, Observations: obs, Claims: w.claims, RunSessions: sessions, Links: base, Logger: logger})
	srv := httptest.NewServer(mcp.NewHandler(reg, runTokens{claims: w.claims}, mcp.Options{PublicURL: &url.URL{Scheme: "https", Host: "observebase.example"}, Version: "test", Logger: logger, Runs: sessions}))
	w.t.Cleanup(srv.Close)
	w.d.Exec(w.t, `UPDATE agents SET role = 'editor' WHERE id = $1`, w.agent)
	w.finisher = sessions
	w.rebuild()
	return srv
}

type answered struct {
	run   string
	saved bool
	err   error
}

func saveThroughMCP(ctx context.Context, srv *httptest.Server, got a2atest.Received) answered {
	var input struct {
		Run struct {
			ID string `json:"id"`
		} `json:"run"`
	}
	var session a2a.Session
	if err := json.Unmarshal(got.Data[a2a.SchemaRunInput], &input); err != nil {
		return answered{err: err}
	}
	if err := json.Unmarshal(got.Data[a2a.SchemaMCPSession], &session); err != nil {
		return answered{err: err}
	}
	at, err := url.Parse(session.URL)
	if err != nil {
		return answered{err: err}
	}
	call := `{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"save_answer","arguments":{"title":"Slow checkout","markdown":"The cache is cold."}}}`
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, srv.URL+at.Path, strings.NewReader(call))
	if err != nil {
		return answered{err: err}
	}
	req.Header.Set("Authorization", "Bearer "+session.Token)
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json, text/event-stream")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		return answered{err: err}
	}
	defer func() { _ = resp.Body.Close() }()
	raw, err := io.ReadAll(resp.Body)
	if err != nil {
		return answered{err: err}
	}
	var out struct {
		Result struct {
			IsError bool `json:"isError"`
		} `json:"result"`
		Error *json.RawMessage `json:"error"`
	}
	payload := raw
	if strings.HasPrefix(resp.Header.Get("Content-Type"), "text/event-stream") {
		scanner := bufio.NewScanner(bytes.NewReader(raw))
		for scanner.Scan() {
			if data, ok := strings.CutPrefix(scanner.Text(), "data: "); ok {
				payload = []byte(data)
			}
		}
	}
	if err := json.Unmarshal(payload, &out); err != nil {
		return answered{err: fmt.Errorf("status %d: %s: %w", resp.StatusCode, raw, err)}
	}
	if out.Error != nil || out.Result.IsError {
		return answered{run: input.Run.ID, err: fmt.Errorf("save_answer: %s", raw)}
	}
	return answered{run: input.Run.ID, saved: true}
}

func (w *world) terminal(id pgtype.UUID) revisions.Run {
	w.t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for {
		row := w.state(id)
		if revisions.State(row.State).Terminal() || time.Now().After(deadline) {
			return row
		}
		time.Sleep(20 * time.Millisecond)
	}
}

type runSnapshot struct {
	state     string
	epoch     int32
	leaseFrom time.Time
	finished  pgtype.Timestamptz
	events    int64
	message   pgtype.Text
}

func (w *world) snapshot(id pgtype.UUID) runSnapshot {
	w.t.Helper()
	var h runSnapshot
	var lease pgtype.Timestamptz
	if err := w.d.SQLDB(w.t).QueryRowContext(w.t.Context(), `SELECT state, claim_epoch, lease_until, finished_at, last_event_seq, error FROM runs WHERE id = $1`, id).
		Scan(&h.state, &h.epoch, &lease, &h.finished, &h.events, &h.message); err != nil {
		w.t.Fatal(err)
	}
	h.leaseFrom = lease.Time
	return h
}

func (w *world) record(run revisions.Run) record {
	w.t.Helper()
	rec, err := w.dispatcher().taskOf(w.t.Context(), w.state(run.ID))
	if err != nil {
		w.t.Fatal(err)
	}
	return rec
}

func eventually(t *testing.T, what string, ok func() bool) {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for !ok() {
		if time.Now().After(deadline) {
			t.Fatalf("timed out waiting for %s", what)
		}
		time.Sleep(20 * time.Millisecond)
	}
}

func holdWork(t *testing.T) (work func(context.Context, a2atest.Received), started <-chan struct{}, release func()) {
	t.Helper()
	begun := make(chan struct{}, 8)
	gate := make(chan struct{})
	var once sync.Once
	release = func() { once.Do(func() { close(gate) }) }
	t.Cleanup(release)
	return func(context.Context, a2atest.Received) {
		begun <- struct{}{}
		<-gate
	}, begun, release
}

func TestAnAgentThatStreamsOrPushesCompletesARunThatSavedItsAnswerThroughMCP(t *testing.T) {
	t.Parallel()
	for _, follow := range []string{followStream, followPush} {
		for _, binding := range bindings {
			t.Run(follow+" "+string(binding), func(t *testing.T) {
				t.Parallel()
				var srv *httptest.Server
				results := make(chan answered, 1)
				script := a2atest.Script{Binding: binding, Streaming: follow == followStream, Push: follow == followPush, States: []a2a.State{a2a.StateWorking, a2a.StateCompleted},
					Work: func(ctx context.Context, got a2atest.Received) { results <- saveThroughMCP(ctx, srv, got) }}
				w := newWorld(t, script)
				srv = w.withMCP()
				var pushes *pushServer
				if follow == followPush {
					pushes = w.withPushes()
				}
				run := w.ask(w.owner, "Why is checkout slow?")
				w.pass()

				if got := <-results; got.err != nil || !got.saved || got.run != run.ID.String() {
					t.Fatalf("the agent's answer: %+v", got)
				}
				ended := w.terminal(run.ID)
				if ended.State != string(revisions.StateSucceeded) || ended.ClaimEpoch != 1 {
					t.Fatalf("run %s %q at epoch %d without another pass", ended.State, ended.Error.String, ended.ClaimEpoch)
				}
				if rec := w.record(run); rec.Follow != follow || rec.TaskID == "" {
					t.Errorf("the run was followed by %q with task %q", rec.Follow, rec.TaskID)
				}
				w.waitForNoTokens(run.ID)
				if pushes != nil {
					for _, p := range pushes.deliveries() {
						if p.status != http.StatusNoContent {
							t.Errorf("a push was answered %d", p.status)
						}
					}
					if len(pushes.deliveries()) == 0 {
						t.Error("no push reached the server")
					}
				}
				if got := len(w.fake.Received()); got != 1 {
					t.Errorf("the agent received %d messages", got)
				}
			})
		}
	}
}

func TestEachTaskStateMovesAStreamedOrPushedRunAsAPolledOne(t *testing.T) {
	t.Parallel()
	for _, follow := range []string{followStream, followPush} {
		for _, c := range []struct {
			name     string
			states   []a2a.State
			message  string
			state    revisions.State
			failure  revisions.FailureCode
			error    string
			canceled bool
		}{
			{name: "auth required", states: []a2a.State{a2a.StateWorking, a2a.StateAuthRequired}, state: revisions.StateFailed, failure: revisions.FailureA2AAuthRequired, error: messageAuthRequired, canceled: true},
			{name: "completed with nothing saved", states: []a2a.State{a2a.StateWorking, a2a.StateCompleted}, state: revisions.StateFailed, failure: revisions.FailureNoToolCall},
			{name: "failed", states: []a2a.State{a2a.StateWorking, a2a.StateFailed}, message: "the database is down", state: revisions.StateFailed, failure: revisions.FailureAgentFailed, error: "the database is down"},
			{name: "rejected", states: []a2a.State{a2a.StateRejected}, state: revisions.StateFailed, failure: revisions.FailureAgentFailed, error: messageAgentRejected},
			{name: "canceled by the agent", states: []a2a.State{a2a.StateWorking, a2a.StateCanceled}, state: revisions.StateFailed, failure: revisions.FailureAgentFailed, error: messageAgentCanceled},
		} {
			t.Run(follow+" "+c.name, func(t *testing.T) {
				t.Parallel()
				work, started, release := holdWork(t)
				w := newWorld(t, a2atest.Script{Streaming: follow == followStream, Push: follow == followPush, States: c.states, Message: c.message, Work: work, HoldInputRequired: c.canceled})
				if follow == followPush {
					w.withPushes()
				}
				run := w.ask(w.owner, "Why is checkout slow?")
				w.pass()
				<-started
				if got := w.state(run.ID); got.State != string(revisions.StateRunning) {
					t.Fatalf("while the agent works the run is %s", got.State)
				}
				release()
				got := w.terminal(run.ID)
				if got.State != string(c.state) || got.FailureCode.String != string(c.failure) || c.error != "" && got.Error.String != c.error {
					t.Errorf("run %s %q: %q; want %s %q: %q", got.State, got.FailureCode.String, got.Error.String, c.state, c.failure, c.error)
				}
				if c.canceled {
					eventually(t, "the task to be canceled", func() bool {
						task, err := w.dialFake().Get(t.Context(), w.taskOf(run))
						return err == nil && task.State == a2a.StateCanceled
					})
				}
			})
		}
	}
}

func TestADroppedStreamFallsBackToPolling(t *testing.T) {
	t.Parallel()
	for _, binding := range bindings {
		t.Run(string(binding), func(t *testing.T) {
			t.Parallel()
			work, started, release := holdWork(t)
			w := newWorld(t, a2atest.Script{Binding: binding, Streaming: true, Work: work})
			run := w.ask(w.owner, "Why is checkout slow?")
			w.pass()
			<-started
			held := w.state(run.ID)
			if !w.dispatcher().streams.live(held) || w.dispatcher().pollEvery(held, w.record(run)) != CheckEvery {
				t.Fatal("the run is not followed by its stream")
			}
			w.dropStreams()
			eventually(t, "the dropped stream to end", func() bool { return !w.dispatcher().streams.live(held) })
			if w.dispatcher().pollEvery(held, w.record(run)) != PollEvery {
				t.Error("a run whose stream dropped is not polled every pass")
			}
			w.saveFinding(run)
			release()
			<-w.fake.Settled()
			if got := w.state(run.ID); got.State != string(revisions.StateRunning) {
				t.Fatalf("the run is %s before a pass polled it", got.State)
			}
			w.later()
			w.pass()
			if got := w.state(run.ID); got.State != string(revisions.StateSucceeded) || got.ClaimEpoch != 1 {
				t.Errorf("after a poll the run is %s at epoch %d", got.State, got.ClaimEpoch)
			}
		})
	}
}

func TestAStreamedRunIsHeldOnceAndRenewedByEveryPass(t *testing.T) {
	t.Parallel()
	work, started, release := holdWork(t)
	w := newWorld(t, a2atest.Script{Streaming: true, Work: work})
	run := w.ask(w.owner, "Why is checkout slow?")
	w.pass()
	<-started
	other := New(Config{DB: w.d.DB, Claims: w.claims, Runs: w.runs, Agents: w.agents, Finisher: w.finisher, Egress: w.out, Logger: w.logger, Now: w.clock})
	t.Cleanup(other.Close)
	for range 3 {
		w.d.Exec(t, `UPDATE runs SET lease_until = clock_timestamp() + interval '5 seconds' WHERE id = $1`, run.ID)
		w.later()
		var wg sync.WaitGroup
		for _, d := range []*Dispatcher{w.dispatcher(), other} {
			wg.Go(func() {
				if err := d.Pass(t.Context()); err != nil {
					t.Error(err)
				}
			})
		}
		wg.Wait()
		if until := w.leaseUntil(run.ID); !until.After(time.Now().Add(30 * time.Second)) {
			t.Errorf("lease until %v after a pass, want renewed", until)
		}
	}
	if got := w.state(run.ID); got.State != string(revisions.StateRunning) || got.ClaimEpoch != 1 || len(w.fake.Received()) != 1 {
		t.Errorf("run %s at epoch %d, %d messages", got.State, got.ClaimEpoch, len(w.fake.Received()))
	}
	w.saveFinding(run)
	release()
	if got := w.terminal(run.ID); got.State != string(revisions.StateSucceeded) || got.ClaimEpoch != 1 {
		t.Errorf("run %s at epoch %d", got.State, got.ClaimEpoch)
	}
}

func TestAStreamOfAnEarlierClaimChangesNothingOnceTheRunIsTakenAgain(t *testing.T) {
	t.Parallel()
	work, started, release := holdWork(t)
	w := newWorld(t, a2atest.Script{Streaming: true, States: []a2a.State{a2a.StateWorking, a2a.StateCompleted}, Work: work})
	run := w.ask(w.owner, "Why is checkout slow?")
	w.pass()
	<-started
	stale := w.state(run.ID)
	if !w.dispatcher().streams.live(stale) {
		t.Fatal("the run is not followed by its stream")
	}
	w.d.Exec(t, `UPDATE runs SET lease_until = clock_timestamp() - interval '1 second' WHERE id = $1`, run.ID)
	taken, found, err := w.claims.Take(t.Context(), claimerOf(w.agentRow()))
	if err != nil || !found || taken.Claimed.Row.ClaimEpoch != stale.ClaimEpoch+1 {
		t.Fatalf("take again = %v, %v", found, err)
	}
	w.saveFinding(run)
	before := w.snapshot(run.ID)
	release()
	<-w.fake.Settled()
	w.followersEnd()
	if after := w.snapshot(run.ID); after != before || after.state != string(revisions.StateRunning) || after.epoch != stale.ClaimEpoch+1 {
		t.Errorf("the earlier claim's stream changed the run from %+v to %+v", before, after)
	}
	if _, found, err := w.claims.Authenticate(t.Context(), "Bearer "+taken.Session.Token); err != nil || !found {
		t.Errorf("the next holder's token = %v, %v", found, err)
	}
}

func TestAServerThatNoLongerRunsThePassesLeavesTheStreamAndCloseEndsIt(t *testing.T) {
	t.Parallel()
	work, started, release := holdWork(t)
	w := newWorld(t, a2atest.Script{Streaming: true, Work: work})
	w.dispatcher().leaderFor = 200 * time.Millisecond
	run := w.ask(w.owner, "Why is checkout slow?")
	w.pass()
	<-started
	held := w.state(run.ID)
	eventually(t, "the stream to be left", func() bool { return !w.dispatcher().streams.live(held) })
	if got := w.state(run.ID); got.State != string(revisions.StateRunning) {
		t.Errorf("a left stream ended the run: %s", got.State)
	}
	w.saveFinding(run)
	release()
	<-w.fake.Settled()
	w.later()
	w.pass()
	if got := w.state(run.ID); got.State != string(revisions.StateSucceeded) {
		t.Errorf("the next pass left the run %s", got.State)
	}

	again, begun, free := holdWork(t)
	closing := newWorld(t, a2atest.Script{Streaming: true, Work: again})
	next := closing.ask(closing.owner, "What is failing?")
	closing.pass()
	<-begun
	closing.dispatcher().Close()
	if closing.dispatcher().streams.live(closing.state(next.ID)) {
		t.Error("a closed dispatcher still follows a stream")
	}
	free()
	other := closing.ask(closing.owner, "And now?")
	closing.pass()
	if got := closing.state(other.ID); got.State != string(revisions.StateQueued) || len(closing.fake.Received()) != 1 {
		t.Errorf("a closed dispatcher handed a run to a stream: %s, %d messages", got.State, len(closing.fake.Received()))
	}
}

func TestAStreamThatNeverAnswersInTimeEndsTheRunWithoutASecondSend(t *testing.T) {
	t.Parallel()
	w := newWorld(t, a2atest.Script{Streaming: true, States: []a2a.State{a2a.StateWorking}})
	w.dispatcher().sendFor = 200 * time.Millisecond
	run := w.ask(w.owner, "Why is checkout slow?")
	w.onCall = func() { time.Sleep(600 * time.Millisecond) }
	w.pass()
	if got := w.state(run.ID); got.State != string(revisions.StateFailed) || got.Error.String != messageNoAnswer {
		t.Errorf("run %s %q", got.State, got.Error.String)
	}
	if w.agentState() != string(studio.StateUnreachable) {
		t.Errorf("an agent whose stream did not answer in time is %s, want unreachable", w.agentState())
	}
	if w.dispatcher().streams.live(w.state(run.ID)) {
		t.Error("a cut handoff left its stream open")
	}
}

func TestAStreamThatBreaksAfterTheAgentTookTheMessageIsNeverSentAgain(t *testing.T) {
	t.Parallel()
	w := newWorld(t, a2atest.Script{Streaming: true, States: []a2a.State{a2a.StateWorking}})
	run := w.ask(w.owner, "Why is checkout slow?")
	w.mu.Lock()
	w.broken = func(rw http.ResponseWriter, r *http.Request) {
		w.fake.ServeHTTP(httptest.NewRecorder(), r)
		conn, buf, err := rw.(http.Hijacker).Hijack()
		if err != nil {
			w.t.Error(err)
			return
		}
		_, _ = buf.WriteString("HTTP/1.1 200 OK\r\nContent-Type: text/event-stream\r\nTransfer-Encoding: chunked\r\n\r\n20\r\ndata: {")
		_ = buf.Flush()
		_ = conn.Close()
	}
	w.mu.Unlock()
	w.pass()
	if got := w.state(run.ID); got.State != string(revisions.StateFailed) || got.Error.String != messageNoAnswer || w.agentState() != string(studio.StateUnreachable) {
		t.Errorf("run %s %q, agent %s; want the run ended without an answer and the agent unreachable", got.State, got.Error.String, w.agentState())
	}
	w.mu.Lock()
	w.broken = nil
	w.mu.Unlock()
	for range 2 {
		w.later()
		w.pass()
	}
	if got := w.state(run.ID); got.ClaimEpoch != 1 || len(w.fake.Received()) != 1 {
		t.Errorf("run at epoch %d, %d messages; want it never claimed again and one message", got.ClaimEpoch, len(w.fake.Received()))
	}
}

func TestAStreamStopsWhenItsRunEndsWhileTheAgentSendsNothing(t *testing.T) {
	t.Parallel()
	deleteAgent := func(w *world) (dbsqlc.Agent, []revisions.Run) {
		row := w.agentRow()
		var ended []revisions.Run
		if err := w.d.InTxWithSavepoints(w.t.Context(), func(q *dbsqlc.Queries, savepoint db.Savepoint) error {
			var err error
			ended, err = w.runs.EndRunsOfDeletedAgent(w.t.Context(), q, savepoint, row.ID)
			return err
		}); err != nil {
			w.t.Fatal(err)
		}
		w.d.Exec(w.t, `DELETE FROM agents WHERE id = $1`, row.ID)
		return row, ended
	}
	endElsewhere := func(w *world, run revisions.Run) {
		if _, err := w.runs.End(w.t.Context(), w.state(run.ID), revisions.Ending{Failure: revisions.FailureRunTimeout, Message: "ended elsewhere"}); err != nil {
			w.t.Fatal(err)
		}
	}
	for _, c := range []struct {
		name      string
		holdEvery time.Duration
		end       func(w *world, run revisions.Run)
	}{
		{name: "it times out at a pass", end: func(w *world, run revisions.Run) {
			w.d.Exec(w.t, `UPDATE run_tokens SET expires_at = clock_timestamp() - interval '1 second', time_limited = true WHERE run_id = $1`, run.ID)
			w.later()
			w.pass()
		}},
		{name: "its agent is deleted", end: func(w *world, _ revisions.Run) {
			row, ended := deleteAgent(w)
			w.dispatcher().CancelTasks(w.t.Context(), row, ended)
		}},
		{name: "its agent is gone at a pass", end: func(w *world, _ revisions.Run) {
			deleteAgent(w)
			w.pass()
		}},
		{name: "it ends elsewhere before a pass", end: func(w *world, run revisions.Run) {
			endElsewhere(w, run)
			w.later()
			w.pass()
		}},
		{name: "it ends elsewhere and no pass runs", holdEvery: 100 * time.Millisecond, end: endElsewhere},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			work, started, _ := holdWork(t)
			w := newWorld(t, a2atest.Script{Binding: a2a.BindingJSONRPC, Streaming: true, Work: work})
			w.refuseCalls(func(method string) bool { return method == "CancelTask" })
			if c.holdEvery > 0 {
				w.dispatcher().holdEvery = c.holdEvery
			}
			run := w.ask(w.owner, "Why is checkout slow?")
			w.pass()
			<-started
			held := w.state(run.ID)
			if !w.dispatcher().streams.live(held) {
				t.Fatal("the run is not followed by its stream")
			}
			c.end(w, run)
			if got := w.terminal(run.ID); !revisions.State(got.State).Terminal() {
				t.Fatalf("the run is %s", got.State)
			}
			w.followersEnd()
			if w.dispatcher().streams.live(held) {
				t.Error("the ended run is still followed by its stream")
			}
		})
	}
}

func TestAnAgentThatRefusesThePushConfigIsPolled(t *testing.T) {
	t.Parallel()
	w := newWorld(t, a2atest.Script{States: []a2a.State{a2a.StateWorking}})
	w.withPushes()
	w.d.Exec(t, `UPDATE agents SET card = jsonb_set(card, '{capabilities,pushNotifications}', 'true'), updated_at = clock_timestamp() WHERE id = $1`, w.agent)
	run := w.ask(w.owner, "Why is checkout slow?")
	w.pass()
	rec := w.record(run)
	if got := w.state(run.ID); got.State != string(revisions.StateRunning) || rec.Follow != followPoll || rec.PushHash != nil || rec.TaskID == "" {
		t.Errorf("run %s followed by %q with hash %v and task %q", got.State, rec.Follow, rec.PushHash != nil, rec.TaskID)
	}
	if got := len(w.fake.Received()); got != 1 {
		t.Errorf("the agent took %d messages", got)
	}
}

func TestTheSendWithoutAPushConfigHasItsOwnTimeToAnswer(t *testing.T) {
	t.Parallel()
	w := newWorld(t, a2atest.Script{States: []a2a.State{a2a.StateWorking}})
	w.withPushes()
	w.d.Exec(t, `UPDATE agents SET card = jsonb_set(card, '{capabilities,pushNotifications}', 'true'), updated_at = clock_timestamp() WHERE id = $1`, w.agent)
	w.dispatcher().sendFor = 500 * time.Millisecond
	slow := func(then func()) func() {
		return func() {
			time.Sleep(300 * time.Millisecond)
			w.mu.Lock()
			w.onCall = then
			w.mu.Unlock()
		}
	}
	run := w.ask(w.owner, "Why is checkout slow?")
	w.onCall = slow(slow(nil))
	w.pass()
	rec := w.record(run)
	if got := w.state(run.ID); got.State != string(revisions.StateRunning) || rec.Follow != followPoll || rec.TaskID == "" {
		t.Errorf("run %s %q followed by %q with task %q", got.State, got.Error.String, rec.Follow, rec.TaskID)
	}
}

func TestADuplicateOrLatePushChangesNothing(t *testing.T) {
	t.Parallel()
	for _, binding := range bindings {
		t.Run(string(binding), func(t *testing.T) {
			t.Parallel()
			w := newWorld(t, a2atest.Script{Binding: binding, Push: true, DuplicatePush: true, States: []a2a.State{a2a.StateWorking, a2a.StateCompleted}})
			pushes := w.withPushes()
			run := w.ask(w.owner, "Why is checkout slow?")
			w.onCall = func() { w.saveFinding(run) }
			w.pass()
			if got := w.terminal(run.ID); got.State != string(revisions.StateSucceeded) {
				t.Fatalf("run %s %q", got.State, got.Error.String)
			}
			<-w.fake.Settled()
			got := pushes.deliveries()
			if len(got) < 4 || len(got)%2 != 0 {
				t.Fatalf("%d deliveries", len(got))
			}
			before := w.snapshot(run.ID)
			for _, p := range got {
				if resp := pushes.post(run.ID, p.authorization, string(p.body)); resp.StatusCode != http.StatusNoContent {
					t.Errorf("a repeated push was answered %d", resp.StatusCode)
				}
			}
			if after := w.snapshot(run.ID); after != before {
				t.Errorf("repeated pushes changed the run from %+v to %+v", before, after)
			}
		})
	}
}

func TestAPushAlreadyAppliedIsNotAppliedAgain(t *testing.T) {
	t.Parallel()
	w := newWorld(t, a2atest.Script{Push: true, States: []a2a.State{a2a.StateWorking}})
	pushes := w.withPushes()
	w.dispatcher().renewEvery = 0
	run := w.ask(w.owner, "Why is checkout slow?")
	w.pass()
	bearer := pushes.bearerOf(run.ID)
	eventually(t, "the agent's pushes", func() bool { return len(pushes.deliveries()) >= 2 })
	w.dispatcher().applying.Wait()
	post := func(body string, want int) {
		t.Helper()
		if resp := pushes.post(run.ID, bearer, body); resp.StatusCode != want {
			t.Fatalf("%s was answered %d, want %d", body, resp.StatusCode, want)
		}
		w.dispatcher().applying.Wait()
	}
	lapsing := func() runSnapshot {
		w.d.Exec(t, `UPDATE runs SET lease_until = clock_timestamp() + interval '5 seconds' WHERE id = $1`, run.ID)
		return w.snapshot(run.ID)
	}
	working := statusBody(w.taskOf(run), "TASK_STATE_WORKING")
	post(working, http.StatusNoContent)
	before := lapsing()
	post(working, http.StatusNoContent)
	if after := w.snapshot(run.ID); after != before {
		t.Errorf("the same push applied twice: %+v, then %+v", before, after)
	}
	post(statusBody(w.taskOf(run), "TASK_STATE_WORKING"), http.StatusNoContent)
	if until := w.leaseUntil(run.ID); !until.After(time.Now().Add(30 * time.Second)) {
		t.Errorf("a new working push left the lease until %v", until)
	}
	before = lapsing()
	post(statusBody("another-task", "TASK_STATE_COMPLETED"), http.StatusNoContent)
	post(fmt.Sprintf(`{"artifactUpdate":{"taskId":%q,"contextId":"c1","artifact":{"artifactId":"a1","parts":[{"text":"one"}]}}}`, w.taskOf(run)), http.StatusNoContent)
	post(`{"statusUpdate":{}}`, http.StatusBadRequest)
	post(`not json`, http.StatusBadRequest)
	post(`{"pad":"`+strings.Repeat("x", pushBytes)+`"}`, http.StatusRequestEntityTooLarge)
	if after := w.snapshot(run.ID); after != before {
		t.Errorf("a push about another task, an artifact or a malformed push changed the run: %+v, then %+v", before, after)
	}
	post(statusBody(w.taskOf(run), "TASK_STATE_COMPLETED"), http.StatusNoContent)
	if got := w.state(run.ID); got.State != string(revisions.StateFailed) || got.FailureCode.String != string(revisions.FailureNoToolCall) {
		t.Errorf("a completed push left the run %s %q", got.State, got.FailureCode.String)
	}
}

func TestWorkingPushesRenewARunAtMostOnceAnInterval(t *testing.T) {
	t.Parallel()
	w := newWorld(t, a2atest.Script{Push: true, States: []a2a.State{a2a.StateWorking}})
	pushes := w.withPushes()
	w.dispatcher().renewEvery = time.Hour
	run := w.ask(w.owner, "Why is checkout slow?")
	w.pass()
	bearer := pushes.bearerOf(run.ID)
	eventually(t, "the agent's pushes", func() bool { return len(pushes.deliveries()) >= 2 })
	w.dispatcher().applying.Wait()
	w.d.Exec(t, `UPDATE runs SET lease_until = clock_timestamp() + interval '5 seconds' WHERE id = $1`, run.ID)
	before := w.snapshot(run.ID)
	for range 3 {
		if resp := pushes.post(run.ID, bearer, statusBody(w.taskOf(run), "TASK_STATE_WORKING")); resp.StatusCode != http.StatusNoContent {
			t.Fatalf("a working push was answered %d", resp.StatusCode)
		}
	}
	w.dispatcher().applying.Wait()
	if after := w.snapshot(run.ID); after != before {
		t.Errorf("working pushes inside the interval renewed the run: %+v, then %+v", before, after)
	}
	completed := statusBody(w.taskOf(run), "TASK_STATE_COMPLETED")
	if resp := pushes.post(run.ID, bearer, completed); resp.StatusCode != http.StatusNoContent {
		t.Fatalf("a completed push was answered %d", resp.StatusCode)
	}
	w.dispatcher().applying.Wait()
	if got := w.state(run.ID); got.State != string(revisions.StateFailed) {
		t.Errorf("a completed push inside the interval left the run %s", got.State)
	}
}

func TestAPushThatFindsEveryApplySlotTakenIsAnsweredAndLeftForTheNextPoll(t *testing.T) {
	t.Parallel()
	w := newWorld(t, a2atest.Script{Push: true, States: []a2a.State{a2a.StateWorking}})
	pushes := w.withPushes()
	run := w.ask(w.owner, "Why is checkout slow?")
	w.pass()
	bearer := pushes.bearerOf(run.ID)
	eventually(t, "the agent's pushes", func() bool { return len(pushes.deliveries()) >= 2 })
	w.dispatcher().applying.Wait()
	w.dispatcher().slotWait = 50 * time.Millisecond
	for range cap(w.dispatcher().applySlots) {
		w.dispatcher().applySlots <- struct{}{}
	}
	completed := statusBody(w.taskOf(run), "TASK_STATE_COMPLETED")
	if resp := pushes.post(run.ID, bearer, completed); resp.StatusCode != http.StatusNoContent {
		t.Fatalf("a push with every slot taken was answered %d", resp.StatusCode)
	}
	w.dispatcher().applying.Wait()
	if got := w.state(run.ID); got.State != string(revisions.StateRunning) {
		t.Fatalf("a push with every slot taken moved the run to %s", got.State)
	}
	for range cap(w.dispatcher().applySlots) {
		w.dispatcher().freeSlot()
	}
	if resp := pushes.post(run.ID, bearer, completed); resp.StatusCode != http.StatusNoContent {
		t.Fatalf("the same push again was answered %d", resp.StatusCode)
	}
	w.dispatcher().applying.Wait()
	if got := w.state(run.ID); got.State != string(revisions.StateFailed) {
		t.Errorf("the push sent again once a slot was free left the run %s", got.State)
	}
}

func TestARunLockWaitsOnlyAsLongAsItsContext(t *testing.T) {
	t.Parallel()
	var locks runLocks
	id := pgtype.UUID{Bytes: [16]byte{7}, Valid: true}
	unlock, err := locks.lock(t.Context(), id)
	if err != nil {
		t.Fatal(err)
	}
	short, cancel := context.WithTimeout(t.Context(), 50*time.Millisecond)
	defer cancel()
	if _, err := locks.lock(short, id); !errors.Is(err, context.DeadlineExceeded) {
		t.Errorf("a second lock while held = %v", err)
	}
	unlock()
	again, err := locks.lock(t.Context(), id)
	if err != nil {
		t.Fatal(err)
	}
	again()
	if len(locks.locks) != 0 {
		t.Errorf("%d locks kept after every holder left", len(locks.locks))
	}
}

func TestAPushWithoutTheRunsBearerIsRefusedAndChangesNothing(t *testing.T) {
	t.Parallel()
	w := newWorld(t, a2atest.Script{Push: true, States: []a2a.State{a2a.StateWorking}})
	pushes := w.withPushes()
	run := w.ask(w.owner, "Why is checkout slow?")
	other := w.ask(w.user("Bo"), "What is failing?")
	w.pass()
	completed := statusBody(w.taskOf(run), "TASK_STATE_COMPLETED")
	stranger, _ := a2a.NewPushToken()
	eventually(t, "both runs' pushes", func() bool { return len(pushes.deliveries()) >= 4 })
	w.dispatcher().applying.Wait()
	before := w.snapshot(run.ID)
	for _, c := range []struct {
		name          string
		run           pgtype.UUID
		authorization string
	}{
		{"a wrong bearer", run.ID, "Bearer " + stranger},
		{"no bearer", run.ID, ""},
		{"a run token", run.ID, "Bearer obt_" + strings.Repeat("x", 43)},
		{"an unknown run", pgtype.UUID{Bytes: [16]byte{9}, Valid: true}, pushes.bearerOf(run.ID)},
		{"the bearer of another run", run.ID, pushes.bearerOf(other.ID)},
	} {
		resp := pushes.post(c.run, c.authorization, completed)
		if resp.StatusCode != http.StatusUnauthorized || resp.Header.Get("WWW-Authenticate") != "Bearer" {
			t.Errorf("%s: answered %d", c.name, resp.StatusCode)
		}
	}
	for _, path := range []string{"/a2a/push/" + workspace.Default().ID.String() + "/not-a-run", "/a2a/push/not-a-workspace/" + run.ID.String()} {
		if resp := pushes.postTo(path, pushes.bearerOf(run.ID), completed); resp.StatusCode != http.StatusUnauthorized {
			t.Errorf("%s: answered %d", path, resp.StatusCode)
		}
	}
	get, _ := http.NewRequestWithContext(t.Context(), http.MethodGet, pushes.srv.URL+pushPath(workspace.Default(), run.ID), nil)
	if resp, err := http.DefaultClient.Do(get); err != nil || resp.StatusCode != http.StatusMethodNotAllowed {
		t.Errorf("a GET: %v, %v", resp, err)
	} else {
		_ = resp.Body.Close()
	}
	if after := w.snapshot(run.ID); after != before || after.state != string(revisions.StateRunning) {
		t.Errorf("refused pushes changed the run from %+v to %+v", before, after)
	}
}

type finishedIn struct {
	Finisher
	mu  sync.Mutex
	ctx []context.Context
}

func (f *finishedIn) Finish(ctx context.Context, req revisions.Request, in tools.RunFinish) (tools.RunFinished, error) {
	f.mu.Lock()
	f.ctx = append(f.ctx, ctx)
	f.mu.Unlock()
	return f.Finisher.Finish(ctx, req, in)
}

func TestAPushIsAppliedAsTheServersOwnWorkInTheRunsWorkspace(t *testing.T) {
	t.Parallel()
	w := newWorld(t, a2atest.Script{Push: true, States: []a2a.State{a2a.StateWorking, a2a.StateCompleted}})
	finished := &finishedIn{Finisher: w.finisher}
	w.finisher = finished
	w.withPushes()
	run := w.ask(w.owner, "Why is checkout slow?")
	w.pass()
	if got := w.terminal(run.ID); !revisions.State(got.State).Terminal() {
		t.Fatalf("the run is %s", got.State)
	}
	w.dispatcher().applying.Wait()
	finished.mu.Lock()
	defer finished.mu.Unlock()
	if len(finished.ctx) != 1 {
		t.Fatalf("the run was finished %d times", len(finished.ctx))
	}
	ctx := finished.ctx[0]
	if in, ok := workspace.From(ctx); !ok || in != workspace.Default() {
		t.Errorf("the push was applied in workspace %v, %v", in.ID, ok)
	}
	if scope, ok := audit.ScopeOf(ctx); ok {
		t.Errorf("the push was applied in the audit scope of its request: %+v", scope)
	}
}

func TestAPushReachesOnlyTheRunOfTheWorkspaceItNames(t *testing.T) {
	t.Parallel()
	w := newWorld(t, a2atest.Script{Push: true, States: []a2a.State{a2a.StateWorking}})
	b, agent := w.withWorkspace()
	pushes := w.withPushes()
	inB := workspace.With(t.Context(), b)
	run := w.askIn(inB, agent, w.owner, "Why is checkout slow in B?")
	if err := w.dispatcher().Pass(inB); err != nil {
		t.Fatal(err)
	}
	bearer := pushes.bearerOf(run.ID)
	eventually(t, "the agent's pushes", func() bool { return len(pushes.deliveries()) >= 2 })
	w.dispatcher().applying.Wait()
	for _, p := range pushes.deliveries() {
		if p.path != pushPath(b, run.ID) || p.status != http.StatusNoContent {
			t.Errorf("the agent pushed to %s and was answered %d", p.path, p.status)
		}
	}
	stateInB := func() revisions.Run {
		got, err := w.runs.GetByID(inB, run.ID)
		if err != nil {
			t.Fatal(err)
		}
		return got
	}
	rec, err := w.dispatcher().taskOf(inB, stateInB())
	if err != nil {
		t.Fatal(err)
	}
	completed := statusBody(rec.TaskID, "TASK_STATE_COMPLETED")
	for _, other := range []workspace.Workspace{workspace.Default(), {ID: uuid.New()}} {
		if resp := pushes.postTo(pushPath(other, run.ID), bearer, completed); resp.StatusCode != http.StatusUnauthorized {
			t.Errorf("a push naming workspace %s was answered %d", other.ID, resp.StatusCode)
		}
	}
	w.dispatcher().applying.Wait()
	if got := stateInB(); got.State != string(revisions.StateRunning) {
		t.Fatalf("a push naming another workspace moved the run to %s", got.State)
	}
	if resp := pushes.postTo(pushPath(b, run.ID), bearer, completed); resp.StatusCode != http.StatusNoContent {
		t.Fatalf("the push naming the run's workspace was answered %d", resp.StatusCode)
	}
	w.dispatcher().applying.Wait()
	if got := stateInB(); got.State != string(revisions.StateFailed) || got.FailureCode.String != string(revisions.FailureNoToolCall) {
		t.Errorf("a completed push left the run %s %q", got.State, got.FailureCode.String)
	}
}

func TestAPushForAnEarlierClaimOfTheRunChangesNothing(t *testing.T) {
	t.Parallel()
	w := newWorld(t, a2atest.Script{Push: true, States: []a2a.State{a2a.StateWorking}})
	pushes := w.withPushes()
	run := w.ask(w.owner, "Why is checkout slow?")
	w.pass()
	earlier, task := pushes.bearerOf(run.ID), w.taskOf(run)
	eventually(t, "the first claim's pushes", func() bool { return len(pushes.deliveries()) >= 2 })
	w.dispatcher().applying.Wait()

	w.d.Exec(t, `UPDATE runs SET lease_until = clock_timestamp() - interval '1 second' WHERE id = $1`, run.ID)
	taken, found, err := w.claims.Take(t.Context(), claimerOf(w.agentRow()))
	if err != nil || !found || taken.Claimed.Row.ClaimEpoch != 2 {
		t.Fatalf("take again = %v, %v", found, err)
	}
	agent, card, err := w.dispatcher().dial(t.Context(), w.agentRow())
	if err != nil {
		t.Fatal(err)
	}
	w.dispatcher().handOff(t.Context(), w.agentRow(), agent, card, taken)
	eventually(t, "the second claim's pushes", func() bool {
		n := 0
		for _, p := range pushes.deliveries() {
			if p.path == pushPath(workspace.Default(), run.ID) && p.authorization != earlier {
				n++
			}
		}
		return n >= 2
	})
	w.dispatcher().applying.Wait()
	before := w.snapshot(run.ID)
	for _, body := range []string{statusBody(task, "TASK_STATE_COMPLETED"), statusBody(w.taskOf(run), "TASK_STATE_COMPLETED")} {
		if resp := pushes.post(run.ID, earlier, body); resp.StatusCode != http.StatusUnauthorized {
			t.Errorf("a push with the earlier claim's bearer was answered %d", resp.StatusCode)
		}
	}
	if after := w.snapshot(run.ID); after != before || after.epoch != 2 || after.state != string(revisions.StateRunning) {
		t.Errorf("a push for the earlier claim changed the run from %+v to %+v", before, after)
	}
}

func TestPushesAreRateLimitedPerClient(t *testing.T) {
	t.Parallel()
	w := newWorld(t, a2atest.Script{States: []a2a.State{a2a.StateWorking}})
	pushes := w.withPushes()
	w.dispatcher().pushLimit = ratelimit.Gate{PerClient: ratelimit.New(1, time.Minute, nil), Total: ratelimit.NewShared(10, time.Minute, nil)}
	id := pgtype.UUID{Bytes: [16]byte{9}, Valid: true}
	if resp := pushes.post(id, "", "{}"); resp.StatusCode != http.StatusUnauthorized {
		t.Errorf("the first push was answered %d", resp.StatusCode)
	}
	if resp := pushes.post(id, "", "{}"); resp.StatusCode != http.StatusTooManyRequests || resp.Header.Get("Retry-After") == "" {
		t.Errorf("a push past the limit was answered %d, Retry-After %q", resp.StatusCode, resp.Header.Get("Retry-After"))
	}
}

func TestAPushWithTheRightTokenForAnEarlierClaimIsRefusedWithoutCountingAsAMiss(t *testing.T) {
	t.Parallel()
	w := newWorld(t, a2atest.Script{Push: true, States: []a2a.State{a2a.StateWorking}})
	pushes := w.withPushes()
	run := w.ask(w.owner, "Why is checkout slow?")
	w.pass()
	bearer := pushes.bearerOf(run.ID)
	eventually(t, "the agent's pushes", func() bool { return len(pushes.deliveries()) >= 1 })
	w.dispatcher().applying.Wait()
	w.d.Exec(t, `UPDATE runs SET session = jsonb_set(session, '{a2a,claim_epoch}', '0') WHERE id = $1`, run.ID)
	w.dispatcher().pushMisses = ratelimit.NewShared(1, time.Minute, nil)
	working := statusBody(w.taskOf(run), "TASK_STATE_WORKING")
	for i := range 3 {
		if resp := pushes.post(run.ID, bearer, working); resp.StatusCode != http.StatusUnauthorized {
			t.Errorf("push %d for an earlier claim was answered %d, want 401", i, resp.StatusCode)
		}
	}
}

func TestAClientWhosePushesFailVerificationIsRefusedBeforeItSpendsTheTotal(t *testing.T) {
	t.Parallel()
	w := newWorld(t, a2atest.Script{Push: true, States: []a2a.State{a2a.StateWorking}})
	pushes := w.withPushes()
	run := w.ask(w.owner, "Why is checkout slow?")
	w.pass()
	bearer := pushes.bearerOf(run.ID)
	eventually(t, "the agent's pushes", func() bool { return len(pushes.deliveries()) >= 2 })
	w.dispatcher().applying.Wait()
	total := ratelimit.NewShared(4, time.Minute, nil)
	w.dispatcher().pushLimit = ratelimit.Gate{PerClient: ratelimit.New(100, time.Minute, nil), Total: total}
	w.dispatcher().pushMisses = ratelimit.NewShared(2, time.Minute, nil)
	working := statusBody(w.taskOf(run), "TASK_STATE_WORKING")
	stranger, _ := a2a.NewPushToken()
	for i, c := range []struct {
		authorization string
		want          int
	}{
		{bearer, http.StatusNoContent},
		{"Bearer " + stranger, http.StatusUnauthorized},
		{"", http.StatusUnauthorized},
		{"Bearer " + stranger, http.StatusTooManyRequests},
		{bearer, http.StatusTooManyRequests},
	} {
		if resp := pushes.post(run.ID, c.authorization, working); resp.StatusCode != c.want {
			t.Errorf("push %d was answered %d, want %d", i, resp.StatusCode, c.want)
		}
	}
	w.dispatcher().applying.Wait()
	if total.Spent(t.Context(), "") {
		t.Error("the pushes refused for their misses spent the total")
	}
}
