package revisions

import (
	"net/http"
	"testing"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/observebase/observebase/internal/auth"
)

func (w *world) sharedChatOf(dash pgtype.UUID) pgtype.UUID {
	w.t.Helper()
	var chat pgtype.UUID
	err := w.d.SQLDB(w.t).QueryRowContext(w.t.Context(), `SELECT id FROM conversations WHERE dashboard_id = $1 AND visibility = 'shared'`, dash).Scan(&chat)
	if err != nil {
		w.t.Fatal(err)
	}
	return chat
}

func (w *world) inThread(dash, root pgtype.UUID, by auth.Principal) Run {
	w.t.Helper()
	run, err := w.svc.submitFollowUp(w.t.Context(), EnqueueParams{DashboardID: dash, ThreadMessageID: root, Prompt: "Add a panel", BaseVersion: 1, By: by, Trigger: "mention"}, nil)
	if err != nil {
		w.t.Fatal(err)
	}
	w.d.Exec(w.t, `UPDATE runs SET conversation_id = $1, thread_id = $2 WHERE id = $3`, w.sharedChatOf(dash), root, run.ID)
	return run
}

func (w *world) resolve(root pgtype.UUID, by auth.Principal) {
	w.t.Helper()
	w.d.Exec(w.t, `UPDATE messages SET resolved_at = now(), resolved_by_kind = 'user', resolved_by_id = $2, resolved_by_name = $3 WHERE id = $1`, root, mustUUID(w.t, by.ID), by.Name)
}

func (w *world) author(chat pgtype.UUID, kind string, id uuid.UUID, name string) pgtype.UUID {
	w.t.Helper()
	var message pgtype.UUID
	err := w.d.SQLDB(w.t).QueryRowContext(w.t.Context(), `INSERT INTO messages (workspace_id, conversation_id, author_kind, author_id, author_name, body)
		VALUES ('00000000-0000-0000-0000-000000000001', $1, $2, $3, $4, 'hello') RETURNING id`, chat, kind, id, name).Scan(&message)
	if err != nil {
		w.t.Fatal(err)
	}
	return message
}

func (w *world) reply(chat, root pgtype.UUID, by auth.Principal) {
	w.t.Helper()
	w.d.Exec(w.t, `INSERT INTO messages (workspace_id, conversation_id, thread_id, author_kind, author_id, author_name, body)
		VALUES ('00000000-0000-0000-0000-000000000001', $1, $2, 'user', $3, $4, 'reply')`, chat, root, mustUUID(w.t, by.ID), by.Name)
}

func (w *world) sharedChats(p auth.Principal, query string) []map[string]any {
	w.t.Helper()
	raw := w.want(p, http.MethodGet, "/chats?visibility=shared"+query, nil, http.StatusOK)["chats"].([]any)
	out := make([]map[string]any, len(raw))
	for i, c := range raw {
		out[i] = c.(map[string]any)
	}
	return out
}

func threadsOf(t *testing.T, chat map[string]any) map[string]any {
	t.Helper()
	return chat["threads"].(map[string]any)
}

func TestAChatListCountsItsThreadsByState(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	ada := w.user("Ada", auth.RoleCommenter)
	checkout, payments := w.dashboard("Checkout", pgtype.UUID{}), w.dashboard("Payments", pgtype.UUID{})

	w.threadMessage(checkout, ada)
	resolved, finished, queued := w.threadMessage(checkout, ada), w.threadMessage(checkout, ada), w.threadMessage(checkout, ada)
	w.resolve(resolved, ada)
	done := w.inThread(checkout, finished, ada)
	w.d.Exec(t, `UPDATE runs SET state = 'succeeded', finished_at = now() WHERE id = $1`, done.ID)
	w.inThread(checkout, queued, ada)

	running := w.threadMessage(payments, ada)
	started := w.inThread(payments, running, ada)
	w.d.Exec(t, `UPDATE runs SET state = 'running', started_at = clock_timestamp(), session = '{"attempt": 1, "live": {"cost_usd": 3}}', attempt = 1 WHERE id = $1`, started.ID)

	byDashboard := map[string]map[string]any{}
	for _, chat := range w.sharedChats(ada, "") {
		byDashboard[chat["dashboard_title"].(string)] = chat
	}
	want := map[string]map[string]any{
		"Checkout": {"total": 4.0, "running": 1.0, "open": 3.0, "resolved": 1.0},
		"Payments": {"total": 1.0, "running": 1.0, "open": 1.0, "resolved": 0.0},
	}
	if len(byDashboard) != len(want) {
		t.Fatalf("listed %d shared chats: %v", len(byDashboard), byDashboard)
	}
	for title, counts := range want {
		got := threadsOf(t, byDashboard[title])
		for key, n := range counts {
			if got[key] != n {
				t.Errorf("%s threads.%s = %v, want %v (%v)", title, key, got[key], n, got)
			}
		}
	}
}

