package revisions

import (
	"net/http"
	"slices"
	"testing"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/observebase/observebase/internal/auth"
	"github.com/observebase/observebase/internal/db/dbsqlc"
)

const testWorkspace = "00000000-0000-0000-0000-000000000001"

func (w *world) proposal(dashboard pgtype.UUID, by auth.Principal) string {
	w.t.Helper()
	var id string
	if err := w.d.SQLDB(w.t).QueryRowContext(w.t.Context(), `INSERT INTO proposals (workspace_id, dashboard_id, title, author_kind, author_id, author_name)
		VALUES ($1, $2, 'Add a latency panel', 'user', $3, $4) RETURNING id::text`, testWorkspace, dashboard.String(), by.ID, by.Name).Scan(&id); err != nil {
		w.t.Fatal(err)
	}
	return id
}

func (w *world) sharedChat(dashboard pgtype.UUID, author auth.Principal, mentioned ...auth.Principal) string {
	w.t.Helper()
	var id string
	if err := w.d.SQLDB(w.t).QueryRowContext(w.t.Context(), `INSERT INTO conversations (workspace_id, subject_kind, dashboard_id, visibility) VALUES ($1, 'dashboard', $2, 'shared') RETURNING id::text`,
		testWorkspace, dashboard.String()).Scan(&id); err != nil {
		w.t.Fatal(err)
	}
	refs := `{}`
	if len(mentioned) > 0 {
		refs = `{"mentions":[{"kind":"user","id":"` + mentioned[0].ID + `","name":"` + mentioned[0].Name + `"}]}`
	}
	if err := w.exec(`INSERT INTO messages (workspace_id, conversation_id, kind, author_kind, author_id, author_name, body, refs) VALUES ($1, $2, 'message', 'user', $3, $4, 'Look at p99', $5::jsonb)`,
		testWorkspace, id, author.ID, author.Name, refs); err != nil {
		w.t.Fatal(err)
	}
	return id
}

func (w *world) sharedAgentChat(agent string, author auth.Principal) string {
	w.t.Helper()
	var id string
	if err := w.d.SQLDB(w.t).QueryRowContext(w.t.Context(), `INSERT INTO conversations (workspace_id, subject_kind, agent_id, visibility) VALUES ($1, 'agent', $2, 'shared') RETURNING id::text`,
		testWorkspace, agent).Scan(&id); err != nil {
		w.t.Fatal(err)
	}
	if err := w.exec(`INSERT INTO messages (workspace_id, conversation_id, kind, author_kind, author_id, author_name, body) VALUES ($1, $2, 'message', 'user', $3, $4, 'Watch p99')`,
		testWorkspace, id, author.ID, author.Name); err != nil {
		w.t.Fatal(err)
	}
	return id
}

func chatIDs(body map[string]any) []string {
	var ids []string
	for _, c := range body["chats"].([]any) {
		ids = append(ids, c.(map[string]any)["id"].(string))
	}
	return ids
}

