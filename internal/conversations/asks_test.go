package conversations_test

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"

	"github.com/observebase/observebase/internal/auth"
	"github.com/observebase/observebase/internal/observations"
	"github.com/observebase/observebase/internal/revisions"
)

func TestAskingTheBuiltInAgentWithoutAModelProviderSavesTheMessageWithARefusal(t *testing.T) {
	t.Parallel()
	w := newWorld(t, false)
	ed := w.user(t, "ed", auth.RoleEditor)
	board := w.dashboard(t, ed, w.general, "Checkout")
	const body = `{"target":"dashboard:%s","client_id":"0190a5c0-0000-7000-8000-0000000000a1","body":"@observer why is it slow?"}`
	req := strings.Replace(body, "%s", board.String(), 1)

	first := w.open(t, "ed", req)

	if first.To != "agent" || first.Message.Run != nil || first.Message.RunRefusal == nil ||
		first.Message.RunRefusal.Code != "agent_unavailable" || first.Message.RunRefusal.Message != revisions.ErrUnavailable.Error() {
		t.Errorf("first = %+v to %q", first.Message, first.To)
	}
	if first.Thread.Agent != nil {
		t.Errorf("agent = %+v, want none", first.Thread.Agent)
	}
	rec := w.api.do(t, "ed", "POST", "/api/v1/threads", req)
	wantStatus(t, rec, http.StatusOK)
	again := decode[opened](t, rec)
	if !again.Replayed || again.To != "agent" || again.Message.RunRefusal == nil || again.Message.RunRefusal.Code != "agent_unavailable" {
		t.Errorf("again = %+v", again)
	}
	reply := w.reply(t, "ed", first.Thread.ID, `{"to":"agent","body":"please"}`)
	if reply.Message.RunRefusal == nil || reply.Message.RunRefusal.Code != "agent_unavailable" {
		t.Errorf("reply to the agent = %+v", reply.Message)
	}
	if n := w.count(t, `SELECT count(*) FROM runs`); n != 0 {
		t.Errorf("runs = %d", n)
	}
	if n := w.count(t, `SELECT count(*) FROM messages WHERE refs #>> '{run_refusal,code}' = 'agent_unavailable'`); n != 2 {
		t.Errorf("stored refusals = %d", n)
	}
}

func TestAMentionStartsARunAndTheThreadFollowsItsAgentUntilAMessageGoesToEveryone(t *testing.T) {
	t.Parallel()
	w := newWorld(t, true)
	ed := w.user(t, "ed", auth.RoleEditor)
	w.user(t, "co", auth.RoleCommenter)
	board := w.dashboard(t, ed, w.general, "Checkout")

	first := w.open(t, "co", `{"target":"dashboard:`+board.String()+`","panel_id":"note","model":"model-b","effort":"high","body":"@observer why is it slow?"}`)

	if first.To != "agent" || first.Message.Run == nil || first.Message.Run.Status != "queued" || first.Message.Run.AssignedKind != "builtin" || first.Message.RunRefusal != nil {
		t.Fatalf("first = %+v", first.Message)
	}
	if a := first.Thread.Agent; a == nil || a.Kind != "builtin" || a.ID != nil || a.State != "following" {
		t.Errorf("agent = %+v", a)
	}
	run := first.Message.Run.ID
	if got := w.text(t, `SELECT concat_ws('|', run_prompt(input, message_id), intent, run_trigger(id, origin), input->>'panel_id', model, effort, run_thread_message_id(input)::text, coalesce(input->>'thread_context', '-')) FROM runs WHERE id = $1`, run); got != "why is it slow?|ask|mention|note|model-b|high|"+first.Message.ID+"|-" {
		t.Errorf("run = %q", got)
	}
	if n := w.count(t, `SELECT count(*) FROM audit_events WHERE action = 'thread.agent_set'`); n != 1 {
		t.Errorf("thread.agent_set = %d", n)
	}

	plain := w.reply(t, "co", first.Thread.ID, `{"body":"and since when?"}`)
	if plain.To != "agent" || plain.Message.Run == nil {
		t.Fatalf("a plain reply did not ask the thread's agent: %+v", plain)
	}
	if ctx := w.text(t, `SELECT coalesce(input->>'thread_context', '-') FROM runs WHERE id = $1`, plain.Message.Run.ID); ctx != "-" {
		t.Errorf("thread_context = %q", ctx)
	}

	fyi := w.reply(t, "ed", first.Thread.ID, `{"to":"everyone","body":"I am on it"}`)
	if fyi.To != "everyone" || fyi.Message.Run != nil || !fyi.Thread.AgentOff || fyi.Thread.Agent == nil || fyi.Thread.Agent.State != "off" {
		t.Errorf("to everyone = %+v %+v", fyi.Thread, fyi.Message)
	}
	quiet := w.reply(t, "co", first.Thread.ID, `{"body":"thanks"}`)
	if quiet.To != "everyone" || quiet.Message.Run != nil {
		t.Errorf("a plain reply after everyone asked %+v", quiet)
	}
	back := w.reply(t, "co", first.Thread.ID, `{"to":"agent","body":"one more"}`)
	if back.Message.Run == nil || back.Thread.AgentOff || back.Thread.Agent.State != "following" {
		t.Errorf("to agent = %+v %+v", back.Thread, back.Message)
	}
	if n := w.count(t, `SELECT count(*) FROM runs`); n != 3 {
		t.Errorf("runs = %d", n)
	}
	listed := w.list(t, "co", "target=dashboard:"+board.String())
	if listed.Messages[0].Run == nil || listed.Messages[0].Run.ID != run {
		t.Errorf("listed run = %+v", listed.Messages[0].Run)
	}
}

