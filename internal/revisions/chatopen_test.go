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
	w.svc.RespondersWith(&pickRules{})
	w.start(ada, map[string]any{"prompt": "What moved?", "chat_id": onAgent["id"]})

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

	w.want(vic, http.MethodPost, "/chats", subject, http.StatusCreated)
	private := w.want(ada, http.MethodPost, "/chats", subject, http.StatusCreated)["id"].(string)
	w.want(root, http.MethodPost, "/chats", subject, http.StatusCreated)
	w.svc.RespondersWith(&pickRules{})
	w.start(ada, map[string]any{"prompt": "What moved?", "chat_id": private})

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

func TestEachPersonHasOneChatWithAnAgent(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	ada, root := w.user("Ada", auth.RoleEditor), w.user("Root", auth.RoleAdmin)
	agent := w.customAgent(ada, "Watcher")
	subject := map[string]any{"subject": map[string]any{"kind": "agent", "id": agent}}
	open := func(by auth.Principal, status int) string {
		return w.want(by, http.MethodPost, "/chats", subject, status)["id"].(string)
	}

	first := open(ada, http.StatusCreated)
	if again := open(ada, http.StatusOK); again != first {
		t.Errorf("opening the chat again made %s, want %s", again, first)
	}
	if other := open(root, http.StatusCreated); other == first {
		t.Error("two people share one private chat with the agent")
	}
	w.want(root, http.MethodGet, "/chats/"+first, nil, http.StatusNotFound)

	w.want(ada, http.MethodPut, "/chats/"+first+"/state", map[string]any{"archived": true}, http.StatusOK)
	if again := open(ada, http.StatusOK); again != first {
		t.Errorf("opening an archived chat made %s, want %s", again, first)
	}

	if err := w.exec(`UPDATE agents SET deleted_at = now() WHERE id = $1`, agent); err != nil {
		t.Fatal(err)
	}
	w.want(ada, http.MethodPost, "/chats", subject, http.StatusNotFound)
}

func TestAChatWithAnAgentIsListedOnceItsOwnerWritesInIt(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	ada, root := w.user("Ada", auth.RoleEditor), w.superuser("Root")
	agent := w.customAgent(ada, "Watcher")
	w.svc.RespondersWith(&pickRules{})
	chat := w.want(ada, http.MethodPost, "/chats", map[string]any{"subject": map[string]any{"kind": "agent", "id": agent}}, http.StatusCreated)["id"].(string)
	wantListed := func(when string, want ...string) {
		t.Helper()
		for path, by := range map[string]auth.Principal{"/chats": ada, "/chats?subject=agent:" + agent: ada, "/chats?scope=all": root} {
			listed := w.want(by, http.MethodGet, path, nil, http.StatusOK)
			if got := chatIDs(listed); !slices.Equal(got, want) || int(listed["total_count"].(float64)) != len(want) {
				t.Errorf("%s, GET %s lists %v with total %v, want %v", when, path, got, listed["total_count"], want)
			}
		}
	}

	wantListed("before Ada writes")
	w.start(ada, map[string]any{"prompt": "What moved?", "chat_id": chat})
	wantListed("after Ada writes", chat)
}

