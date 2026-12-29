package agentsview

import (
	"context"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5/pgtype"

	"github.com/observebase/observebase/internal/auth"
	"github.com/observebase/observebase/internal/db"
	"github.com/observebase/observebase/internal/db/dbtest"
	"github.com/observebase/observebase/internal/folders/foldertest"
	"github.com/observebase/observebase/internal/workspacesettings"
)

var moduleOff = Observebase{ModuleOn: func(context.Context) bool { return false }}

type roster struct {
	f        fixture
	ada, bob auth.Principal
	observer string
}

func newRoster(t *testing.T) roster {
	t.Helper()
	f := newFixture(t)
	r := roster{f: f, ada: f.user("ada", auth.RoleAdmin), bob: f.user("bob", auth.RoleEditor)}
	open := foldertest.Open(t, f.d, "Checkout")
	f.customAgentWatching(r.ada, "Nightly", open.String())
	f.grantAgent("Claude", f.grant(r.ada, "Claude Code", true))
	f.grantAgent("Bobs", f.grant(r.bob, "Cursor", true))
	f.accountAgent("ci", f.serviceAccount("ci", true))
	f.accountAgent("idle", f.serviceAccount("idle", false))
	f.a2aAgent(r.ada, "Remote")
	r.observer = f.one(`SELECT id FROM agents WHERE builtin AND owner_id IS NULL`)
	return r
}

func newHandler(d *dbtest.Database, observebase Observebase) *Handler {
	logger := slog.New(slog.DiscardHandler)
	return NewHandler(d.DB, observebase, workspacesettings.New(d.DB, logger, nil), logger)
}

func mustUUID(t *testing.T, s string) pgtype.UUID {
	t.Helper()
	id, err := db.ParseUUID(s)
	if err != nil {
		t.Fatal(err)
	}
	return id
}

func (r roster) turnOff(keys ...string) {
	r.f.t.Helper()
	for _, key := range keys {
		r.f.d.Exec(r.f.t, `INSERT INTO workspace_settings (workspace_id, key, value) VALUES ($1, $2, 'off')`, workspaceID, key)
	}
}

func (r roster) choose(who auth.Principal, observebase Observebase, query string) overviewJSON {
	r.f.t.Helper()
	return agentList(r.f.t, router(r.f.d, who, observebase), query)
}

func TestAPrivateChatOffersEveryKindTheCallerMayUseWhileTheSettingsAreOn(t *testing.T) {
	t.Parallel()
	r := newRoster(t)
	got := r.choose(r.ada, Observebase{}, "?purpose=private_responder")
	if want := []string{"Claude", "Nightly", "Observer", "Remote", "ci"}; !slices.Equal(names(got), want) {
		t.Errorf("ada may choose %v, want %v", names(got), want)
	}
	if got.DefaultAgentID == nil || *got.DefaultAgentID != r.observer {
		t.Errorf("default = %v, want the Observer %s", got.DefaultAgentID, r.observer)
	}
	if want := []string{"Bobs", "Nightly", "Observer", "ci"}; !slices.Equal(names(r.choose(r.bob, Observebase{}, "?purpose=private_responder")), want) {
		t.Errorf("bob may choose %v, want %v", names(r.choose(r.bob, Observebase{}, "?purpose=private_responder")), want)
	}
	if plain := r.choose(r.ada, Observebase{}, ""); plain.DefaultAgentID != nil {
		t.Errorf("a list with no purpose names a default: %v", *plain.DefaultAgentID)
	}
}

func TestEachPrivateChatSettingTurnsOffOnlyItsOwnKind(t *testing.T) {
	t.Parallel()
	cases := []struct {
		off  []string
		want []string
	}{
		{nil, []string{"Claude", "Nightly", "Observer", "Remote", "ci"}},
		{[]string{"private_chat_connected_agents"}, []string{"Nightly", "Observer", "Remote", "ci"}},
		{[]string{"private_chat_service_accounts"}, []string{"Claude", "Nightly", "Observer", "Remote"}},
		{[]string{"private_chat_a2a_agents"}, []string{"Claude", "Nightly", "Observer", "ci"}},
		{[]string{"private_chat_connected_agents", "private_chat_service_accounts"}, []string{"Nightly", "Observer", "Remote"}},
		{[]string{"private_chat_service_accounts", "private_chat_a2a_agents"}, []string{"Claude", "Nightly", "Observer"}},
		{[]string{"private_chat_connected_agents", "private_chat_a2a_agents"}, []string{"Nightly", "Observer", "ci"}},
		{[]string{"private_chat_connected_agents", "private_chat_service_accounts", "private_chat_a2a_agents"}, []string{"Nightly", "Observer"}},
	}
	for _, c := range cases {
		t.Run(strings.Join(c.off, "+"), func(t *testing.T) {
			t.Parallel()
			r := newRoster(t)
			r.turnOff(c.off...)
			if got := names(r.choose(r.ada, Observebase{}, "?purpose=private_responder")); !slices.Equal(got, c.want) {
				t.Errorf("with %v off ada may choose %v, want %v", c.off, got, c.want)
			}
		})
	}
}

