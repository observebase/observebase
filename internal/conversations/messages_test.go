package conversations_test

import (
	"encoding/json"
	"errors"
	"net/http"
	"slices"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5/pgtype"

	"github.com/observebase/observebase/internal/auth"
	"github.com/observebase/observebase/internal/conversations"
	"github.com/observebase/observebase/internal/observations"
	"github.com/observebase/observebase/internal/proposals"
)

func TestOnlyTheAuthorEditsAMessageAndAnUnchangedBodyWritesNothing(t *testing.T) {
	t.Parallel()
	w := newWorld(t, false)
	ed := w.user(t, "ed", auth.RoleEditor)
	w.user(t, "co", auth.RoleCommenter)
	w.user(t, "ad", auth.RoleAdmin)
	board := w.dashboard(t, ed, w.general, "Checkout")
	th := w.open(t, "co", `{"target":"dashboard:`+board.String()+`","body":"First take"}`)
	path := "/api/v1/messages/" + th.Message.ID

	rec := w.api.do(t, "co", "PATCH", path, `{"body":"Second take"}`)
	wantStatus(t, rec, http.StatusOK)
	got := decode[opened](t, rec)
	if got.Message.Body != "Second take" || got.Message.EditedAt == nil || got.Thread.ID != th.Thread.ID {
		t.Errorf("edited = %+v", got)
	}
	if n := w.count(t, `SELECT count(*) FROM activity WHERE type = 'thread.edited' AND target_id = $1`, th.Thread.ID); n != 1 {
		t.Errorf("thread.edited = %d", n)
	}
	wantStatus(t, w.api.do(t, "co", "PATCH", path, `{"body":"Second take"}`), http.StatusOK)
	if n := w.count(t, `SELECT count(*) FROM activity WHERE type = 'thread.edited'`); n != 1 {
		t.Errorf("an unchanged body appended %d edits", n)
	}

	for _, as := range []string{"ed", "ad"} {
		wantError(t, w.api.do(t, as, "PATCH", path, `{"body":"Mine now"}`), http.StatusForbidden, "not_author", "only a user can edit their own comment; an agent's reply cannot be edited")
	}
	wantError(t, w.api.do(t, "co", "PATCH", path, `{"body":""}`), http.StatusUnprocessableEntity, "invalid_body", "")
	wantError(t, w.api.do(t, "co", "PATCH", "/api/v1/messages/nope", `{"body":"x"}`), http.StatusBadRequest, "invalid_request", "")
	if body := w.text(t, `SELECT body FROM messages WHERE id = $1`, th.Message.ID); body != "Second take" {
		t.Errorf("body = %q", body)
	}

	w.exec(t, `UPDATE workspace_members SET role = 'viewer' WHERE user_id = (SELECT id FROM users WHERE name = 'co')`)
	w.api.as("co", auth.Principal{Kind: auth.KindUser, ID: w.text(t, `SELECT id::text FROM users WHERE name = 'co'`), Name: "co", Role: auth.RoleViewer})
	wantError(t, w.api.do(t, "co", "PATCH", path, `{"body":"Third"}`), http.StatusForbidden, "forbidden_role", "")
}

func TestAnEditKeepsMentionsOfUsersWhoNoLongerSeeTheTarget(t *testing.T) {
	t.Parallel()
	w := newWorld(t, false)
	ad := w.user(t, "ad", auth.RoleAdmin)
	pal := w.user(t, "pal", auth.RoleEditor, "payments")
	folder := w.restricted(t, "Payments", "payments")
	board := w.dashboard(t, ad, folder, "Ledger")
	mention := "@[Pal](user:" + pal.ID + ")"
	th := w.open(t, "ad", `{"target":"dashboard:`+board.String()+`","body":"`+mention+` look"}`)
	if len(th.Message.Mentions) != 1 || th.Message.Mentions[0].Name != "pal" || th.Message.Mentions[0].Kind != "user" {
		t.Fatalf("mentions = %+v", th.Message.Mentions)
	}
	w.exec(t, `DELETE FROM folder_permissions WHERE folder_id = $1`, folder)
	w.exec(t, `INSERT INTO folder_permissions (workspace_id, folder_id, group_name, level) VALUES ('00000000-0000-0000-0000-000000000001', $1, 'other', 'admin')`, folder)

	rec := w.api.do(t, "ad", "PATCH", "/api/v1/messages/"+th.Message.ID, `{"body":"`+mention+` look again"}`)

	wantStatus(t, rec, http.StatusOK)
	if got := decode[opened](t, rec).Message.Mentions; len(got) != 1 || got[0].ID != pal.ID {
		t.Errorf("mentions = %+v", got)
	}
	reply := w.api.do(t, "ad", "POST", "/api/v1/threads/"+th.Thread.ID+"/messages", `{"body":"`+mention+` new"}`)
	wantError(t, reply, http.StatusUnprocessableEntity, "invalid_mention", "")
}

