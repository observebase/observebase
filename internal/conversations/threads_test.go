package conversations_test

import (
	"fmt"
	"net/http"
	"slices"
	"strings"
	"testing"

	"github.com/observebase/observebase/internal/auth"
)

func TestACommenterOpensAThreadOnAPanelAndOthersReplyToIt(t *testing.T) {
	t.Parallel()
	w := newWorld(t, false)
	ed := w.user(t, "ed", auth.RoleEditor)
	w.user(t, "co", auth.RoleCommenter)
	board := w.dashboard(t, ed, w.general, "Checkout")

	got := w.open(t, "co", `{"target":"dashboard:`+board.String()+`","version":1,"panel_id":"note","body":"  Why is this flat?  "}`)

	th, m := got.Thread, got.Message
	if th.Status != "open" || th.Version == nil || *th.Version != 1 || th.PanelID == nil || *th.PanelID != "note" || !th.PanelPresent ||
		!slices.Equal(th.AllowedActions, []string{"reply", "resolve"}) || th.Agent != nil || th.Unread {
		t.Errorf("thread = %+v", th)
	}
	if m.ID != th.ID || m.ThreadID != th.ID || m.Body != "Why is this flat?" || !m.CanEdit || !m.CanDelete || m.Actor.Name != "co" || got.To != "everyone" || got.Replayed {
		t.Errorf("message = %+v to %q", m, got.To)
	}
	if n := w.count(t, `SELECT count(*) FROM activity WHERE type = 'thread.opened' AND target_id = $1 AND NOT data::text LIKE '%flat%'`, th.ID); n != 1 {
		t.Errorf("thread.opened events without the body = %d", n)
	}

	reply := w.reply(t, "ed", th.ID, `{"body":"It is the cache.","reply_to_id":"`+m.ID+`"}`)

	if reply.Message.ReplyTo == nil || reply.Message.ReplyTo.ID != m.ID || reply.Message.ReplyTo.Excerpt != "Why is this flat?" || reply.Message.CanDelete != true {
		t.Errorf("reply = %+v", reply.Message)
	}
	if !slices.Equal(reply.Thread.AllowedActions, []string{"reply", "resolve"}) {
		t.Errorf("an editor's actions = %v", reply.Thread.AllowedActions)
	}
	listed := w.list(t, "co", "target=dashboard:"+board.String())
	if len(listed.Threads) != 1 || len(listed.Messages) != 2 || !listed.CanComment || listed.NextCursor != nil {
		t.Fatalf("list = %+v", listed)
	}
	if listed.Messages[0].CanDelete {
		t.Error("the starter may still delete a thread someone else replied in")
	}
	if !strings.Contains(string(listed.Threads[0]), `"unread":true`) {
		t.Errorf("the starter has not read the reply yet: %s", listed.Threads[0])
	}
}

func TestAViewerReadsThreadsButCannotWriteInThem(t *testing.T) {
	t.Parallel()
	w := newWorld(t, false)
	ed := w.user(t, "ed", auth.RoleEditor)
	w.user(t, "vi", auth.RoleViewer)
	board := w.dashboard(t, ed, w.general, "Checkout")
	th := w.open(t, "ed", `{"target":"dashboard:`+board.String()+`","body":"Check this"}`)

	listed := w.list(t, "vi", "target=dashboard:"+board.String())
	if listed.CanComment || len(listed.Messages) != 1 || listed.Messages[0].CanEdit || listed.Messages[0].CanDelete {
		t.Errorf("viewer list = %+v", listed)
	}
	if !strings.Contains(string(listed.Threads[0]), `"allowed_actions":[]`) {
		t.Errorf("viewer thread = %s", listed.Threads[0])
	}
	for _, tc := range []struct{ method, path, body string }{
		{"POST", "/api/v1/threads", `{"target":"dashboard:` + board.String() + `","body":"hi"}`},
		{"POST", "/api/v1/threads/" + th.Thread.ID + "/messages", `{"body":"hi"}`},
		{"POST", "/api/v1/threads/" + th.Thread.ID + "/resolve", ``},
		{"POST", "/api/v1/threads/" + th.Thread.ID + "/reopen", ``},
		{"GET", "/api/v1/threads/mentionable?target=dashboard:" + board.String(), ``},
	} {
		t.Run(tc.method+" "+tc.path, func(t *testing.T) {
			rec := w.api.do(t, "vi", tc.method, tc.path, tc.body)
			wantError(t, rec, http.StatusForbidden, "forbidden_role", "")
		})
	}
	if n := w.count(t, `SELECT count(*) FROM messages WHERE kind IN ('message', 'run')`); n != 1 {
		t.Errorf("messages = %d", n)
	}
}