func TestTheSettingsLeaveASharedChatAndACommentAgentAlone(t *testing.T) {
	t.Parallel()
	r := newRoster(t)
	r.turnOff("private_chat_connected_agents", "private_chat_service_accounts", "private_chat_a2a_agents")
	for purpose, want := range map[string][]string{
		"shared_responder": {"Claude", "Nightly", "Observer", "Remote", "ci"},
		"comment_agent":    {"Claude", "Nightly", "Observer", "Remote"},
	} {
		if got := names(r.choose(r.ada, Observebase{}, "?purpose="+purpose)); !slices.Equal(got, want) {
			t.Errorf("%s offers %v, want %v", purpose, got, want)
		}
	}
}

func TestWithTheModuleOffNoPurposeOffersObserverOrACustomAgentAndThereIsNoDefault(t *testing.T) {
	t.Parallel()
	r := newRoster(t)
	for _, purpose := range []string{"private_responder", "shared_responder", "comment_agent"} {
		got := r.choose(r.ada, moduleOff, "?purpose="+purpose)
		want := []string{"Claude", "Remote", "ci"}
		if purpose == "comment_agent" {
			want = []string{"Claude", "Remote"}
		}
		if !slices.Equal(names(got), want) {
			t.Errorf("%s offers %v, want %v", purpose, names(got), want)
		}
		if got.DefaultAgentID != nil {
			t.Errorf("%s names a default with the module off: %s", purpose, *got.DefaultAgentID)
		}
	}
}

func TestEveryMemberIsOfferedACustomAgentButNotAnA2AAgentTheyCannotSee(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	ada := f.user("ada", auth.RoleEditor)
	bob := f.user("bob", auth.RoleEditor)
	closed := foldertest.AdminsOnly(t, f.d, "Private")
	f.customAgentWatching(ada, "Hidden", closed.String())
	f.a2aAgent(ada, "Remote")
	r := roster{f: f, ada: ada, bob: bob}
	if got := names(r.choose(bob, Observebase{}, "?purpose=comment_agent")); !slices.Equal(got, []string{"Hidden", "Observer"}) {
		t.Errorf("bob may choose %v, want Observer and the custom agent", got)
	}
}

func TestASubjectIsReadWithTheCallersOwnAccess(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	ada := f.user("ada", auth.RoleEditor)
	bob := f.user("bob", auth.RoleEditor)
	root := f.user("root", auth.RoleAdmin)
	open := foldertest.Open(t, f.d, "Checkout")
	closed := foldertest.AdminsOnly(t, f.d, "Private")
	visible := f.dashboard("Visible", ada)
	hidden := f.dashboard("Hidden", ada)
	f.d.Exec(t, `UPDATE dashboards SET folder_id = $2 WHERE id = $1`, visible, open.String())
	f.d.Exec(t, `UPDATE dashboards SET folder_id = $2 WHERE id = $1`, hidden, closed.String())
	openAgent := f.customAgentWatching(ada, "Open agent", open.String())
	closedAgent := f.customAgentWatching(ada, "Closed agent", closed.String())
	closedRemote := f.a2aAgent(ada, "Remote")
	for _, c := range []struct {
		who     auth.Principal
		subject string
		code    int
	}{
		{bob, "home", http.StatusOK},
		{bob, "dashboard:" + visible, http.StatusOK},
		{bob, "dashboard:" + hidden, http.StatusNotFound},
		{root, "dashboard:" + hidden, http.StatusOK},
		{bob, "dashboard:00000000-0000-0000-0000-0000000000aa", http.StatusNotFound},
		{bob, "agent:" + openAgent, http.StatusOK},
		{bob, "agent:" + closedAgent, http.StatusOK},
		{bob, "agent:" + closedRemote, http.StatusNotFound},
		{ada, "agent:" + closedAgent, http.StatusOK},
		{bob, "observation:00000000-0000-0000-0000-0000000000aa", http.StatusNotFound},
		{bob, "proposal:00000000-0000-0000-0000-0000000000aa", http.StatusNotFound},
		{bob, "dashboard", http.StatusBadRequest},
		{bob, "dashboard:nope", http.StatusBadRequest},
		{bob, "folder:" + visible, http.StatusBadRequest},
		{bob, "", http.StatusBadRequest},
	} {
		var body map[string]any
		path := "/api/v1/agents?purpose=comment_agent&subject=" + c.subject
		if code := get(t, router(f.d, c.who, Observebase{}), path, &body); code != c.code {
			t.Errorf("%s as %s = %d %v, want %d", c.subject, c.who.Name, code, body, c.code)
		}
	}
}