func TestAStarterDeletesTheirThreadUntilSomeoneElseRepliesAndAManagerDeletesAnything(t *testing.T) {
	t.Parallel()
	w := newWorld(t, false)
	ad := w.user(t, "ad", auth.RoleAdmin)
	w.user(t, "co", auth.RoleCommenter)
	w.user(t, "co2", auth.RoleCommenter)
	board := w.dashboard(t, ad, w.general, "Checkout")

	alone := w.open(t, "co", `{"target":"dashboard:`+board.String()+`","body":"Mine"}`)
	wantStatus(t, w.api.do(t, "co", "DELETE", "/api/v1/messages/"+alone.Message.ID, ""), http.StatusNoContent)
	if n := w.count(t, `SELECT count(*) FROM messages WHERE id = $1`, alone.Thread.ID); n != 0 {
		t.Errorf("the root delete left the thread")
	}

	th := w.open(t, "co", `{"target":"dashboard:`+board.String()+`","body":"Shared"}`)
	other := w.reply(t, "co2", th.Thread.ID, `{"body":"Mine too"}`)
	own := w.reply(t, "co", th.Thread.ID, `{"body":"Mine again"}`)
	cannot := "only the author of a comment, or someone who manages its folder, can delete it; an agent's reply can be deleted only by someone who manages the folder"

	wantError(t, w.api.do(t, "co", "DELETE", "/api/v1/messages/"+th.Message.ID, ""), http.StatusForbidden, "not_author", cannot)
	wantError(t, w.api.do(t, "co", "DELETE", "/api/v1/messages/"+other.Message.ID, ""), http.StatusForbidden, "not_author", cannot)
	wantStatus(t, w.api.do(t, "co", "DELETE", "/api/v1/messages/"+own.Message.ID, ""), http.StatusNoContent)
	wantStatus(t, w.api.do(t, "ad", "DELETE", "/api/v1/messages/"+other.Message.ID, ""), http.StatusNoContent)
	wantStatus(t, w.api.do(t, "ad", "DELETE", "/api/v1/messages/"+th.Message.ID, ""), http.StatusNoContent)

	if n := w.count(t, `SELECT count(*) FROM messages WHERE kind IN ('message', 'run')`); n != 0 {
		t.Errorf("messages left = %d", n)
	}
	if n := w.count(t, `SELECT count(*) FROM activity WHERE type = 'thread.deleted'`); n != 4 {
		t.Errorf("thread.deleted = %d", n)
	}
	wantError(t, w.api.do(t, "ad", "DELETE", "/api/v1/messages/"+th.Message.ID, ""), http.StatusNotFound, "not_found", "comment not found")
}

func TestOnlyTheStarterOrAnEditorResolvesAndAnyCommenterReopens(t *testing.T) {
	t.Parallel()
	w := newWorld(t, false)
	ed := w.user(t, "ed", auth.RoleEditor)
	w.user(t, "co", auth.RoleCommenter)
	w.user(t, "co2", auth.RoleCommenter)
	board := w.dashboard(t, ed, w.general, "Checkout")
	th := w.open(t, "co", `{"target":"dashboard:`+board.String()+`","body":"Broken"}`)
	resolve := "/api/v1/threads/" + th.Thread.ID + "/resolve"

	wantError(t, w.api.do(t, "co2", "POST", resolve, ""), http.StatusForbidden, "not_starter", "a commenter can resolve only a thread they started; ask someone who can edit, or the user who started it")

	rec := w.api.do(t, "co", "POST", resolve, "")
	wantStatus(t, rec, http.StatusOK)
	got := decode[opened](t, rec).Thread
	if got.Status != "resolved" || got.ResolvedActor == nil || got.ResolvedActor.Name != "co" || !slices.Equal(got.AllowedActions, []string{"reply", "reopen"}) {
		t.Errorf("resolved = %+v", got)
	}
	wantStatus(t, w.api.do(t, "co", "POST", resolve, ""), http.StatusOK)
	if n := w.count(t, `SELECT count(*) FROM activity WHERE type = 'thread.resolved'`); n != 1 {
		t.Errorf("resolving twice appended %d events", n)
	}

	rec = w.api.do(t, "co2", "POST", "/api/v1/threads/"+th.Thread.ID+"/reopen", "")
	wantStatus(t, rec, http.StatusOK)
	if got := decode[opened](t, rec).Thread; got.Status != "open" || got.ResolvedActor != nil {
		t.Errorf("reopened = %+v", got)
	}

	w.saveVersion(t, ed, board, 1, "note")
	for _, tc := range []struct {
		body, code, message string
		status              int
	}{
		{`{"version":3}`, "unknown_version", "version does not exist on this dashboard", 422},
		{`{"version":0}`, "invalid_version", "resolved_by_version must be a positive 32-bit integer", 422},
		{`{"version":"two"}`, "invalid_request", "", 400},
	} {
		wantError(t, w.api.do(t, "ed", "POST", resolve, tc.body), tc.status, tc.code, tc.message)
	}
	rec = w.api.do(t, "ed", "POST", resolve, `{"version":2}`)
	wantStatus(t, rec, http.StatusOK)
	if got := decode[opened](t, rec).Thread; got.ResolvedByVersion == nil || *got.ResolvedByVersion != 2 {
		t.Errorf("resolved_by_version = %v", got.ResolvedByVersion)
	}
	if n := w.count(t, `SELECT count(*) FROM activity WHERE type = 'thread.resolved' AND data->>'resolved_by_version' = '2'`); n != 1 {
		t.Errorf("thread.resolved with the version = %d", n)
	}
}