func TestAMentionOnAnObservationAsksAboutItAndOtherTargetsCannotAsk(t *testing.T) {
	t.Parallel()
	w := newWorld(t, true)
	ed := w.user(t, "ed", auth.RoleEditor)
	board := w.dashboard(t, ed, w.general, "Checkout")
	obs := w.observation(t, ed, w.general, "Outage")

	on := w.open(t, "ed", `{"target":"observation:`+obs.String()+`","body":"@observer what broke?"}`)

	if on.Message.Run == nil {
		t.Fatalf("observation ask = %+v", on.Message)
	}
	if got := w.text(t, `SELECT concat_ws('|', subject_observation_id::text, coalesce(observation_id::text, '-'), kind = 'investigate') FROM runs WHERE id = $1`, on.Message.Run.ID); got != obs.String()+"|-|f" {
		t.Errorf("run = %q", got)
	}
	for _, target := range []string{"annotation:" + w.annotation(t, ed, board).String(), "proposal:" + w.proposal(t, ed, board).String()} {
		got := w.open(t, "ed", `{"target":"`+target+`","body":"@observer look"}`)
		if got.Message.Run != nil || got.Message.RunRefusal == nil || got.Message.RunRefusal.Code != "mention_target_unsupported" ||
			got.Message.RunRefusal.Message != "agents can be asked from dashboard and observation threads" {
			t.Errorf("%s = %+v", target, got.Message)
		}
	}
}

func TestAUserAsksOnlyTheirOwnConnectedAgent(t *testing.T) {
	t.Parallel()
	w := newWorld(t, false)
	alice := w.user(t, "alice", auth.RoleEditor)
	w.user(t, "bob", auth.RoleEditor)
	w.key(t, "deploy", auth.RoleEditor)
	board := w.dashboard(t, alice, w.general, "Checkout")
	grant := w.grant(t, alice, "claude-desktop")
	mention := "@[Desk](mcp:" + grant.String() + ")"

	first := w.open(t, "alice", `{"target":"dashboard:`+board.String()+`","body":"`+mention+` check the errors"}`)

	if first.Message.Run == nil || first.Message.Run.AssignedKind != "mcp" {
		t.Fatalf("first = %+v", first.Message)
	}
	if m := first.Message.Mentions; len(m) != 1 || m[0].Kind != "mcp" || m[0].Name != "claude-desktop" || m[0].ID != grant.String() {
		t.Errorf("mentions = %+v", m)
	}
	if a := first.Thread.Agent; a == nil || a.Kind != "mcp" || a.ID == nil || *a.ID != grant.String() {
		t.Errorf("agent = %+v", a)
	}
	if got := w.text(t, `SELECT run_prompt(input, message_id) FROM runs WHERE id = $1`, first.Message.Run.ID); got != "check the errors" {
		t.Errorf("prompt = %q", got)
	}

	bobs := w.reply(t, "bob", first.Thread.ID, `{"body":"and the latency?"}`)
	if bobs.Message.Run != nil || bobs.Message.RunRefusal == nil || bobs.Message.RunRefusal.Code != "agent_not_yours" {
		t.Errorf("bob's reply = %+v", bobs.Message)
	}
	for _, as := range []string{"bob", "deploy"} {
		rec := w.api.do(t, as, "POST", "/api/v1/threads/"+first.Thread.ID+"/messages", `{"body":"`+mention+` again"}`)
		wantError(t, rec, http.StatusUnprocessableEntity, "invalid_mention", "you can mention only your own connected agents and service accounts that take runs")
	}

	w.exec(t, `UPDATE oauth_grants SET revoked_at = now(), revoked_reason = 'user' WHERE id = $1`, grant)
	gone := w.reply(t, "alice", first.Thread.ID, `{"body":"still there?"}`)
	if gone.Message.Run != nil || gone.Message.RunRefusal == nil || gone.Message.RunRefusal.Code != "agent_unavailable" ||
		gone.Message.RunRefusal.Message != revisions.ErrAssigneeUnavailable.Error() || gone.Thread.Agent != nil {
		t.Errorf("after the revoke = %+v %+v", gone.Thread, gone.Message)
	}
	if n := w.count(t, `SELECT count(*) FROM runs`); n != 1 {
		t.Errorf("runs = %d", n)
	}
}