func TestAPurposeOrASubjectThatIsNotKnownIsRefused(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	h := router(f.d, f.user("ada", auth.RoleEditor), Observebase{})
	for _, q := range []string{"?purpose=ruler", "?purpose=", "?subject=home"} {
		var body map[string]any
		if code := get(t, h, "/api/v1/agents"+q, &body); code != http.StatusBadRequest || body["code"] != "invalid_request" {
			t.Errorf("GET /agents%s = %d %v, want 400 invalid_request", q, code, body)
		}
	}
}

func TestTheCheckAnswersWhatTheListOffers(t *testing.T) {
	t.Parallel()
	r := newRoster(t)
	r.turnOff("private_chat_a2a_agents")
	h := newHandler(r.f.d, Observebase{})
	id := func(name string) string { return r.f.one(`SELECT id FROM agents WHERE name = $1`, name) }
	hidden := foldertest.AdminsOnly(t, r.f.d, "Private")
	dashboard := r.f.dashboard("Hidden", r.ada)
	r.f.d.Exec(t, `UPDATE dashboards SET folder_id = $2 WHERE id = $1`, dashboard, hidden.String())
	root := r.f.user("root", auth.RoleAdmin)
	subject, err := ParseSubject("dashboard:" + dashboard)
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct {
		who     auth.Principal
		purpose Purpose
		subject *Subject
		agent   string
		want    bool
	}{
		{r.ada, PurposePrivateResponder, nil, "Observer", true},
		{r.ada, PurposePrivateResponder, nil, "Claude", true},
		{r.ada, PurposePrivateResponder, nil, "Remote", false},
		{r.ada, PurposeSharedResponder, nil, "Remote", true},
		{r.ada, PurposeCommentAgent, nil, "Remote", true},
		{r.ada, PurposePrivateResponder, nil, "Bobs", false},
		{r.bob, PurposePrivateResponder, nil, "Bobs", true},
		{r.bob, PurposePrivateResponder, nil, "Claude", false},
		{r.bob, PurposePrivateResponder, &subject, "Observer", false},
		{root, PurposeCommentAgent, &subject, "Observer", true},
		{r.ada, PurposeCommentAgent, nil, "idle", false},
		{r.ada, PurposeCommentAgent, nil, "ci", false},
		{r.ada, PurposeSharedResponder, nil, "ci", true},
		{r.bob, PurposeSharedResponder, nil, "Remote", false},
	} {
		got, err := h.MayChoose(t.Context(), c.who, c.subject, c.purpose, mustUUID(t, id(c.agent)))
		if err != nil || got != c.want {
			t.Errorf("%s choosing %s for %s = %v, %v, want %v", c.who.Name, c.agent, c.purpose, got, err, c.want)
		}
	}
	if _, err := h.MayChoose(t.Context(), r.ada, nil, Purpose("other"), mustUUID(t, r.observer)); err == nil {
		t.Error("an unknown purpose was accepted")
	}
}

func TestWithNoObserverRowThereIsNoDefault(t *testing.T) {
	t.Parallel()
	r := newRoster(t)
	r.f.d.Exec(t, `DELETE FROM agents WHERE builtin AND owner_id IS NULL`)
	got := r.choose(r.ada, Observebase{}, "?purpose=private_responder")
	if got.DefaultAgentID != nil {
		t.Errorf("default = %s, want none", *got.DefaultAgentID)
	}
}

func TestASettingsStoreThatCannotBeReadIsAnInternalError(t *testing.T) {
	t.Parallel()
	r := newRoster(t)
	r.f.d.Exec(t, `DROP TABLE workspace_settings CASCADE`)
	var body map[string]any
	if code := get(t, router(r.f.d, r.ada, Observebase{}), "/api/v1/agents?purpose=private_responder", &body); code != http.StatusInternalServerError || body["code"] != "internal" {
		t.Errorf("GET = %d %v, want 500 internal", code, body)
	}
}

func TestACallerWhoLeftBeforeTheAnswerIsNotToldOfAFailure(t *testing.T) {
	t.Parallel()
	r := newRoster(t)
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	w := httptest.NewRecorder()
	req := httptest.NewRequestWithContext(ctx, http.MethodGet, "/api/v1/agents?purpose=private_responder", nil)
	router(r.f.d, r.ada, Observebase{}).ServeHTTP(w, req)
	if strings.Contains(w.Body.String(), "internal") {
		t.Errorf("a left caller was answered %d %s", w.Code, w.Body)
	}
}