func TestOpeningAChatMakesAnEmptyPrivateChatOnASubjectItsOwnerCanRead(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	ada, grace, root := w.user("Ada", auth.RoleEditor), w.user("Grace", auth.RoleViewer), w.superuser("Root")
	dashboard := w.dashboard("Checkout", pgtype.UUID{})
	hidden := w.dashboard("Payroll", w.restrictedFolder(root))
	observation := w.observation(pgtype.UUID{}, ada)
	agent := w.customAgent(ada, "Watcher")
	proposal := w.proposal(dashboard, ada)
	open := func(p auth.Principal, kind string, id string, status int) map[string]any {
		subject := map[string]any{"kind": kind}
		if id != "" {
			subject["id"] = id
		}
		return w.want(p, http.MethodPost, "/chats", map[string]any{"subject": subject}, status)
	}

	home := open(ada, "home", "", http.StatusCreated)
	if home["visibility"] != "private" || home["turns"] != 0.0 || home["last_turn"] != nil || home["read_only"] != false || home["owner"].(map[string]any)["kind"] != "user" ||
		home["subject"].(map[string]any)["kind"] != "home" || home["subject"].(map[string]any)["id"] != nil || home["dashboard_id"] != nil {
		t.Errorf("home chat = %v", home)
	}
	onDashboard := open(ada, "dashboard", dashboard.String(), http.StatusCreated)
	if onDashboard["dashboard_id"] != dashboard.String() || onDashboard["subject"].(map[string]any)["id"] != dashboard.String() || onDashboard["dashboard_title"] != "Checkout" {
		t.Errorf("dashboard chat = %v", onDashboard)
	}
	onObservation := open(ada, "observation", observation.String(), http.StatusCreated)
	onAgent := open(ada, "agent", agent, http.StatusCreated)
	onProposal := open(ada, "proposal", proposal, http.StatusCreated)
	if onObservation["observation_id"] != observation.String() || onAgent["subject"].(map[string]any)["id"] != agent || onProposal["subject"].(map[string]any)["kind"] != "proposal" {
		t.Errorf("chats = %v %v %v", onObservation, onAgent, onProposal)
	}
	open(grace, "home", "", http.StatusCreated)

	for query, want := range map[string][]string{
		"?subject=home": {home["id"].(string)},
		"?subject=dashboard:" + dashboard.String(): {onDashboard["id"].(string)},
		"?subject=dashboard":                       {onDashboard["id"].(string)},
		"?subject=observation":                     {onObservation["id"].(string)},
		"?subject=agent:" + agent:                  {onAgent["id"].(string)},
		"?custom_agent=" + agent:                   {onAgent["id"].(string)},
		"?subject=proposal:" + proposal:            {onProposal["id"].(string)},
		"?visibility=shared":                       nil,
		"?mine=false":                              nil,
	} {
		got := w.want(ada, http.MethodGet, "/chats"+query, nil, http.StatusOK)
		if ids := chatIDs(got); len(ids) != len(want) || (len(want) == 1 && ids[0] != want[0]) || int(got["total_count"].(float64)) != len(want) {
			t.Errorf("GET /chats%s = %v, want %v", query, ids, want)
		}
	}
	if got := chatIDs(w.want(ada, http.MethodGet, "/chats?visibility=private&mine=true", nil, http.StatusOK)); len(got) != 5 {
		t.Errorf("private chats of Ada = %v", got)
	}
	if got := chatIDs(w.want(grace, http.MethodGet, "/chats", nil, http.StatusOK)); len(got) != 1 {
		t.Errorf("another user's chats = %v", got)
	}
	if got := w.want(root, http.MethodGet, "/chats?scope=all&mine=false", nil, http.StatusOK); len(chatIDs(got)) != 6 {
		t.Errorf("an Admin lists %v", chatIDs(got))
	}
	w.want(ada, http.MethodGet, "/chats/"+home["id"].(string), nil, http.StatusOK)
	w.want(grace, http.MethodGet, "/chats/"+home["id"].(string), nil, http.StatusNotFound)
	w.want(root, http.MethodGet, "/chats/"+home["id"].(string), nil, http.StatusOK)

	for name, tc := range map[string]struct{ kind, id string }{
		"a dashboard in a folder the caller cannot read": {"dashboard", hidden.String()},
		"a dashboard that does not exist":                {"dashboard", uuid.NewString()},
		"an observation that does not exist":             {"observation", uuid.NewString()},
		"a custom agent that does not exist":             {"agent", uuid.NewString()},
		"a proposal that does not exist":                 {"proposal", uuid.NewString()},
	} {
		if got := open(ada, tc.kind, tc.id, http.StatusNotFound); got["code"] != "not_found" {
			t.Errorf("%s = %v", name, got)
		}
	}
	open(root, "dashboard", hidden.String(), http.StatusCreated)
	hiddenProposal := w.proposal(hidden, root)
	open(ada, "proposal", hiddenProposal, http.StatusNotFound)
}

func TestOpeningAChatRefusesASubjectOrVisibilityThatDoesNotFit(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	ada := w.user("Ada", auth.RoleViewer)
	for name, body := range map[string]any{
		"no subject":             map[string]any{},
		"an unknown kind":        map[string]any{"subject": map[string]any{"kind": "folder", "id": uuid.NewString()}},
		"a home chat with an id": map[string]any{"subject": map[string]any{"kind": "home", "id": uuid.NewString()}},
		"a dashboard without id": map[string]any{"subject": map[string]any{"kind": "dashboard"}},
		"a bad id":               map[string]any{"subject": map[string]any{"kind": "dashboard", "id": "x"}},
		"a shared chat":          map[string]any{"subject": map[string]any{"kind": "home"}, "visibility": "shared"},
		"an unknown field":       map[string]any{"subject": map[string]any{"kind": "home"}, "title": "x"},
	} {
		if code, got := w.do(ada, http.MethodPost, "/chats", body); code != http.StatusBadRequest || got["code"] != "invalid_request" {
			t.Errorf("%s = %d %v", name, code, got)
		}
	}
	for _, query := range []string{"?subject=folder:" + uuid.NewString(), "?subject=home:" + uuid.NewString(), "?subject=dashboard:x", "?visibility=public", "?mine=maybe", "?custom_agent=x"} {
		if code, _ := w.do(ada, http.MethodGet, "/chats"+query, nil); code != http.StatusBadRequest {
			t.Errorf("GET /chats%s = %d", query, code)
		}
	}
	if got := w.want(ada, http.MethodPost, "/chats", map[string]any{"subject": map[string]any{"kind": "home"}, "visibility": "private"}, http.StatusCreated); got["visibility"] != "private" {
		t.Errorf("a private chat = %v", got)
	}
}