func TestAPrivateChatCountsOnlyTheTurnsThatBecameThreads(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	ada := w.user("Ada", auth.RoleEditor)
	opened := w.want(ada, http.MethodPost, "/chats", map[string]any{"subject": map[string]any{"kind": "home"}}, http.StatusCreated)
	if got := threadsOf(t, opened); got["total"] != 0.0 || got["running"] != 0.0 || got["open"] != 0.0 || got["resolved"] != 0.0 {
		t.Errorf("an empty chat counts %v", got)
	}
	if got, ok := opened["participants"].([]any); !ok || len(got) != 0 {
		t.Errorf("an empty chat lists participants %v", opened["participants"])
	}

	started := w.start(ada, map[string]any{"prompt": "Why is checkout slow?"})
	chat := started["chat_id"].(string)
	chatID, me := mustUUID(t, chat), uuid.MustParse(ada.ID)
	counts := func() map[string]any {
		t.Helper()
		return threadsOf(t, w.want(ada, http.MethodGet, "/chats/"+chat, nil, http.StatusOK)["chat"].(map[string]any))
	}
	if got := counts(); got["total"] != 0.0 || got["running"] != 0.0 {
		t.Errorf("a turn answered inline is no thread, got %v", got)
	}

	w.author(chatID, "user", me, "Ada")
	if got := counts(); got["total"] != 0.0 {
		t.Errorf("a message with no reply and no run is no thread, got %v", got)
	}
	empty := w.author(chatID, "agent", me, "Observer")
	w.d.Exec(t, `UPDATE messages SET kind = 'run', refs = '{"thread_title": "Cart checks"}' WHERE id = $1`, empty)
	if got := counts(); got["total"] != 1.0 || got["open"] != 1.0 {
		t.Errorf("an empty thread counts %v", got)
	}
	w.d.Exec(t, `DELETE FROM messages WHERE id = $1`, empty)
	root := w.author(chatID, "user", me, "Ada")
	w.reply(chatID, root, ada)
	w.d.Exec(t, `UPDATE runs SET state = 'succeeded', finished_at = now() WHERE id = $1`, mustUUID(t, started["id"].(string)))
	for name, shown := range map[string]map[string]any{
		"list":   w.want(ada, http.MethodGet, "/chats", nil, http.StatusOK)["chats"].([]any)[0].(map[string]any),
		"detail": w.want(ada, http.MethodGet, "/chats/"+chat, nil, http.StatusOK)["chat"].(map[string]any),
	} {
		got := threadsOf(t, shown)
		if got["total"] != 1.0 || got["open"] != 1.0 || got["resolved"] != 0.0 || got["running"] != 0.0 {
			t.Errorf("%s: only the turn with a reply is a thread, got %v", name, got)
		}
	}
}