func TestAThreadOnALaterVersionCannotBeResolvedByAnEarlierOne(t *testing.T) {
	t.Parallel()
	w := newWorld(t, false)
	ed := w.user(t, "ed", auth.RoleEditor)
	board := w.dashboard(t, ed, w.general, "Checkout")
	w.saveVersion(t, ed, board, 1, "note")
	th := w.open(t, "ed", `{"target":"dashboard:`+board.String()+`","body":"On v2"}`)
	if th.Thread.Version == nil || *th.Thread.Version != 2 {
		t.Fatalf("version = %v, want the latest", th.Thread.Version)
	}

	rec := w.api.do(t, "ed", "POST", "/api/v1/threads/"+th.Thread.ID+"/resolve", `{"version":1}`)

	wantError(t, rec, http.StatusUnprocessableEntity, "invalid_version", "resolved_by_version must be at least the version the thread is on (2)")
	rec = w.api.do(t, "ed", "POST", "/api/v1/threads/"+th.Thread.ID+"/resolve", `{"version":0}`)
	wantError(t, rec, http.StatusUnprocessableEntity, "invalid_version", "resolved_by_version must be a positive 32-bit integer")
	rec = w.api.do(t, "ed", "POST", "/api/v1/threads/"+th.Thread.ID+"/resolve", `{"version":9}`)
	wantError(t, rec, http.StatusUnprocessableEntity, "unknown_version", "")

	on := w.open(t, "ed", `{"target":"annotation:`+w.annotation(t, ed, board).String()+`","body":"On the note"}`)
	rec = w.api.do(t, "ed", "POST", "/api/v1/threads/"+on.Thread.ID+"/resolve", `{"version":1}`)
	wantError(t, rec, http.StatusUnprocessableEntity, "invalid_version", "resolved_by_version applies only to a dashboard thread")
}

func TestAThreadOnAPanelLaterRemovedSaysThePanelIsGone(t *testing.T) {
	t.Parallel()
	w := newWorld(t, false)
	ed := w.user(t, "ed", auth.RoleEditor)
	board := w.dashboard(t, ed, w.general, "Checkout")
	th := w.open(t, "ed", `{"target":"dashboard:`+board.String()+`","panel_id":"other","body":"This one"}`)

	w.saveVersion(t, ed, board, 1, "note")

	listed := w.list(t, "ed", "target=dashboard:"+board.String())
	if !strings.Contains(string(listed.Threads[0]), `"panel_present":false`) {
		t.Errorf("thread = %s", listed.Threads[0])
	}
	rec := w.api.do(t, "ed", "POST", "/api/v1/threads/"+th.Thread.ID+"/resolve", "")
	if got := decode[opened](t, rec).Thread; got.PanelPresent || got.Version == nil || *got.Version != 1 {
		t.Errorf("resolved = %+v", got)
	}
	wantError(t, w.api.do(t, "ed", "POST", "/api/v1/threads", `{"target":"dashboard:`+board.String()+`","panel_id":"other","body":"x"}`),
		http.StatusUnprocessableEntity, "unknown_panel", "")
	again := w.open(t, "ed", `{"target":"dashboard:`+board.String()+`","version":1,"panel_id":"other","body":"On the old version"}`)
	if again.Thread.PanelPresent {
		t.Errorf("a thread on a removed panel = %+v", again.Thread)
	}
}