func TestAServiceAccountIsAskedOnlyWhileItTakesRuns(t *testing.T) {
	t.Parallel()
	w := newWorld(t, false)
	ed := w.user(t, "ed", auth.RoleEditor)
	board := w.dashboard(t, ed, w.general, "Checkout")
	pager := w.runner(t, "pager")
	idle := w.uuid(t, `INSERT INTO service_accounts (name, workspace_id) VALUES ('idle', '00000000-0000-0000-0000-000000000001') RETURNING id`)

	first := w.open(t, "ed", `{"target":"dashboard:`+board.String()+`","body":"@[Whatever](service_account:`+pager.String()+`) look"}`)

	if first.Message.Run == nil || first.Message.Run.AssignedKind != "service_account" || first.Message.Mentions[0].Name != "pager" {
		t.Fatalf("first = %+v", first.Message)
	}
	wantError(t, w.api.do(t, "ed", "POST", "/api/v1/threads/"+first.Thread.ID+"/messages", `{"body":"@[Idle](service_account:`+idle.String()+`) look"}`),
		http.StatusUnprocessableEntity, "invalid_mention", "")

	w.exec(t, `UPDATE service_accounts SET takes_runs = false WHERE id = $1`, pager)
	gone := w.reply(t, "ed", first.Thread.ID, `{"body":"again"}`)
	if gone.Message.RunRefusal == nil || gone.Message.RunRefusal.Code != "agent_unavailable" || gone.Thread.Agent != nil {
		t.Errorf("after it stopped taking runs = %+v %+v", gone.Thread, gone.Message)
	}
	if fyi := w.reply(t, "ed", first.Thread.ID, `{"body":"plain"}`); fyi.To != "everyone" || fyi.Message.RunRefusal != nil {
		t.Errorf("a plain reply on a cleared thread = %+v", fyi)
	}
}

func TestAMentionedServiceAccountReadsBackAsItselfUntilItIsDeleted(t *testing.T) {
	t.Parallel()
	w := newWorld(t, false)
	ed := w.user(t, "ed", auth.RoleEditor)
	board := w.dashboard(t, ed, w.general, "Checkout")
	pager := w.runner(t, "pager")
	w.open(t, "ed", `{"target":"dashboard:`+board.String()+`","body":"@[Pager](service_account:`+pager.String()+`) look"}`)
	read := func() string {
		listed := w.list(t, "ed", "target=dashboard:"+board.String())
		var got []string
		for _, m := range listed.Messages[0].Mentions {
			got = append(got, m.Kind+":"+m.Name)
		}
		return strings.Join(got, ",")
	}

	if got := read(); got != "service_account:pager" {
		t.Errorf("mentions = %s, want the service account", got)
	}
	w.exec(t, `DELETE FROM service_accounts WHERE id = $1`, pager)
	if got := read(); got != "" {
		t.Errorf("after the delete mentions = %s, want none", got)
	}
}