func TestAChatListsUpToFiveDistinctAuthorsEarliestFirst(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	ada := w.user("Ada", auth.RoleCommenter)
	dash := w.dashboard("Checkout", pgtype.UUID{})
	root := w.threadMessage(dash, ada)
	chat := w.sharedChatOf(dash)
	run := w.inThread(dash, root, ada)

	helper := uuid.New()
	w.author(chat, "agent", helper, "Helper")
	w.author(chat, "user", uuid.New(), "Bea")
	w.author(chat, "user", uuid.New(), "Cy")
	w.d.Exec(t, `INSERT INTO messages (workspace_id, conversation_id, kind, run_id, author_kind, author_id, author_name, body)
		VALUES ('00000000-0000-0000-0000-000000000001', $1, 'run', $2, 'user', $3, 'Ada', 'done')`, chat, run.ID, mustUUID(t, ada.ID))
	w.author(chat, "user", uuid.New(), "Dee")
	w.author(chat, "user", uuid.MustParse(ada.ID), "Ada Lovelace")
	w.d.Exec(t, `INSERT INTO messages (workspace_id, conversation_id, author_kind, author_id, author_name, body, state)
		VALUES ('00000000-0000-0000-0000-000000000001', $1, 'user', $2, 'Queued', 'later', 'queued')`, chat, uuid.New())

	listed := w.sharedChats(ada, "")
	if len(listed) != 1 {
		t.Fatalf("listed %v", listed)
	}
	participants := listed[0]["participants"].([]any)
	if len(participants) != maxChatParticipants {
		t.Fatalf("participants = %v", participants)
	}
	var names []string
	for _, p := range participants {
		names = append(names, p.(map[string]any)["name"].(string))
	}
	if names[0] != "Ada Lovelace" || names[1] != "Helper" || names[2] != "Bea" || names[3] != "Cy" || names[4] != "Observer" {
		t.Errorf("order and last-written name = %v", names)
	}
	user, unknown, observer := participants[0].(map[string]any), participants[1].(map[string]any), participants[4].(map[string]any)
	if user["kind"] != "user" || user["id"] != ada.ID || user["agent_kind"] != nil || user["client"] != nil {
		t.Errorf("a user = %v", user)
	}
	if unknown["kind"] != "agent" || unknown["id"] != helper.String() || unknown["agent_kind"] != nil {
		t.Errorf("an agent with no row = %v", unknown)
	}
	if observer["kind"] != "agent" || observer["agent_kind"] != "builtin" {
		t.Errorf("what a run wrote counts for its agent = %v", observer)
	}
}

func TestAChatListFiltersByWhatTheChatIsAbout(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	ada := w.user("Ada", auth.RoleCommenter)
	checkout, payments := w.dashboard("Checkout", pgtype.UUID{}), w.dashboard("Payments", pgtype.UUID{})
	w.threadMessage(checkout, ada)
	w.threadMessage(payments, ada)
	w.start(ada, map[string]any{"prompt": "Why is checkout slow?"})

	count := func(query string) int {
		return len(w.want(ada, http.MethodGet, "/chats"+query, nil, http.StatusOK)["chats"].([]any))
	}
	checkoutID, paymentsID := uuid.UUID(checkout.Bytes).String(), uuid.UUID(payments.Bytes).String()
	cases := map[string]int{
		"?visibility=shared":                                 2,
		"?visibility=shared&subject=dashboard":               2,
		"?visibility=shared&subject=dashboard:" + checkoutID: 1,
		"?visibility=shared&subject=dashboard:" + paymentsID: 1,
		"?visibility=shared&subject=observation":             0,
		"?subject=home":                                      1,
	}
	for query, want := range cases {
		if got := count(query); got != want {
			t.Errorf("GET /chats%s listed %d, want %d", query, got, want)
		}
	}
}

func TestADashboardsSharedChatKeepsTheDashboardsTitleAfterAnAsk(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	ada := w.user("Ada", auth.RoleCommenter)
	checkout := w.dashboard("Checkout", pgtype.UUID{})
	w.inThread(checkout, w.threadMessage(checkout, ada), ada)

	chats := w.sharedChats(ada, "")
	if len(chats) != 1 {
		t.Fatalf("listed %d shared chats, want 1", len(chats))
	}
	if got := chats[0]["title"]; got != "Checkout" {
		t.Errorf("the shared chat is titled %q, want the dashboard's title", got)
	}
}

func (w *world) messageAs(chat pgtype.UUID, thread any, kind, state string, by auth.Principal) pgtype.UUID {
	w.t.Helper()
	var message pgtype.UUID
	err := w.d.SQLDB(w.t).QueryRowContext(w.t.Context(), `INSERT INTO messages (workspace_id, conversation_id, thread_id, kind, state, author_kind, author_id, author_name, body)
		VALUES ('00000000-0000-0000-0000-000000000001', $1, $2, $3, $4, 'user', $5, $6, 'text') RETURNING id`, chat, thread, kind, state, mustUUID(w.t, by.ID), by.Name).Scan(&message)
	if err != nil {
		w.t.Fatal(err)
	}
	return message
}