func TestTheChatListIncludesTheSharedChatsItsReaderTookPartIn(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	ada, grace, vic, root := w.user("Ada", auth.RoleEditor), w.user("Grace", auth.RoleEditor), w.user("Vic", auth.RoleViewer), w.superuser("Root")
	checkout := w.dashboard("Checkout", pgtype.UUID{})
	payments := w.dashboard("Payments", pgtype.UUID{})
	payroll := w.dashboard("Payroll", w.restrictedFolder(root))
	spoken := w.sharedChat(checkout, ada, grace)
	unspoken := w.sharedChat(payments, ada)
	secret := w.sharedChat(payroll, ada)
	private := w.want(ada, http.MethodPost, "/chats", map[string]any{"subject": map[string]any{"kind": "dashboard", "id": checkout.String()}}, http.StatusCreated)["id"].(string)

	list := func(p auth.Principal, query string) map[string]any {
		return w.want(p, http.MethodGet, "/chats"+query, nil, http.StatusOK)
	}
	ids := func(p auth.Principal, query string) map[string]bool {
		out := map[string]bool{}
		for _, id := range chatIDs(list(p, query)) {
			out[id] = true
		}
		return out
	}
	if got := ids(ada, ""); len(got) != 3 || !got[spoken] || !got[unspoken] || !got[private] || got[secret] {
		t.Errorf("Ada lists %v, want her private chat and the two shared chats she wrote in, not the one on a dashboard she cannot read", got)
	}
	if got := ids(grace, ""); len(got) != 1 || !got[spoken] {
		t.Errorf("a user mentioned in a shared chat lists %v", got)
	}
	if got := ids(vic, ""); len(got) != 0 {
		t.Errorf("a user who took no part lists %v", got)
	}
	if got := ids(root, "?scope=all"); len(got) != 1 || !got[private] {
		t.Errorf("an Admin who took no part lists %v, want only the private chats of everyone", got)
	}
	shared := list(ada, "?visibility=shared")
	if got := chatIDs(shared); len(got) != 2 || shared["total_count"] != 2.0 {
		t.Errorf("shared chats = %v", got)
	}
	var seen map[string]any
	for _, c := range shared["chats"].([]any) {
		if c.(map[string]any)["id"] == spoken {
			seen = c.(map[string]any)
		}
	}
	if seen["visibility"] != "shared" || seen["title"] != "Checkout" || seen["read_only"] != false || seen["owner"].(map[string]any)["kind"] != "workspace" ||
		seen["subject"].(map[string]any)["kind"] != "dashboard" || seen["dashboard_id"] != checkout.String() {
		t.Errorf("shared chat = %v", seen)
	}
	if got := ids(ada, "?visibility=private"); len(got) != 1 || !got[private] {
		t.Errorf("private chats = %v", got)
	}
	if got := ids(ada, "?mine=true&subject=dashboard:"+payments.String()); len(got) != 1 || !got[unspoken] {
		t.Errorf("shared chats of a dashboard = %v", got)
	}
	if got := ids(ada, "?mine=false"); len(got) != 0 {
		t.Errorf("chats that are not Ada's = %v", got)
	}
	w.want(ada, http.MethodGet, "/chats/"+spoken, nil, http.StatusNotFound)
}

