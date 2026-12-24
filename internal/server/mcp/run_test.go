package mcp

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/observebase/observebase/internal/agent/tools"
	"github.com/observebase/observebase/internal/auth"
	"github.com/observebase/observebase/internal/revisions"
)

const listFoldersCall = `{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"list_folders","arguments":{}}}`

func (w *world) claimToken() string {
	w.t.Helper()
	offer, err := w.claims.Claim(w.t.Context(), w.claims.BuiltIn(), 0)
	if err != nil || offer.Session == nil {
		w.t.Fatalf("claim = %+v, %v", offer, err)
	}
	return offer.Session.Token
}

func (w *world) stepMessages(runID string) []string {
	w.t.Helper()
	var raw []byte
	if err := w.d.SQLDB(w.t).QueryRowContext(w.t.Context(), `SELECT coalesce(jsonb_agg(e.data || jsonb_build_object('tool', e.tool, 'status', e.status) ORDER BY e.seq), '[]') FROM run_events e WHERE e.run_id = $1 AND e.kind = 'step'`, runID).Scan(&raw); err != nil {
		w.t.Fatal(err)
	}
	var steps []revisions.Step
	if err := json.Unmarshal(raw, &steps); err != nil {
		w.t.Fatal(err)
	}
	out := make([]string, len(steps))
	for i, s := range steps {
		out[i] = s.Tool + ": " + s.Message
	}
	return out
}

func claimedSession(t *testing.T, s *session, wantRun string) string {
	t.Helper()
	offer := body(t, s.call("claim_run", map[string]any{"wait_seconds": 0}, nil))
	run, _ := offer["run"].(map[string]any)
	sess, _ := offer["session"].(map[string]any)
	token, _ := sess["token"].(string)
	if run["id"] != wantRun || token == "" {
		t.Fatalf("claim_run = %v", offer)
	}
	return token
}

func TestARunTokenServesItsRunsToolsAndHintsCountOnlyForTheBuiltInAgent(t *testing.T) {
	w := newWorld(t, options{audit: true})
	ed := w.user("ed", auth.RoleEditor)
	grantID, oauth := w.oauthGrant(ed, "Cursor", "direct")
	builtIn := w.start(ed, "Checkout latency by pod")

	harness := w.connect(harnessToken, nil)
	claimTools := slices.Sorted(func(yield func(string) bool) {
		for name := range harness.names() {
			if !yield(name) {
				return
			}
		}
	})
	if strings.Join(claimTools, ",") != "claim_draft,claim_model_list,claim_run,finish_draft,finish_model_list,finish_run,get_run_brief,release_run,report_run" {
		t.Errorf("the harness lists %v", claimTools)
	}
	builtInToken := claimedSession(t, harness, builtIn)
	connected := w.start(ed, "Errors by service")
	w.d.Exec(t, `INSERT INTO agents (workspace_id, name, owner_kind, cost_cap_usd, grant_id, kind) SELECT workspace_id, 'Connected', 'user', 1, $2::uuid, 'mcp' FROM runs WHERE id = $1
		AND NOT EXISTS (SELECT 1 FROM agents WHERE grant_id = $2::uuid)`, connected, grantID)
	w.d.Exec(t, `UPDATE runs SET agent_id = (SELECT id FROM agents WHERE grant_id = $2::uuid) WHERE id = $1`, connected, grantID)
	connectedToken := claimedSession(t, w.connect(oauth, nil), connected)

	hint := map[string]any{callMetaKey: map[string]any{"step": "Looked for a folder"}, turnMetaKey: map[string]any{"id": "turn-1", "calls": 1, "saves": 0}}
	cases := []struct {
		runID, token, step, origin string
	}{
		{builtIn, builtInToken, "list_folders: Looked for a folder", "agent"},
		{connected, connectedToken, "list_folders: Listed 2 folders", "mcp"},
	}
	for _, tc := range cases {
		s := w.connect(tc.token, nil)
		listed := s.names()
		if _, ok := listed["create_dashboard"]; !ok {
			t.Errorf("a new dashboard run does not list create_dashboard")
		}
		if _, ok := listed["claim_run"]; ok {
			t.Errorf("a run lists claim_run")
		}
		if _, ok := listed["list_threads"]; !ok {
			t.Errorf("a run does not list list_threads")
		}
		if _, ok := listed["list_mcp_sources"]; !ok {
			t.Errorf("a new dashboard run in its chat does not list list_mcp_sources")
		}
		res := s.call("list_folders", map[string]any{}, hint)
		if res.IsError || res.Meta == nil || res.Meta.AdditionalFields[runMetaKey] == nil {
			t.Errorf("run call = %s with meta %+v", text(res), res.Meta)
		}
		if steps := w.stepMessages(tc.runID); !slices.Contains(steps, tc.step) {
			t.Errorf("run %s steps = %v, want %q", tc.runID, steps, tc.step)
		}
	}
	w.flush()
	for _, tc := range cases {
		if n := w.count(`SELECT count(*) FROM audit_events WHERE action = 'agent.tool_call' AND run_id = $1 AND origin = $2 AND target_id = 'list_folders' AND outcome = 'success'`, tc.runID, tc.origin); n != 1 {
			t.Errorf("run %s audited %d list_folders calls from %s", tc.runID, n, tc.origin)
		}
	}
	if n := w.count(`SELECT count(*) FROM audit_events WHERE action = 'agent.tool_call' AND target_id = 'claim_run'`); n != 0 {
		t.Errorf("claim_run was audited %d times", n)
	}
}