func TestOnlyAReadableReplyMakesATurnAThread(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	ada := w.user("Ada", auth.RoleEditor)
	chat := w.start(ada, map[string]any{"prompt": "Why is checkout slow?"})["chat_id"].(string)
	chatID := mustUUID(t, chat)
	w.d.Exec(t, `UPDATE runs SET state = 'succeeded', finished_at = now() WHERE conversation_id = $1`, chatID)
	counts := func() map[string]any {
		t.Helper()
		return threadsOf(t, w.want(ada, http.MethodGet, "/chats/"+chat, nil, http.StatusOK)["chat"].(map[string]any))
	}
	before := counts()["total"]

	queued := w.messageAs(chatID, nil, "message", "sent", ada)
	w.messageAs(chatID, queued, "message", "queued", ada)
	waking := w.messageAs(chatID, nil, "message", "sent", ada)
	w.messageAs(chatID, waking, "wake", "sent", ada)
	system := w.messageAs(chatID, nil, "message", "sent", ada)
	w.messageAs(chatID, system, "system", "sent", ada)
	if got := counts()["total"]; got != before {
		t.Errorf("a queued, wake or system reply opened a thread: %v -> %v", before, got)
	}

	replied := w.messageAs(chatID, nil, "run", "sent", ada)
	if got := counts()["total"]; got != before {
		t.Errorf("a top-level run message alone opened a thread: %v -> %v", before, got)
	}
	w.messageAs(chatID, replied, "run", "sent", ada)
	if got := counts()["total"]; got != before.(float64)+1 {
		t.Errorf("a top-level run message with a run reply is a thread: %v -> %v", before, got)
	}
}

func TestAUserWhoCannotReadTheSubjectNeitherListsTheChatNorLearnsItsThreads(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	ada, root := w.user("Ada", auth.RoleEditor), w.superuser("Root")
	var secret pgtype.UUID
	if err := w.d.SQLDB(t).QueryRowContext(t.Context(), `INSERT INTO folders (workspace_id, title, admins_only) VALUES ('00000000-0000-0000-0000-000000000001', 'Secret', true) RETURNING id`).Scan(&secret); err != nil {
		t.Fatal(err)
	}
	hidden, shown := w.dashboard("Audit", secret), w.dashboard("Checkout", pgtype.UUID{})
	w.threadMessage(hidden, ada)
	w.threadMessage(shown, ada)
	w.threadMessage(hidden, root)

	adaSees := w.sharedChats(ada, "")
	if len(adaSees) != 1 || adaSees[0]["dashboard_title"] != "Checkout" {
		t.Fatalf("a user without access lists %v", adaSees)
	}
	if got := threadsOf(t, adaSees[0])["total"]; got != 1.0 {
		t.Errorf("visible chat threads = %v", got)
	}
	rootSees := w.sharedChats(root, "")
	if len(rootSees) != 1 || rootSees[0]["dashboard_title"] != "Audit" {
		t.Fatalf("an Admin who took part lists %v", rootSees)
	}
	if got := threadsOf(t, rootSees[0])["total"]; got != 2.0 {
		t.Errorf("the Admin's view of the hidden chat counts %v threads, want both users'", got)
	}
}

func TestParticipantsComeFromTheMostRecentTwoHundredMessages(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	ada := w.user("Ada", auth.RoleCommenter)
	dash := w.dashboard("Checkout", pgtype.UUID{})
	w.threadMessage(dash, ada)
	chat := w.sharedChatOf(dash)
	w.d.Exec(t, `INSERT INTO messages (workspace_id, conversation_id, author_kind, author_id, author_name, body)
		SELECT '00000000-0000-0000-0000-000000000001', $1, 'user', $2, 'Zed', 'noise' FROM generate_series(1, $3::int)`, chat, uuid.New(), chatParticipantWindow)

	listed := w.sharedChats(ada, "")
	if len(listed) != 1 {
		t.Fatalf("listed %v", listed)
	}
	participants := listed[0]["participants"].([]any)
	if len(participants) != 1 || participants[0].(map[string]any)["name"] != "Zed" {
		t.Errorf("participants = %v, want only the author of the latest window", participants)
	}
}