func TestAHiddenTargetAnswersTheSame404AsAnUnknownOne(t *testing.T) {
	t.Parallel()
	w := newWorld(t, false)
	ad := w.user(t, "ad", auth.RoleAdmin)
	w.user(t, "out", auth.RoleEditor)
	board := w.dashboard(t, ad, w.restricted(t, "Payments", "payments"), "Ledger")
	th := w.open(t, "ad", `{"target":"dashboard:`+board.String()+`","body":"Secret"}`)
	thread := th.Thread.ID

	for _, tc := range []struct {
		name, method, hidden, unknown, body string
	}{
		{"list", "GET", "/api/v1/threads?target=dashboard:" + board.String(), "/api/v1/threads?target=dashboard:" + unknownID, ""},
		{"mentionable", "GET", "/api/v1/threads/mentionable?target=dashboard:" + board.String(), "/api/v1/threads/mentionable?target=dashboard:" + unknownID, ""},
		{"open", "POST", "/api/v1/threads", "/api/v1/threads", `{"target":"dashboard:%s","body":"x"}`},
		{"reply", "POST", "/api/v1/threads/" + thread + "/messages", "/api/v1/threads/" + unknownID + "/messages", `{"body":"x"}`},
		{"read messages", "GET", "/api/v1/threads/" + thread + "/messages", "/api/v1/threads/" + unknownID + "/messages", ""},
		{"resolve", "POST", "/api/v1/threads/" + thread + "/resolve", "/api/v1/threads/" + unknownID + "/resolve", ""},
		{"reopen", "POST", "/api/v1/threads/" + thread + "/reopen", "/api/v1/threads/" + unknownID + "/reopen", ""},
		{"read", "POST", "/api/v1/threads/" + thread + "/read", "/api/v1/threads/" + unknownID + "/read", ""},
		{"apply", "POST", "/api/v1/threads/" + thread + "/apply", "/api/v1/threads/" + unknownID + "/apply", `{"finding_id":"` + unknownID + `"}`},
		{"edit", "PATCH", "/api/v1/messages/" + thread, "/api/v1/messages/" + unknownID, `{"body":"x"}`},
		{"delete", "DELETE", "/api/v1/messages/" + thread, "/api/v1/messages/" + unknownID, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			hiddenBody, unknownBody := tc.body, tc.body
			if strings.Contains(tc.body, "%s") {
				hiddenBody, unknownBody = fmt.Sprintf(tc.body, board.String()), fmt.Sprintf(tc.body, unknownID)
			}
			hidden := w.api.do(t, "out", tc.method, tc.hidden, hiddenBody)
			unknown := w.api.do(t, "out", tc.method, tc.unknown, unknownBody)
			if hidden.Code != http.StatusNotFound || hidden.Body.String() != unknown.Body.String() || unknown.Code != http.StatusNotFound {
				t.Errorf("hidden = %d %s, unknown = %d %s", hidden.Code, hidden.Body, unknown.Code, unknown.Body)
			}
		})
	}
	if w.text(t, `SELECT body FROM messages WHERE id = $1`, thread) != "Secret" {
		t.Error("the hidden message changed")
	}
}