func TestOnlyWritingTakesAChatWithAnAgentOutOfTheArchive(t *testing.T) {
	t.Parallel()
	for name, write := range map[string]func(w *world, by auth.Principal, chat string){
		"a question": func(w *world, by auth.Principal, chat string) {
			w.endNext(w.t)
			w.start(by, map[string]any{"prompt": "And now?", "chat_id": chat})
		},
		"a queued question": func(w *world, by auth.Principal, chat string) {
			w.want(by, http.MethodPut, "/chats/"+chat+"/queued-turn", map[string]any{"prompt": "And now?"}, http.StatusOK)
		},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			w := newWorld(t)
			ada, root := w.user("Ada", auth.RoleEditor), w.superuser("Root")
			agent := w.customAgent(ada, "Watcher")
			w.svc.RespondersWith(&pickRules{})
			subject := map[string]any{"subject": map[string]any{"kind": "agent", "id": agent}}
			chat := w.want(ada, http.MethodPost, "/chats", subject, http.StatusCreated)["id"].(string)
			first := w.start(ada, map[string]any{"prompt": "What moved?", "chat_id": chat})["id"].(string)
			w.want(ada, http.MethodPut, "/chats/"+chat+"/state", map[string]any{"archived": true}, http.StatusOK)
			wantArchived := func(when string, archived bool) {
				t.Helper()
				for path, in := range map[string]bool{"/chats": !archived, "/chats?archived=true": archived} {
					if got := chatIDs(w.want(ada, http.MethodGet, path, nil, http.StatusOK)); slices.Contains(got, chat) != in {
						t.Errorf("%s, GET %s lists %v, want the chat in it: %v", when, path, got, in)
					}
				}
				if got := w.row(first).ArchivedAt.Valid; got != archived {
					t.Errorf("%s, the first question is archived = %v, want %v", when, got, archived)
				}
			}

			if again := w.want(ada, http.MethodPost, "/chats", subject, http.StatusOK)["id"]; again != chat {
				t.Fatalf("opening the archived chat made %v, want %s", again, chat)
			}
			w.want(ada, http.MethodGet, "/chats/"+chat, nil, http.StatusOK)
			w.want(root, http.MethodGet, "/chats/"+chat, nil, http.StatusNotFound)
			wantArchived("after opening it", true)

			write(w, ada, chat)
			wantArchived("after "+name, false)
			for _, turn := range w.want(ada, http.MethodGet, "/chats/"+chat, nil, http.StatusOK)["turns"].([]any) {
				if got := w.row(turn.(map[string]any)["id"].(string)).Input.AgentID.String(); got != agent {
					t.Errorf("a turn is asked of %s, want the chat's agent %s", got, agent)
				}
			}
		})
	}
}

func TestTwoRequestsAtOnceOpenOneChatWithAnAgent(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	ada := w.user("Ada", auth.RoleEditor)
	in := OpenChatInput{Subject: ChatSubject{Kind: ChatSubjectAgent, ID: mustUUID(t, w.customAgent(ada, "Watcher"))}}
	const requests = 8
	type opened struct {
		chat    Chat
		created bool
		err     error
	}
	results := make(chan opened, requests)
	for range requests {
		go func() {
			chat, created, err := w.svc.OpenChat(t.Context(), ada, in)
			results <- opened{chat, created, err}
		}()
	}
	chats, created := map[pgtype.UUID]bool{}, 0
	for range requests {
		got := <-results
		if got.err != nil {
			t.Fatal(got.err)
		}
		chats[got.chat.ID] = true
		if got.created {
			created++
		}
	}
	if len(chats) != 1 || created != 1 {
		t.Errorf("%d requests at once opened chats %v and created %d, want one", requests, chats, created)
	}
}