func TestTheListFiltersByStatusAndPanelAndPagesByCursor(t *testing.T) {
	t.Parallel()
	w := newWorld(t, false)
	ed := w.user(t, "ed", auth.RoleEditor)
	board := w.dashboard(t, ed, w.general, "Checkout")
	target := "target=dashboard:" + board.String()
	first := w.open(t, "ed", `{"target":"dashboard:`+board.String()+`","panel_id":"note","body":"one"}`)
	w.reply(t, "ed", first.Thread.ID, `{"body":"two"}`)
	w.open(t, "ed", `{"target":"dashboard:`+board.String()+`","body":"three"}`)
	wantStatus(t, w.api.do(t, "ed", "POST", "/api/v1/threads/"+first.Thread.ID+"/resolve", ""), http.StatusOK)

	bodies := func(p page) string {
		var out []string
		for _, m := range p.Messages {
			out = append(out, m.Body)
		}
		return strings.Join(out, ",")
	}
	for _, tc := range []struct{ query, want string }{
		{target, "one,two,three"},
		{target + "&status=all", "one,two,three"},
		{target + "&status=open", "three"},
		{target + "&status=resolved", "one,two"},
		{target + "&panel_id=note", "one,two"},
		{target + "&panel_id=other", ""},
	} {
		if got := bodies(w.list(t, "ed", tc.query)); got != tc.want {
			t.Errorf("%s = %q, want %q", tc.query, got, tc.want)
		}
	}

	var seen []string
	cursor := ""
	for range 4 {
		p := w.list(t, "ed", target+"&limit=2"+cursor)
		for _, m := range p.Messages {
			seen = append(seen, m.Body)
		}
		if p.NextCursor == nil {
			break
		}
		cursor = "&cursor=" + *p.NextCursor
	}
	if strings.Join(seen, ",") != "one,two,three" {
		t.Errorf("paged = %v", seen)
	}

	for _, tc := range []struct{ query, code string }{
		{target + "&status=closed", "invalid_status"},
		{target + "&panel_id=a%00b", "invalid_panel_id"},
	} {
		wantError(t, w.api.do(t, "ed", "GET", "/api/v1/threads?"+tc.query, ""), http.StatusUnprocessableEntity, tc.code, "")
	}
	for _, query := range []string{target + "&limit=0", target + "&limit=501", target + "&status=", target + "&cursor=nope"} {
		if rec := w.api.do(t, "ed", "GET", "/api/v1/threads?"+query, ""); rec.Code != http.StatusBadRequest {
			t.Errorf("%s = %d %s", query, rec.Code, rec.Body)
		}
	}
	wantError(t, w.api.do(t, "ed", "GET", "/api/v1/threads", ""), http.StatusUnprocessableEntity, "invalid_target", "")
}

func TestReadingAThreadClearsItsUnreadMarkForThatUserOnly(t *testing.T) {
	t.Parallel()
	w := newWorld(t, false)
	ed := w.user(t, "ed", auth.RoleEditor)
	w.user(t, "co", auth.RoleCommenter)
	w.key(t, "bot", auth.RoleEditor)
	board := w.dashboard(t, ed, w.general, "Checkout")
	th := w.open(t, "ed", `{"target":"dashboard:`+board.String()+`","body":"Look"}`)
	unread := func(as string) bool {
		return strings.Contains(string(w.list(t, as, "target=dashboard:"+board.String()).Threads[0]), `"unread":true`)
	}

	if unread("ed") || !unread("co") {
		t.Fatalf("unread: ed %v, co %v", unread("ed"), unread("co"))
	}
	wantStatus(t, w.api.do(t, "co", "POST", "/api/v1/threads/"+th.Thread.ID+"/read", ""), http.StatusNoContent)
	if unread("co") {
		t.Error("co still has it unread")
	}
	w.reply(t, "ed", th.Thread.ID, `{"body":"More"}`)
	if !unread("co") || unread("ed") {
		t.Error("a new reply did not mark it unread for co only")
	}
	if unread("bot") {
		t.Error("a key has no unread state")
	}
	wantError(t, w.api.do(t, "bot", "POST", "/api/v1/threads/"+th.Thread.ID+"/read", ""), http.StatusForbidden, "forbidden", "service accounts cannot use this endpoint")
	reads := `SELECT count(*) FROM user_bookmarks WHERE kind = 'read' AND message_id = $1`
	if n := w.count(t, reads, th.Thread.ID); n != 2 {
		t.Errorf("%d read rows for the thread's root message, want one each for ed and co", n)
	}
	wantStatus(t, w.api.do(t, "ed", "DELETE", "/api/v1/messages/"+th.Thread.ID, ""), http.StatusNoContent)
	if n := w.count(t, reads, th.Thread.ID); n != 0 {
		t.Errorf("%d read rows left after the thread was deleted", n)
	}
}