func TestBadInputIsRefusedBeforeAnythingIsWritten(t *testing.T) {
	t.Parallel()
	w := newWorld(t, true)
	ed := w.user(t, "ed", auth.RoleEditor)
	board := w.dashboard(t, ed, w.general, "Checkout")
	obs := w.observation(t, ed, w.general, "Outage")
	dash, ob := "dashboard:"+board.String(), "observation:"+obs.String()
	mentions := strings.Repeat("@observer ", 21)

	for _, tc := range []struct {
		name, body  string
		status      int
		code, error string
	}{
		{"a target without a kind", `{"target":"` + board.String() + `","body":"x"}`, 422, "invalid_target", "target must be kind:uuid, with kind dashboard, annotation, observation or proposal"},
		{"a finding target", `{"target":"finding:` + board.String() + `","body":"x"}`, 422, "invalid_target", "target kind must be dashboard, annotation, observation or proposal"},
		{"a target id that is not a UUID", `{"target":"dashboard:abc","body":"x"}`, 422, "invalid_target", "target id must be a UUID"},
		{"an empty body", `{"target":"` + dash + `","body":"   "}`, 422, "invalid_body", ""},
		{"a body over the limit", `{"target":"` + dash + `","body":"` + strings.Repeat("a", 4001) + `"}`, 422, "invalid_body", ""},
		{"a zero version", `{"target":"` + dash + `","version":0,"body":"x"}`, 422, "invalid_version", "version must be a positive 32-bit integer"},
		{"a version not yet saved", `{"target":"` + dash + `","version":9,"body":"x"}`, 422, "unknown_version", "version does not exist on this dashboard"},
		{"a malformed panel id", `{"target":"` + dash + `","panel_id":"a\u0000b","body":"x"}`, 422, "invalid_panel_id", "panel_id must be 1 to 64 characters without NUL"},
		{"a panel not on the version", `{"target":"` + dash + `","panel_id":"gone","body":"x"}`, 422, "unknown_panel", "panel does not exist in that version"},
		{"a block on a dashboard", `{"target":"` + dash + `","block_id":"` + unknownID + `","body":"x"}`, 422, "invalid_block", "block_id must be a block of this observation"},
		{"a block that is not on the observation", `{"target":"` + ob + `","block_id":"` + unknownID + `","body":"x"}`, 422, "invalid_block", "block_id must be a block of this observation"},
		{"a panel on an observation", `{"target":"` + ob + `","panel_id":"note","body":"x"}`, 422, "invalid_target", "version and panel_id apply only to a dashboard"},
		{"an anchor that does not validate", `{"target":"` + dash + `","anchor":{"kind":"nope","pos":{"x":0,"y":0}},"body":"x"}`, 422, "invalid_anchor", "anchor: unknown kind \"nope\""},
		{"an unknown recipient", `{"target":"` + dash + `","to":"bots","body":"x"}`, 422, "invalid_to", "to must be agent or everyone"},
		{"a client id that is not a UUID", `{"target":"` + dash + `","client_id":"abc","body":"x"}`, 422, "invalid_client_id", "client_id must be a UUID"},
		{"too many mentions", `{"target":"` + dash + `","body":"` + mentions + `"}`, 422, "too_many_mentions", "a comment can contain at most 20 mentions, counting a repeated one each time; remove some mentions"},
		{"two agents", `{"target":"` + dash + `","body":"@observer and @[Pager](service_account:` + unknownID + `)"}`, 422, "too_many_agents", ""},
		{"a model the agent may not run", `{"target":"` + dash + `","model":"model-z","body":"@observer why"}`, 400, "model_not_allowed", ""},
		{"a user who does not exist", `{"target":"` + dash + `","body":"@[Ghost](user:` + unknownID + `) look"}`, 422, "invalid_mention", "a mentioned user does not exist or cannot see this; remove the mention or pick someone from the mentionable users"},
		{"a field the request does not take", `{"target":"` + dash + `","body":"x","extra":1}`, 400, "invalid_request", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			rec := w.api.do(t, "ed", "POST", "/api/v1/threads", tc.body)
			wantError(t, rec, tc.status, tc.code, tc.error)
		})
	}
	wantError(t, w.api.do(t, "ed", "GET", "/api/v1/threads?target="+dash+"&panel_id=", ""), http.StatusBadRequest, "invalid_request", "panel_id must not be empty")
	wantError(t, w.api.do(t, "ed", "GET", "/api/v1/threads/mentionable?target="+dash+"&limit=abc", ""), http.StatusBadRequest, "invalid_request", "")
	if n := w.count(t, `SELECT count(*) FROM messages WHERE thread_id IS NULL`); n != 0 {
		t.Errorf("threads = %d, want none", n)
	}
	if n := w.count(t, `SELECT count(*) FROM runs`); n != 0 {
		t.Errorf("runs = %d, want none", n)
	}
}