func TestARunWhoseSessionCannotOpenIsRefusedBeforeAnyTool(t *testing.T) {
	t.Parallel()
	w := newWorld(t, options{})
	ed := w.user("ed", auth.RoleEditor)
	w.start(ed, "Checkout latency")
	token := w.claimToken()

	w.sessions.failScope(tools.ErrRunEnded)
	ended := w.raw(raw{header: "Bearer " + token, body: listFoldersCall})
	w.sessions.failScope(errors.New("session row lost"))
	broken := w.raw(raw{header: "Bearer " + token, body: listFoldersCall})
	w.sessions.failScope(nil)
	works := w.raw(raw{header: "Bearer " + token, body: listFoldersCall})

	if got := readAll(t, ended); ended.StatusCode != http.StatusConflict || got["code"] != "run_ended" {
		t.Errorf("an ended run = %d %v", ended.StatusCode, got)
	}
	if got := readAll(t, broken); broken.StatusCode != http.StatusInternalServerError || got["code"] != "internal" {
		t.Errorf("a broken session = %d %v", broken.StatusCode, got)
	}
	if works.StatusCode != http.StatusOK || !strings.Contains(string(works.body), "General") {
		t.Errorf("a working session = %d", works.StatusCode)
	}
	w.logs.AssertSafeFailure(t, w.logs.Find(t, "open run session"), "run_scope_failed", "session row lost")
}

func TestAServerWithoutRunSessionsRefusesRunTokens(t *testing.T) {
	t.Parallel()
	w := newWorld(t, options{noRuns: true})
	ed := w.user("ed", auth.RoleEditor)
	w.start(ed, "Checkout latency")

	res := w.raw(raw{header: "Bearer " + w.claimToken(), body: listFoldersCall})

	if got := readAll(t, res); res.StatusCode != http.StatusInternalServerError || got["code"] != "internal" {
		t.Errorf("a run token without sessions = %d %v", res.StatusCode, got)
	}
	w.logs.AssertSafeFailure(t, w.logs.Find(t, "open run session"), "run_scope_failed")
}