func TestReadingAnObservationsPageDiscussionClearsItsUnreadMark(t *testing.T) {
	t.Parallel()
	w := newWorld(t, false)
	ed := w.user(t, "ed", auth.RoleEditor)
	w.user(t, "co", auth.RoleCommenter)
	obs := w.observation(t, ed, w.general, "Outage")
	page := w.open(t, "ed", `{"target":"observation:`+obs.String()+`","body":"Page"}`)
	unread := func() bool {
		return strings.Contains(string(w.list(t, "co", "target=observation:"+obs.String()).Threads[0]), `"unread":true`)
	}

	if !unread() {
		t.Fatal("co does not have the page discussion unread")
	}
	wantStatus(t, w.api.do(t, "co", "POST", "/api/v1/threads/"+page.Thread.ID+"/read", ""), http.StatusNoContent)
	if unread() {
		t.Error("co still has the page discussion unread")
	}
	if n := w.count(t, `SELECT count(*) FROM user_bookmarks WHERE kind = 'read' AND message_id = $1`, id(t, page.Thread.ID)); n != 1 {
		t.Errorf("%d read rows on the page root, want co's alone", n)
	}
}

func TestReadingAThreadThatIsNotThereAnswersNotFound(t *testing.T) {
	t.Parallel()
	w := newWorld(t, false)
	ed := w.user(t, "ed", auth.RoleEditor)
	w.user(t, "co", auth.RoleCommenter)
	board := w.dashboard(t, ed, w.general, "Checkout")
	th := w.open(t, "ed", `{"target":"dashboard:`+board.String()+`","body":"Look"}`)
	w.exec(t, `DELETE FROM messages WHERE id = $1`, th.Thread.ID)

	wantError(t, w.api.do(t, "co", "POST", "/api/v1/threads/"+th.Thread.ID+"/read", ""), http.StatusNotFound, "not_found", "comment not found")
	if n := w.count(t, `SELECT count(*) FROM user_bookmarks WHERE kind = 'read' AND user_id = (SELECT id FROM users WHERE email = 'co@example.com')`); n != 0 {
		t.Errorf("%d read rows written for a thread with no root message", n)
	}
}

func TestATeamMemberWhoCanSeeTheTargetIsMentionable(t *testing.T) {
	t.Parallel()
	w := newWorld(t, false)
	ad := w.user(t, "ad", auth.RoleAdmin)
	tess := w.user(t, "tess", auth.RoleEditor)
	w.exec(t, `WITH t AS (INSERT INTO teams (workspace_id, name) VALUES ('00000000-0000-0000-0000-000000000001', 'payments') RETURNING id)
		INSERT INTO team_members (workspace_id, team_id, user_id) SELECT '00000000-0000-0000-0000-000000000001', id, $1 FROM t`, tess.ID)
	folder := w.restricted(t, "Payments", "strangers")
	w.exec(t, `INSERT INTO folder_permissions (workspace_id, folder_id, team_id, level) SELECT workspace_id, $1, id, 'view' FROM teams`, folder)
	board := w.dashboard(t, ad, folder, "Ledger")

	rec := w.api.do(t, "ad", "GET", "/api/v1/threads/mentionable?target=dashboard:"+board.String()+"&q=te", "")
	wantStatus(t, rec, http.StatusOK)
	if !strings.Contains(rec.Body.String(), tess.ID) {
		t.Errorf("mentionable = %s", rec.Body)
	}
	w.open(t, "ad", `{"target":"dashboard:`+board.String()+`","body":"@[tess](user:`+tess.ID+`) look"}`)
}