func TestATurnStartedInAChatWithAnAgentIsAskedOfThatAgent(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	ada := w.user("Ada", auth.RoleEditor)
	agent, other := w.customAgent(ada, "Watcher"), w.customAgent(ada, "Other")
	chat := w.want(ada, http.MethodPost, "/chats", map[string]any{"subject": map[string]any{"kind": "agent", "id": agent}}, http.StatusCreated)["id"].(string)
	w.svc.RespondersWith(&pickRules{})

	run := w.start(ada, map[string]any{"prompt": "What moved?", "chat_id": chat})["id"].(string)
	if got := w.row(run).Input.AgentID.String(); got != agent {
		t.Errorf("the turn is asked of %s, want the chat's agent %s", got, agent)
	}
	refused := w.want(ada, http.MethodPost, "/runs", map[string]any{"prompt": "And now?", "chat_id": chat, "agent": map[string]any{"kind": "custom", "id": other}}, http.StatusUnprocessableEntity)
	if refused["code"] != "responder_not_allowed" {
		t.Errorf("another agent picked in the chat = %v", refused)
	}

	w.want(ada, http.MethodPut, "/chats/"+chat+"/queued-turn", map[string]any{"prompt": "And payments?"}, http.StatusOK)
	w.endNext(t)
	if n, err := w.svc.StartDueQueuedTurns(t.Context()); err != nil || n != 1 {
		t.Fatalf("started %d queued turns, %v", n, err)
	}
	if got := w.claim(builtin).Row; got.Input.Prompt != "And payments?" || got.Input.AgentID.String() != agent {
		t.Errorf("the queued turn %q is asked of %s, want the chat's agent %s", got.Input.Prompt, got.Input.AgentID, agent)
	}

	w.svc.RespondersWith(&pickRules{refuse: &AgentRefusal{Code: "stopped", Message: "Watcher is paused"}})
	w.want(ada, http.MethodPut, "/chats/"+chat+"/queued-turn", map[string]any{"prompt": "And carts?"}, http.StatusOK)
	if err := w.exec(`UPDATE runs SET state = 'failed', failure_code = 'internal', finished_at = now() WHERE conversation_id = $1 AND state = 'running'`, chat); err != nil {
		t.Fatal(err)
	}
	if n, err := w.svc.StartDueQueuedTurns(t.Context()); err != nil || n != 1 {
		t.Fatalf("started %d queued turns, %v", n, err)
	}
	turns := w.want(ada, http.MethodGet, "/chats/"+chat, nil, http.StatusOK)["turns"].([]any)
	if last := turns[len(turns)-1].(map[string]any); last["error"] != "the queued question could not start: Watcher is paused" {
		t.Errorf("a queued turn its agent refuses ends as %v", last)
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

func TestOnlyChatsStartedAtHomeAreListedWithTheHomeFilter(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	ada := w.user("Ada", auth.RoleEditor)
	dashboard := w.dashboard("Checkout", pgtype.UUID{})
	open := func(subject map[string]any) string {
		return w.want(ada, http.MethodPost, "/chats", map[string]any{"subject": subject}, http.StatusCreated)["id"].(string)
	}
	home, built := open(map[string]any{"kind": "home"}), open(map[string]any{"kind": "home"})
	onDashboard := open(map[string]any{"kind": "dashboard", "id": dashboard.String()})
	ofPurged := open(map[string]any{"kind": "dashboard", "id": dashboard.String()})
	if _, err := w.d.SQLDB(t).ExecContext(t.Context(), `UPDATE conversations SET dashboard_id = NULL WHERE id = $1`, ofPurged); err != nil {
		t.Fatal(err)
	}
	discussion := w.sharedChat(dashboard, ada)
	for _, id := range []string{built, onDashboard, ofPurged} {
		chat := mustUUID(t, id)
		if err := w.svc.db.InTx(t.Context(), func(q *dbsqlc.Queries) error {
			return q.SetChatSubjectDashboard(t.Context(), dbsqlc.SetChatSubjectDashboardParams{ID: chat, DashboardID: dashboard})
		}); err != nil {
			t.Fatal(err)
		}
	}
	for query, want := range map[string][]string{
		"":                       {home, built, onDashboard, ofPurged, discussion},
		"?started_at_home=false": {home, built, onDashboard, ofPurged, discussion},
		"?started_at_home=true":  {home, built},
	} {
		list := w.want(ada, http.MethodGet, "/chats"+query, nil, http.StatusOK)
		var got []string
		for _, chat := range list["chats"].([]any) {
			got = append(got, chat.(map[string]any)["id"].(string))
		}
		slices.Sort(got)
		slices.Sort(want)
		if !slices.Equal(got, want) || list["total_count"] != float64(len(want)) {
			t.Errorf("chats%s lists %v of %v, want %v", query, got, list["total_count"], want)
		}
	}
	w.want(ada, http.MethodGet, "/chats?started_at_home=yes", nil, http.StatusBadRequest)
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