func TestACallerWhoseIdIsNotAnIdCannotChooseAnything(t *testing.T) {
	t.Parallel()
	r := newRoster(t)
	h := newHandler(r.f.d, Observebase{})
	nobody := auth.Principal{Kind: auth.KindUser, ID: "nobody", Role: auth.RoleEditor}
	subject := Subject{Kind: SubjectDashboard, ID: mustUUID(t, r.f.dashboard("Any", r.ada))}
	for _, s := range []*Subject{nil, &subject} {
		if _, err := h.MayChoose(t.Context(), nobody, s, PurposeCommentAgent, mustUUID(t, r.observer)); err == nil {
			t.Errorf("subject %v: a caller with no id was accepted", s)
		}
	}
}

func TestAnA2AAgentIsOfferedOnlyToWhoCouldStartItsRun(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	root := f.user("root", auth.RoleAdmin)
	ed := f.user("ed", auth.RoleEditor)
	for _, state := range []string{"active", "paused_admin", "paused", "paused_budget", "stopped_lost_access", "unreachable"} {
		id := f.a2aAgent(ed, "Agent "+state)
		f.d.Exec(t, `UPDATE agents SET state = $2 WHERE id = $1`, id, state)
	}
	r := roster{f: f}
	want := []string{"Agent active", "Agent paused_admin", "Observer"}
	for _, purpose := range []string{"private_responder", "shared_responder", "comment_agent"} {
		if got := names(r.choose(root, Observebase{}, "?purpose="+purpose)); !slices.Equal(got, want) {
			t.Errorf("an Admin is offered %v for %s, want %v", got, purpose, want)
		}
		if got := names(r.choose(ed, Observebase{}, "?purpose="+purpose)); !slices.Equal(got, []string{"Observer"}) {
			t.Errorf("the owner, an Editor, is offered %v for %s, want only Observer", got, purpose)
		}
	}
	if got := names(r.choose(root, Observebase{}, "")); len(got) != 7 {
		t.Errorf("the plain list holds %v: it must keep every A2A agent", got)
	}
}

func TestACustomAgentIsOfferedAndAcceptedForEveryPurposeOnlyWhileItIsActiveAndNeverOnceDeleted(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	ed := f.user("ed", auth.RoleEditor)
	open := foldertest.Open(t, f.d, "Checkout")
	ids := map[string]string{}
	for _, state := range []string{"active", "paused", "paused_budget", "paused_admin", "stopped_lost_access", "unreachable"} {
		ids[state] = f.customAgentWatching(ed, "Agent "+state, open.String())
		f.d.Exec(t, `UPDATE agents SET state = $2 WHERE id = $1`, ids[state], state)
	}
	ids["deleted"] = f.customAgentWatching(ed, "Agent deleted", open.String())
	f.d.Exec(t, `UPDATE agents SET deleted_at = now() WHERE id = $1`, ids["deleted"])
	r := roster{f: f}
	h := newHandler(f.d, Observebase{})
	for _, c := range []struct {
		purpose Purpose
		want    []string
	}{
		{PurposePrivateResponder, []string{"Agent active", "Observer"}},
		{PurposeSharedResponder, []string{"Agent active", "Observer"}},
		{PurposeCommentAgent, []string{"Agent active", "Observer"}},
	} {
		if got := names(r.choose(ed, Observebase{}, "?purpose="+string(c.purpose))); !slices.Equal(got, c.want) {
			t.Errorf("%s offers %v, want %v", c.purpose, got, c.want)
		}
		for state, id := range ids {
			may, err := h.MayChoose(t.Context(), ed, nil, c.purpose, mustUUID(t, id))
			if want := state == "active"; err != nil || may != want {
				t.Errorf("%s: choosing the %s custom agent = %v, %v, want %v", c.purpose, state, may, err, want)
			}
		}
	}
	if got := names(r.choose(ed, Observebase{}, "")); len(got) != 7 {
		t.Errorf("the plain list holds %v: it must keep every custom agent, paused ones included, and no deleted one", got)
	}
}

func TestWithTheMCPServerOffNoPurposeOffersAnAgentThatConnectsThroughIt(t *testing.T) {
	t.Parallel()
	r := newRoster(t)
	serverOff := Observebase{MCPServerOn: func(context.Context) bool { return false }}
	serverOn := Observebase{MCPServerOn: func(context.Context) bool { return true }}
	for _, purpose := range []string{"private_responder", "shared_responder", "comment_agent"} {
		on, off := names(r.choose(r.ada, serverOn, "?purpose="+purpose)), names(r.choose(r.ada, serverOff, "?purpose="+purpose))
		if !slices.Contains(on, "Claude") {
			t.Errorf("on: %s offers %v, want Claude in it", purpose, on)
		}
		if slices.Contains(off, "Claude") || slices.Contains(off, "ci") || !slices.Contains(off, "Remote") || !slices.Contains(off, "Observer") {
			t.Errorf("off: %s offers %v", purpose, off)
		}
	}
}