func TestARunGetsAtMostEightCallsAtOnceAndACancelledCallIsLoggedAsSuch(t *testing.T) {
	t.Parallel()
	w := newWorld(t, options{})
	ed := w.user("ed", auth.RoleEditor)
	w.start(ed, "Checkout latency")
	header := "Bearer " + w.claimToken()
	held, release := w.sessions.holdCalls()

	ctx, cancel := context.WithCancel(t.Context())
	gone := make(chan struct{})
	go func() {
		defer close(gone)
		w.raw(raw{header: header, body: listFoldersCall, ctx: ctx})
	}()
	<-held
	cancel()
	<-gone
	eventually(t, "the cancelled call's log line", func() bool { return strings.Contains(w.logs.String(), "mcp tool call canceled by client") })

	var wg sync.WaitGroup
	statuses := make(chan int, maxInFlight)
	for range maxInFlight {
		wg.Go(func() { statuses <- w.raw(raw{header: header, body: listFoldersCall}).StatusCode })
	}
	for range maxInFlight {
		<-held
	}
	refused := w.raw(raw{header: header, body: listFoldersCall})
	close(release)
	wg.Wait()
	close(statuses)

	got := readAll(t, refused)
	e, _ := got["error"].(map[string]any)
	data, _ := e["data"].(map[string]any)
	if refused.StatusCode != http.StatusTooManyRequests || refused.Header.Get("Retry-After") != "1" || data["code"] != "too_many_requests" {
		t.Errorf("a ninth call = %d %v", refused.StatusCode, got)
	}
	for status := range statuses {
		if status != http.StatusOK {
			t.Errorf("a held call answered %d", status)
		}
	}
}

func TestTheServerAnswersBusyPastItsTotalButAClaimPollStillGetsThrough(t *testing.T) {
	t.Parallel()
	w := newWorld(t, options{})
	runs := maxTotalInFlight / maxInFlight
	headers := make([]string, runs)
	for i := range runs {
		w.start(w.user(fmt.Sprintf("user-%d", i), auth.RoleEditor), "Checkout latency")
		headers[i] = "Bearer " + w.claimToken()
	}
	_, key := w.key("bot", auth.RoleViewer, false)
	harness := w.connect(harnessToken, nil)
	held, release := w.sessions.holdCalls()

	var wg sync.WaitGroup
	for _, header := range headers {
		for range maxInFlight {
			wg.Go(func() { w.raw(raw{header: header, body: listFoldersCall}) })
		}
	}
	for range maxTotalInFlight {
		<-held
	}
	busy := w.raw(raw{header: "Bearer " + key, body: listFoldersCall})
	poll := harness.call("claim_run", map[string]any{"wait_seconds": 0}, nil)
	close(release)
	wg.Wait()

	got := readAll(t, busy)
	e, _ := got["error"].(map[string]any)
	data, _ := e["data"].(map[string]any)
	if busy.StatusCode != http.StatusServiceUnavailable || busy.Header.Get("Retry-After") != "1" || data["code"] != "busy" {
		t.Errorf("a call past the total = %d %v", busy.StatusCode, got)
	}
	if poll.IsError {
		t.Errorf("a claim poll while busy = %s", text(poll))
	}
	if after := w.raw(raw{header: "Bearer " + key, body: listFoldersCall}); after.StatusCode != http.StatusOK {
		t.Errorf("a call after the release = %d", after.StatusCode)
	}
}

func TestARunCallsCodeRunMetaGroupsItsStepOnlyWhenItIsAUUID(t *testing.T) {
	t.Parallel()
	w := newWorld(t, options{})
	ed := w.user("ed", auth.RoleEditor)
	runID := w.start(ed, "Checkout latency")
	s := w.connect(w.claimToken(), nil)
	program := "6f1d2c3b-4a5e-4f60-8172-93a4b5c6d7e8"

	for _, meta := range []map[string]any{
		{codeRunKey: program},
		{codeRunKey: program, callMetaKey: map[string]any{"step": "Looked for a folder"}},
		nil,
		{codeRunKey: "not-a-uuid"},
		{codeRunKey: map[string]any{"id": program}},
		{codeRunKey: strings.ToUpper(program)},
	} {
		if res := s.call("list_folders", map[string]any{}, meta); res.IsError {
			t.Fatalf("list_folders with %v = %s", meta, text(res))
		}
	}

	rows, err := w.d.SQLDB(t).QueryContext(t.Context(), `SELECT coalesce(data->>'code_run', '') FROM run_events WHERE run_id = $1 AND kind = 'step' ORDER BY seq`, runID)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = rows.Close() }()
	var got []string
	for rows.Next() {
		var codeRun string
		if err := rows.Scan(&codeRun); err != nil {
			t.Fatal(err)
		}
		got = append(got, codeRun)
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	if want := []string{program, program, "", "", "", ""}; !slices.Equal(got, want) {
		t.Errorf("code runs = %q, want %q", got, want)
	}
}