func TestMentionableUsersAreThoseWhoCanSeeTheTarget(t *testing.T) {
	t.Parallel()
	w := newWorld(t, false)
	ad := w.user(t, "ad", auth.RoleAdmin)
	w.user(t, "alice", auth.RoleEditor, "payments")
	w.user(t, "albert", auth.RoleEditor)
	w.user(t, "al_x", auth.RoleViewer, "payments")
	gone := w.user(t, "alfred", auth.RoleAdmin, "payments")
	w.exec(t, `DELETE FROM workspace_members WHERE user_id = $1`, gone.ID)
	folder := w.restricted(t, "Payments", "payments")
	board := w.dashboard(t, ad, folder, "Ledger")
	open := w.dashboard(t, ad, w.general, "Open")

	names := func(rec []byte) string {
		var got struct {
			Users []struct {
				Name  string `json:"name"`
				Email string `json:"email"`
			} `json:"users"`
			More bool `json:"more"`
		}
		if err := json.Unmarshal(rec, &got); err != nil {
			t.Fatal(err)
		}
		var out []string
		for _, p := range got.Users {
			out = append(out, p.Name)
		}
		if got.More {
			out = append(out, "...")
		}
		return strings.Join(out, ",")
	}
	for _, tc := range []struct{ query, want string }{
		{"target=dashboard:" + board.String() + "&q=al", "al_x,alice"},
		{"target=dashboard:" + board.String() + "&q=_", "al_x"},
		{"target=dashboard:" + open.String() + "&q=al", "al_x,albert,alice"},
		{"target=dashboard:" + open.String() + "&q=al&limit=2", "al_x,albert,..."},
		{"target=dashboard:" + open.String() + "&q=ad", ""},
		{"target=dashboard:" + open.String() + "&q=ALICE@EXAMPLE", "alice"},
	} {
		rec := w.api.do(t, "ad", "GET", "/api/v1/threads/mentionable?"+tc.query, "")
		wantStatus(t, rec, http.StatusOK)
		if got := names(rec.Body.Bytes()); got != tc.want {
			t.Errorf("%s = %q, want %q", tc.query, got, tc.want)
		}
	}
	wantError(t, w.api.do(t, "ad", "GET", "/api/v1/threads/mentionable?target=dashboard:"+open.String()+"&q="+strings.Repeat("a", 101), ""),
		http.StatusBadRequest, "invalid_request", "q must be at most 100 characters")
	wantError(t, w.api.do(t, "ad", "GET", "/api/v1/threads/mentionable?target=nope", ""), http.StatusUnprocessableEntity, "invalid_target", "")
}

func TestThreadsOpenOnAnnotationsObservationsAndProposals(t *testing.T) {
	t.Parallel()
	w := newWorld(t, false)
	ed := w.user(t, "ed", auth.RoleEditor)
	board := w.dashboard(t, ed, w.general, "Checkout")
	note := w.annotation(t, ed, board)
	obs := w.observation(t, ed, w.general, "Outage")
	prop := w.proposal(t, ed, board)

	for _, tc := range []struct{ target, owner string }{
		{"annotation:" + note.String(), board.String()},
		{"observation:" + obs.String(), obs.String()},
		{"proposal:" + prop.String(), board.String()},
	} {
		t.Run(tc.target, func(t *testing.T) {
			th := w.open(t, "ed", `{"target":"`+tc.target+`","body":"About `+tc.target+`"}`)
			if th.Thread.Version != nil || th.Thread.PanelID != nil {
				t.Errorf("thread = %+v", th.Thread)
			}
			p := w.list(t, "ed", "target="+tc.target)
			if len(p.Messages) != 1 || p.Messages[0].ID != th.Message.ID {
				t.Errorf("list = %+v", p)
			}
			if n := w.count(t, `SELECT count(*) FROM activity WHERE type = 'thread.opened' AND target_id = $1 AND coalesce(dashboard_id, observation_id)::text = $2`, th.Thread.ID, tc.owner); n != 1 {
				t.Errorf("thread.opened owned by %s = %d", tc.owner, n)
			}
		})
	}
}