func TestAnAskCarriesTheSendersTimeZoneAndIgnoresAnUnknownOne(t *testing.T) {
	t.Parallel()
	w := newWorld(t, true)
	ed := w.user(t, "ed", auth.RoleEditor)
	board := w.dashboard(t, ed, w.general, "Checkout")

	th := w.open(t, "ed", `{"target":"dashboard:`+board.String()+`","time_zone":"Asia/Kolkata","body":"@observer why"}`)
	reply := w.reply(t, "ed", th.Thread.ID, `{"time_zone":"Mars/Olympus","body":"and now?"}`)

	if got := w.text(t, `SELECT coalesce(input->>'time_zone', '-') FROM runs WHERE id = $1`, th.Message.Run.ID); got != "Asia/Kolkata" {
		t.Errorf("time zone = %q", got)
	}
	if got := w.text(t, `SELECT coalesce(input->>'time_zone', '-') FROM runs WHERE id = $1`, reply.Message.Run.ID); got != "-" {
		t.Errorf("unknown time zone = %q", got)
	}
	wantError(t, w.api.do(t, "ed", "POST", "/api/v1/threads/"+th.Thread.ID+"/messages", `{"model":"model-z","body":"@observer x"}`), http.StatusBadRequest, "model_not_allowed", "")
	wantError(t, w.api.do(t, "ed", "POST", "/api/v1/threads/"+th.Thread.ID+"/messages", `{"effort":"max","body":"@observer x"}`), http.StatusBadRequest, "effort_not_allowed", "")
	for _, body := range []string{`{"to":"bots","body":"x"}`, `{"client_id":"x","body":"x"}`} {
		if rec := w.api.do(t, "ed", "POST", "/api/v1/threads/"+th.Thread.ID+"/messages", body); rec.Code != http.StatusUnprocessableEntity {
			t.Errorf("%s = %d %s", body, rec.Code, rec.Body)
		}
	}
	wantError(t, w.api.do(t, "ed", "POST", "/api/v1/threads/"+th.Thread.ID+"/messages", `{"body":1}`), http.StatusBadRequest, "invalid_request", "")
	wantError(t, w.api.do(t, "ed", "POST", "/api/v1/threads/x/messages", `{"body":"x"}`), http.StatusBadRequest, "invalid_request", "")
}

func wantLeftOut(t *testing.T, rec *httptest.ResponseRecorder, count int) {
	t.Helper()
	got := decode[map[string]any](t, rec)
	if rec.Code != http.StatusCreated || got["context_dropped"] != float64(count) {
		t.Errorf("got %d %s, want 201 leaving out %d", rec.Code, rec.Body, count)
	}
}

func TestAnAskCarriesItsContextAndLeavesOutAReferenceTheAskerCannotRead(t *testing.T) {
	t.Parallel()
	w := newWorld(t, true)
	ed := w.user(t, "ed", auth.RoleEditor)
	board := w.dashboard(t, ed, w.general, "Checkout")

	th := w.open(t, "ed", `{"target":"dashboard:`+board.String()+`","body":"@observer why","context":[{"kind":"service","id":"cart"},{"kind":"service","id":"cart"}]}`)
	if got := w.text(t, `SELECT (input->'context')::text FROM runs WHERE id = $1`, th.Message.Run.ID); !strings.Contains(got, `"id": "cart"`) || strings.Count(got, "kind") != 1 {
		t.Errorf("the opening ask stored %q", got)
	}
	reply := w.reply(t, "ed", th.Thread.ID, `{"to":"agent","body":"and now?","context":[{"kind":"dashboard","id":"`+board.String()+`"}]}`)
	if got := w.text(t, `SELECT (input->'context')::text FROM runs WHERE id = $1`, reply.Message.Run.ID); !strings.Contains(got, "Checkout") {
		t.Errorf("the reply stored %q", got)
	}
	plain := w.reply(t, "ed", th.Thread.ID, `{"to":"agent","body":"once more"}`)
	if got := w.text(t, `SELECT coalesce((input->'context')::text, '-') FROM runs WHERE id = $1`, plain.Message.Run.ID); got != "-" {
		t.Errorf("a reply with no context stored %q", got)
	}
	wantLeftOut(t, w.api.do(t, "ed", "POST", "/api/v1/threads/"+th.Thread.ID+"/messages", `{"body":"@observer x","context":[{"kind":"dashboard","id":"00000000-0000-0000-0000-000000000000"}]}`), 1)
	wantError(t, w.api.do(t, "ed", "POST", "/api/v1/threads/"+th.Thread.ID+"/messages", `{"body":"@observer x","context":[{"kind":"team","id":"x"}]}`), http.StatusBadRequest, "invalid_request", "")
}