func TestACustomAgentsSharedChatIsNeverListedAndItsPrivateChatsAre(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	ada, vic, root := w.user("Ada", auth.RoleEditor), w.user("Vic", auth.RoleViewer), w.superuser("Root")
	agent := w.customAgent(ada, "Watcher")
	subject := map[string]any{"subject": map[string]any{"kind": "agent", "id": agent}}

	if got := w.want(vic, http.MethodPost, "/chats", subject, http.StatusNotFound); got["code"] != "not_found" {
		t.Errorf("a Viewer opening a chat on an agent they cannot view = %v", got)
	}
	private := w.want(ada, http.MethodPost, "/chats", subject, http.StatusCreated)["id"].(string)
	w.want(root, http.MethodPost, "/chats", subject, http.StatusCreated)

	shared := w.sharedAgentChat(agent, ada)
	if err := w.exec(`INSERT INTO messages (workspace_id, conversation_id, kind, author_kind, author_id, author_name, body) VALUES ($1, $2, 'message', 'user', $3, 'Root', 'Noted')`, testWorkspace, shared, root.ID); err != nil {
		t.Fatal(err)
	}
	for name, by := range map[string]auth.Principal{"the owner": ada, "an Admin": root, "a past participant": vic} {
		listed := w.want(by, http.MethodGet, "/chats?visibility=shared", nil, http.StatusOK)
		if len(chatIDs(listed)) != 0 || int(listed["total_count"].(float64)) != 0 {
			t.Errorf("%s lists shared chats %v with total %v, want none", name, chatIDs(listed), listed["total_count"])
		}
		if all := chatIDs(w.want(by, http.MethodGet, "/chats?subject=agent", nil, http.StatusOK)); slices.Contains(all, shared) {
			t.Errorf("%s lists the agent's shared chat among %v", name, all)
		}
	}
	if got := chatIDs(w.want(ada, http.MethodGet, "/chats?subject=agent:"+agent, nil, http.StatusOK)); len(got) != 1 || got[0] != private {
		t.Errorf("Ada lists %v, want her private chat %s", got, private)
	}
}

func TestAChatOnAnAgentOrProposalIsNotAttachedToADashboardAnAnswerMakes(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	ada := w.user("Ada", auth.RoleEditor)
	dashboard := w.dashboard("Checkout", pgtype.UUID{})
	owner := mustUUID(t, ada.ID)
	agent, proposal := w.customAgent(ada, "Watcher"), w.proposal(dashboard, ada)
	for kind, id := range map[string]string{"agent": agent, "proposal": proposal} {
		chat := w.want(ada, http.MethodPost, "/chats", map[string]any{"subject": map[string]any{"kind": kind, "id": id}}, http.StatusCreated)["id"].(string)
		chatID := mustUUID(t, chat)
		err := w.svc.db.InTx(t.Context(), func(q *dbsqlc.Queries) error {
			if err := q.SetChatSubjectDashboard(t.Context(), dbsqlc.SetChatSubjectDashboardParams{ID: chatID, DashboardID: dashboard}); err != nil {
				return err
			}
			return q.AttachRunChatToDashboard(t.Context(), dbsqlc.AttachRunChatToDashboardParams{RunID: chatID, DashboardID: dashboard, OwnerKind: "user", OwnerID: owner})
		})
		if err != nil {
			t.Fatalf("attaching a %s chat: %v", kind, err)
		}
		var subjectKind string
		var attached bool
		if err := w.d.SQLDB(t).QueryRowContext(t.Context(), `SELECT v.subject_kind, v.dashboard_id IS NOT NULL FROM conversations v WHERE v.id = $1`, chat).Scan(&subjectKind, &attached); err != nil {
			t.Fatal(err)
		}
		if subjectKind != kind || attached {
			t.Errorf("a %s chat reads subject %s attached %v after an answer was saved as a dashboard", kind, subjectKind, attached)
		}
	}
}

func TestAProposalsDiscussionIsNotListedAsAChat(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	ada := w.user("Ada", auth.RoleEditor)
	dashboard := w.dashboard("Checkout", pgtype.UUID{})
	discussion := w.sharedChat(dashboard, ada)
	proposal := w.proposal(dashboard, ada)
	var closure string
	if err := w.d.SQLDB(t).QueryRowContext(t.Context(), `INSERT INTO conversations (workspace_id, subject_kind, proposal_id, visibility) VALUES ($1, 'proposal', $2, 'shared') RETURNING id::text`,
		testWorkspace, proposal).Scan(&closure); err != nil {
		t.Fatal(err)
	}
	if err := w.exec(`INSERT INTO messages (workspace_id, conversation_id, kind, author_kind, author_id, author_name, body) VALUES ($1, $2, 'message', 'user', $3, $4, 'Merged as version 2.')`,
		testWorkspace, closure, ada.ID, ada.Name); err != nil {
		t.Fatal(err)
	}
	listed := w.sharedChats(ada, "")
	if len(listed) != 1 || listed[0]["id"] != discussion {
		t.Errorf("shared chats = %v, want only the dashboard's discussion %s", listed, discussion)
	}
	if got := w.want(ada, http.MethodGet, "/chats?visibility=shared", nil, http.StatusOK)["total_count"]; got != 1.0 {
		t.Errorf("shared chats count %v, want 1", got)
	}
}