func TestASecondPageThreadOnAnObservationBecomesAReplyButAnAnchoredOneOpens(t *testing.T) {
	t.Parallel()
	w := newWorld(t, false)
	ed := w.user(t, "ed", auth.RoleEditor)
	o, err := w.obs.Create(ctxAs(t, ed), ed, observations.CreateInput{FolderID: w.general, Title: "Outage", Blocks: []observations.BlockInput{
		{Kind: observations.KindText, Body: json.RawMessage(`{"markdown":"checkout failed"}`)},
	}})
	if err != nil {
		t.Fatal(err)
	}
	target := `"target":"observation:` + o.ID + `"`
	block := o.Blocks[0].ID
	page := w.open(t, "ed", `{`+target+`,"body":"Page"}`)

	rec := w.api.do(t, "ed", "POST", "/api/v1/threads", `{`+target+`,"block_id":"`+block+`","body":"Again"}`)

	wantStatus(t, rec, http.StatusCreated)
	again := decode[opened](t, rec)
	if again.Thread.ID != page.Thread.ID || again.Message.ID == page.Message.ID || again.Message.BlockID == nil || *again.Message.BlockID != block {
		t.Errorf("again = %+v, want a reply in the page thread on the block", again)
	}
	anchored := w.open(t, "ed", `{`+target+`,"block_id":"`+block+`","anchor":{"kind":"text","pos":{"x":0.5,"y":0.5},"quote":"checkout"},"body":"This word"}`)
	if anchored.Thread.ID == page.Thread.ID {
		t.Error("an anchored thread joined the page thread")
	}
	wantError(t, w.api.do(t, "ed", "POST", "/api/v1/threads", `{`+target+`,"block_id":"`+block+`","anchor":{"kind":"variable","pos":{"x":0,"y":0},"id":"env"},"body":"x"}`),
		http.StatusUnprocessableEntity, "invalid_anchor", "")
	note := w.annotation(t, ed, w.dashboard(t, ed, w.general, "Checkout"))
	wantError(t, w.api.do(t, "ed", "POST", "/api/v1/threads", `{"target":"annotation:`+note.String()+`","anchor":{"kind":"title","pos":{"x":0,"y":0}},"body":"x"}`),
		http.StatusUnprocessableEntity, "invalid_target", "anchor applies only to a dashboard or an observation")
	wantError(t, w.api.do(t, "ed", "POST", "/api/v1/threads/"+page.Thread.ID+"/messages", `{"body":"x","block_id":"nope"}`),
		http.StatusUnprocessableEntity, "invalid_block", "")
	wantError(t, w.api.do(t, "ed", "POST", "/api/v1/threads/"+page.Thread.ID+"/messages", `{"body":"x","reply_to_id":"`+anchored.Message.ID+`"}`),
		http.StatusUnprocessableEntity, "invalid_reply_to", "reply_to_id must be a message in this thread")
	wantError(t, w.api.do(t, "ed", "POST", "/api/v1/threads/"+page.Thread.ID+"/messages", `{"body":"x","reply_to_id":"nope"}`),
		http.StatusUnprocessableEntity, "invalid_reply_to", "")
}

func TestAResentMessageIsReplayedOnceAndItsClientIDIsNotReusedElsewhere(t *testing.T) {
	t.Parallel()
	w := newWorld(t, false)
	ed := w.user(t, "ed", auth.RoleEditor)
	board := w.dashboard(t, ed, w.general, "Checkout")
	other := w.dashboard(t, ed, w.general, "Other")
	const client = `"client_id":"0190a5c0-0000-7000-8000-0000000000c1"`

	first := w.open(t, "ed", `{"target":"dashboard:`+board.String()+`",`+client+`,"body":"Once"}`)
	rec := w.api.do(t, "ed", "POST", "/api/v1/threads", `{"target":"dashboard:`+board.String()+`",`+client+`,"body":"Once"}`)

	wantStatus(t, rec, http.StatusOK)
	again := decode[opened](t, rec)
	if !again.Replayed || again.Message.ID != first.Message.ID || again.Thread.ID != first.Thread.ID {
		t.Errorf("again = %+v", again)
	}
	const replyClient = `"client_id":"0190a5c0-0000-7000-8000-0000000000c2"`
	reply := w.reply(t, "ed", first.Thread.ID, `{`+replyClient+`,"body":"Twice"}`)
	rec = w.api.do(t, "ed", "POST", "/api/v1/threads/"+first.Thread.ID+"/messages", `{`+replyClient+`,"body":"Twice"}`)
	wantStatus(t, rec, http.StatusOK)
	if got := decode[opened](t, rec); !got.Replayed || got.Message.ID != reply.Message.ID {
		t.Errorf("replayed reply = %+v", got)
	}
	wantError(t, w.api.do(t, "ed", "POST", "/api/v1/threads", `{"target":"dashboard:`+other.String()+`",`+client+`,"body":"Once"}`),
		http.StatusUnprocessableEntity, "client_id_reused", "client_id was already used for a message elsewhere; send a new one")
	if n := w.count(t, `SELECT count(*) FROM messages WHERE kind IN ('message', 'run')`); n != 2 {
		t.Errorf("messages = %d", n)
	}
}