func TestAnAskKeepsAUserOrAnAgentOnlyWhenTheAskerMayMentionThem(t *testing.T) {
	t.Parallel()
	w := newWorld(t, true)
	ed := w.user(t, "ed", auth.RoleEditor, "ops")
	ann := w.user(t, "ann", auth.RoleViewer, "ops")
	bob := w.user(t, "bob", auth.RoleViewer)
	bot := w.key(t, "bot", auth.RoleEditor)
	w.exec(t, `UPDATE service_accounts SET takes_runs = true WHERE id = $1`, bot.ID)
	board := w.dashboard(t, ed, w.restricted(t, "Ops", "ops"), "Payroll")

	body := func(refs string) string {
		return `{"target":"dashboard:` + board.String() + `","body":"@observer who knows?","context":` + refs + `}`
	}
	th := w.open(t, "ed", body(`[{"kind":"user","id":"`+ann.ID+`"},{"kind":"agent","id":"observer"},{"kind":"agent","id":"`+bot.ID+`"}]`))
	stored := w.text(t, `SELECT (input->'context')::text FROM runs WHERE id = $1`, th.Message.Run.ID)
	for _, want := range []string{`"kind": "user"`, `"name": "ann"`, `"name": "Observer"`, `"name": "bot"`} {
		if !strings.Contains(stored, want) {
			t.Errorf("the ask stored %q, want %s", stored, want)
		}
	}

	hidden := `[{"kind":"user","id":"` + bob.ID + `"}]`
	wantLeftOut(t, w.api.do(t, "ed", "POST", "/api/v1/threads/"+th.Thread.ID+"/messages", `{"body":"@observer x","context":`+hidden+`}`), 1)
	wantLeftOut(t, w.api.do(t, "ed", "POST", "/api/v1/threads", body(hidden)), 1)
	for _, ref := range []string{`{"kind":"agent","id":"00000000-0000-0000-0000-000000000000"}`, `{"kind":"agent","id":"not-an-agent"}`, `{"kind":"user","id":"00000000-0000-0000-0000-000000000000"}`} {
		wantLeftOut(t, w.api.do(t, "ed", "POST", "/api/v1/threads/"+th.Thread.ID+"/messages", `{"body":"@observer x","context":[`+ref+`]}`), 1)
	}
}