func TestAClosedProposalPostsItsOutcomeInItsThread(t *testing.T) {
	t.Parallel()
	w := newWorld(t, false)
	ed := w.user(t, "ed", auth.RoleEditor)
	board := w.dashboard(t, ed, w.general, "Checkout")
	discarded := w.proposal(t, ed, board)

	if _, err := w.props.Discard(ctxAs(t, ed), ed, discarded, "not needed"); err != nil {
		t.Fatal(err)
	}
	if body := w.text(t, `SELECT m.body FROM messages m JOIN conversations c ON c.id = m.conversation_id WHERE c.proposal_id = $1`, discarded); body != "Discarded.\n\nReason: not needed" {
		t.Errorf("discarded body = %q", body)
	}

	merged := w.proposal(t, ed, board)
	if _, err := w.props.Merge(ctxAs(t, ed), ed, merged, 1, nil); err != nil {
		t.Fatal(err)
	}
	if body := w.text(t, `SELECT m.body FROM messages m JOIN conversations c ON c.id = m.conversation_id WHERE c.proposal_id = $1`, merged); body != "Merged as version 2." {
		t.Errorf("merged body = %q", body)
	}

	long := w.proposal(t, ed, board)
	if err := w.svc.Closed(ctxAs(t, ed), ed, proposals.Closure{ProposalID: long, State: proposals.StateDiscarded, Reason: strings.Repeat("x", 3990)}); err != nil {
		t.Fatal(err)
	}
	if body := w.text(t, `SELECT m.body FROM messages m JOIN conversations c ON c.id = m.conversation_id WHERE c.proposal_id = $1`, long); body != "Discarded." {
		t.Errorf("a reason too long for a comment = %q, want it left out", body)
	}
	if err := w.svc.Closed(ctxAs(t, ed), ed, proposals.Closure{ProposalID: pgtype.UUID{Bytes: [16]byte{1}, Valid: true}, State: proposals.StateMerged}); err == nil {
		t.Error("a closure of an unknown proposal posted")
	}
}

func TestTheServiceAnswersAbilitiesAndReadsMessagesOnlyForThoseWhoSeeThem(t *testing.T) {
	t.Parallel()
	w := newWorld(t, false)
	ad := w.user(t, "ad", auth.RoleAdmin)
	co := w.user(t, "co", auth.RoleCommenter)
	out := w.user(t, "out", auth.RoleEditor)
	board := w.dashboard(t, ad, w.general, "Checkout")
	hidden := w.dashboard(t, ad, w.restricted(t, "Payments", "payments"), "Ledger")

	abilities, err := w.svc.Abilities(ctxAs(t, co), co, conversations.Target{Kind: conversations.KindDashboard, ID: board})
	if err != nil || !abilities.View || !abilities.Comment || abilities.Edit {
		t.Errorf("abilities = %+v %v", abilities, err)
	}
	if _, err := w.svc.Abilities(ctxAs(t, out), out, conversations.Target{Kind: conversations.KindDashboard, ID: hidden}); !errors.Is(err, conversations.ErrTargetNotFound) {
		t.Errorf("hidden abilities = %v", err)
	}
	if _, err := w.svc.Abilities(ctxAs(t, out), out, conversations.Target{Kind: "finding", ID: board}); err == nil {
		t.Error("a finding target was accepted")
	}

	th, first, err := w.svc.OpenThread(ctxAs(t, co), co, conversations.OpenInput{Target: conversations.Target{Kind: conversations.KindDashboard, ID: board}, Body: "Look"}, nil)
	if err != nil {
		t.Fatal(err)
	}
	_, second, err := w.svc.Reply(ctxAs(t, ad), ad, id(t, th.ID), conversations.ReplyInput{Body: "Seen"}, nil)
	if err != nil || second.ThreadID != th.ID {
		t.Fatalf("reply = %+v %v", second, err)
	}
	read, err := w.svc.Get(ctxAs(t, co), co, id(t, second.ID))
	if err != nil || read.Body != "Seen" || read.CanEdit || read.CanDelete {
		t.Errorf("read = %+v %v", read, err)
	}
	if _, err := w.svc.Get(ctxAs(t, co), co, id(t, unknownID)); !errors.Is(err, conversations.ErrNotFound) {
		t.Errorf("unknown message = %v", err)
	}
	w.exec(t, `UPDATE dashboards SET folder_id = $1 WHERE id = $2`, w.uuid(t, `SELECT folder_id FROM dashboards WHERE id = $1`, hidden), board)
	if _, err := w.svc.Get(ctxAs(t, co), co, id(t, first.ID)); !errors.Is(err, conversations.ErrNotFound) {
		t.Errorf("a message on a dashboard moved out of sight = %v", err)
	}
}