func TestAnObservationsPageDiscussionAnswersThroughItsResponderAndIsNeverResolved(t *testing.T) {
	t.Parallel()
	w := newWorld(t, true)
	ed := w.user(t, "ed", auth.RoleEditor)
	w.user(t, "co", auth.RoleCommenter)
	o, err := w.obs.Create(ctxAs(t, ed), ed, observations.CreateInput{FolderID: w.general, Title: "Outage", Blocks: []observations.BlockInput{
		{Kind: observations.KindText, Body: json.RawMessage(`{"markdown":"checkout failed"}`)},
	}})
	if err != nil {
		t.Fatal(err)
	}
	target := `"target":"observation:` + o.ID + `"`
	responder := func() string {
		return w.text(t, `SELECT coalesce(m.agent_id::text, '-') FROM messages m JOIN conversations c ON c.id = m.conversation_id WHERE c.observation_id = $1 AND c.visibility = 'shared' AND m.kind = 'page'`, o.ID)
	}
	observer := w.text(t, `SELECT id::text FROM agents WHERE builtin AND owner_id IS NULL`)

	page := w.reply(t, "ed", w.pageRoot(t, ed, id(t, o.ID)), `{"body":"@observer what broke?"}`)

	if page.Message.Run == nil || page.Thread.Agent == nil || page.Thread.Agent.Kind != "builtin" {
		t.Fatalf("page = %+v %+v", page.Thread, page.Message)
	}
	if got := responder(); got != observer {
		t.Errorf("responder = %s, want the Observer %s", got, observer)
	}
	if slices.Contains(page.Thread.AllowedActions, "resolve") {
		t.Errorf("allowed actions = %v", page.Thread.AllowedActions)
	}
	next := w.reply(t, "ed", page.Thread.ID, `{"body":"and the latency?"}`)
	if next.Message.Run == nil || next.Message.Run.AssignedKind != "builtin" {
		t.Errorf("a new top-level message = %+v", next.Message)
	}
	if n := w.count(t, `SELECT count(*) FROM runs`); n != 2 {
		t.Errorf("runs = %d, want one for each top-level message", n)
	}
	wantError(t, w.api.do(t, "ed", "POST", "/api/v1/threads/"+page.Thread.ID+"/resolve", ""), http.StatusConflict, "top_level", "")
	wantError(t, w.api.do(t, "co", "POST", "/api/v1/threads/"+page.Thread.ID+"/resolve", `{"version":99}`), http.StatusConflict, "top_level", "")
	if got := w.text(t, `SELECT CASE WHEN resolved_at IS NULL THEN 'open' ELSE 'resolved' END FROM messages WHERE id = $1`, page.Thread.ID); got != "open" {
		t.Errorf("status = %s", got)
	}

	quiet := w.reply(t, "ed", page.Thread.ID, `{"body":"thanks all","to":"everyone"}`)
	if quiet.Message.Run != nil || quiet.Thread.Agent != nil || quiet.Thread.AgentOff {
		t.Errorf("to everyone = %+v %+v", quiet.Thread, quiet.Message)
	}
	if got := responder(); got != "-" {
		t.Errorf("responder after to everyone = %s", got)
	}

	anchored := w.open(t, "ed", `{`+target+`,"block_id":"`+o.Blocks[0].ID+`","anchor":{"kind":"text","pos":{"x":0.5,"y":0.5},"quote":"checkout"},"body":"This word"}`)
	if !slices.Contains(anchored.Thread.AllowedActions, "resolve") {
		t.Errorf("block thread actions = %v", anchored.Thread.AllowedActions)
	}
	wantStatus(t, w.api.do(t, "ed", "POST", "/api/v1/threads/"+anchored.Thread.ID+"/resolve", ""), http.StatusOK)

	again := w.reply(t, "ed", page.Thread.ID, `{"body":"@observer one more look"}`)
	if got := responder(); got != observer || again.Message.Run == nil {
		t.Fatalf("responder after a new mention = %s, message %+v", got, again.Message)
	}
	pager := w.runner(t, "pager")
	if asked := w.reply(t, "ed", page.Thread.ID, `{"body":"@[Pager](service_account:`+pager.String()+`) and you?"}`); asked.Message.Run == nil {
		t.Fatalf("asking the pager = %+v", asked.Message)
	}
	if got, want := responder(), w.text(t, `SELECT id::text FROM agents WHERE service_account_id = $1`, pager); got != want {
		t.Errorf("responder after asking a service account = %s, want its agent %s", got, want)
	}
	wantStatus(t, w.api.do(t, "ed", "DELETE", "/api/v1/messages/"+page.Message.ID, ""), http.StatusNoContent)
	if got, want := responder(), w.text(t, `SELECT id::text FROM agents WHERE service_account_id = $1`, pager); got != want {
		t.Errorf("responder after deleting the first page message = %s, want the page discussion to keep %s", got, want)
	}
	if n := w.count(t, `SELECT count(*) FROM messages WHERE id = $1`, id(t, page.Message.ID)); n != 0 {
		t.Errorf("the deleted page message is still there")
	}
}

func TestAThreadWhoseServiceAccountIsDeletedAnswersThatItIsGone(t *testing.T) {
	t.Parallel()
	w := newWorld(t, false)
	ed := w.user(t, "ed", auth.RoleEditor)
	board := w.dashboard(t, ed, w.general, "Checkout")
	pager := w.runner(t, "pager")
	resolved := w.open(t, "ed", `{"target":"dashboard:`+board.String()+`","body":"@[Pager](service_account:`+pager.String()+`) look"}`)
	toEveryone := w.open(t, "ed", `{"target":"dashboard:`+board.String()+`","body":"@[Pager](service_account:`+pager.String()+`) and here"}`)
	w.exec(t, `DELETE FROM service_accounts WHERE id = $1`, pager)

	wantStatus(t, w.api.do(t, "ed", "POST", "/api/v1/threads/"+resolved.Thread.ID+"/resolve", `{}`), http.StatusOK)
	wantStatus(t, w.api.do(t, "ed", "POST", "/api/v1/threads/"+resolved.Thread.ID+"/reopen", `{}`), http.StatusOK)
	if gone := w.reply(t, "ed", resolved.Thread.ID, `{"body":"again"}`); gone.Message.RunRefusal == nil || gone.Message.RunRefusal.Code != "agent_unavailable" || gone.Thread.Agent != nil {
		t.Errorf("a reply after a resolve and reopen = %+v %+v", gone.Thread, gone.Message)
	}
	if fyi := w.reply(t, "ed", toEveryone.Thread.ID, `{"to":"everyone","body":"fyi"}`); fyi.Thread.Agent != nil || fyi.Thread.AgentOff || fyi.Message.RunRefusal != nil {
		t.Errorf("a reply to everyone = %+v %+v", fyi.Thread, fyi.Message)
	}
}
