package conversations_test

import (
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"slices"
	"testing"

	"github.com/jackc/pgx/v5/pgtype"

	"github.com/observebase/observebase/internal/auth"
	"github.com/observebase/observebase/internal/conversations"
	"github.com/observebase/observebase/internal/revisions"
)

type reactionsOut struct {
	MessageID string        `json:"message_id"`
	Reactions []reactionOut `json:"reactions"`
}

func (w *world) react(t *testing.T, as, method, message, emoji string) *reactionsOut {
	t.Helper()
	rec := w.api.do(t, as, method, "/api/v1/messages/"+message+"/reactions/"+url.PathEscape(emoji), "")
	if rec.Code != http.StatusOK {
		t.Fatalf("%s %s %s = %d %s", as, method, emoji, rec.Code, rec.Body)
	}
	got := decode[reactionsOut](t, rec)
	return &got
}

func summary(list []reactionOut) string {
	out := ""
	for _, r := range list {
		mine := ""
		if r.Mine {
			mine = "*"
		}
		names := ""
		for _, a := range r.Actors {
			names += " " + a.Kind + ":" + a.Name
		}
		out += fmt.Sprintf("[%s %d%s%s]", r.Emoji, r.Count, mine, names)
	}
	return out
}

func TestAReactionIsAToggleEachReaderSeesWithTheirOwnMarked(t *testing.T) {
	t.Parallel()
	w := newWorld(t, false)
	ed := w.user(t, "ed", auth.RoleEditor)
	w.user(t, "co", auth.RoleCommenter)
	w.user(t, "vi", auth.RoleViewer)
	w.key(t, "bot", auth.RoleViewer)
	board := w.dashboard(t, ed, w.general, "Checkout")
	th := w.open(t, "ed", `{"target":"dashboard:`+board.String()+`","body":"Look"}`)
	root := th.Message.ID

	if got := summary(w.react(t, "co", "PUT", root, "👀").Reactions); got != "[👀 1* user:co]" {
		t.Errorf("first = %s", got)
	}
	if got := summary(w.react(t, "co", "PUT", root, "👀").Reactions); got != "[👀 1* user:co]" {
		t.Errorf("again = %s", got)
	}
	if got := summary(w.react(t, "vi", "PUT", root, "👀").Reactions); got != "[👀 2* user:co user:vi]" {
		t.Errorf("a viewer = %s", got)
	}
	if got := summary(w.react(t, "bot", "PUT", root, "✅").Reactions); got != "[👀 2 user:co user:vi][✅ 1* agent:bot]" {
		t.Errorf("a key = %s", got)
	}
	if got := summary(w.list(t, "ed", "target=dashboard:"+board.String()).Messages[0].Reactions); got != "[👀 2 user:co user:vi][✅ 1 agent:bot]" {
		t.Errorf("listed for ed = %s", got)
	}
	if got := summary(w.list(t, "co", "target=dashboard:"+board.String()).Messages[0].Reactions); got != "[👀 2* user:co user:vi][✅ 1 agent:bot]" {
		t.Errorf("listed for co = %s", got)
	}
	if got := summary(w.list(t, "bot", "target=dashboard:"+board.String()).Messages[0].Reactions); got != "[👀 2 user:co user:vi][✅ 1* agent:bot]" {
		t.Errorf("listed for the key = %s", got)
	}
	if got := summary(w.react(t, "co", "DELETE", root, "👀").Reactions); got != "[👀 1 user:vi][✅ 1 agent:bot]" {
		t.Errorf("removed = %s", got)
	}
	if got := summary(w.react(t, "co", "DELETE", root, "👀").Reactions); got != "[👀 1 user:vi][✅ 1 agent:bot]" {
		t.Errorf("removed twice = %s", got)
	}
	if n := w.count(t, `SELECT count(*) FROM agents WHERE service_account_id IS NOT NULL`); n != 1 {
		t.Errorf("agents for the key = %d", n)
	}
	if n := w.count(t, `SELECT count(*) FROM audit_events WHERE action LIKE '%react%'`); n != 0 {
		t.Errorf("reactions audited %d times", n)
	}
	reply := w.reply(t, "co", th.Thread.ID, `{"body":"On it"}`)
	if len(reply.Message.Reactions) != 0 || reply.Message.Reactions == nil {
		t.Errorf("a new reply's reactions = %#v", reply.Message.Reactions)
	}
	if got := summary(w.react(t, "ed", "PUT", reply.Message.ID, "👍").Reactions); got != "[👍 1* user:ed]" {
		t.Errorf("a reply = %s", got)
	}
	edited := w.api.do(t, "ed", "PATCH", "/api/v1/messages/"+root, `{"body":"Look here"}`)
	if got := summary(decode[opened](t, edited).Message.Reactions); got != "[👀 1 user:vi][✅ 1 agent:bot]" {
		t.Errorf("edited message's reactions = %s", got)
	}
}

func TestAReactionIsOneEmojiAndAMessageHoldsTwentyAtMost(t *testing.T) {
	t.Parallel()
	w := newWorld(t, false)
	ed := w.user(t, "ed", auth.RoleEditor)
	w.user(t, "co", auth.RoleCommenter)
	board := w.dashboard(t, ed, w.general, "Checkout")
	root := w.open(t, "ed", `{"target":"dashboard:`+board.String()+`","body":"Look"}`).Message.ID

	for _, bad := range []string{"x", "👀👀", "👀 ", "1", ":eyes:", "🇺", "👀x", "😀‍😀‍😀‍😀‍😀", "🄰", "🜁", "\U0001FC00"} {
		wantError(t, w.api.do(t, "co", "PUT", "/api/v1/messages/"+root+"/reactions/"+url.PathEscape(bad), ""), http.StatusUnprocessableEntity, "invalid_emoji", "")
	}
	for _, good := range []string{"👍🏽", "❤️", "🇮🇳", "1️⃣", "👩‍💻", "🏳️‍🌈", "🏴󠁧󠁢󠁳󠁣󠁴󠁿"} {
		w.react(t, "co", "PUT", root, good)
	}
	for written, stored := range map[string]string{"❤": "❤️", "1⃣": "1️⃣", "☝🏻": "☝🏻", "✅️": "✅", "🧑🏻‍❤‍💋‍🧑🏼": "🧑🏻‍❤️‍💋‍🧑🏼"} {
		got := w.react(t, "ed", "PUT", root, written).Reactions
		i := slices.IndexFunc(got, func(r reactionOut) bool { return r.Emoji == stored })
		if i < 0 || !got[i].Mine {
			t.Errorf("%q is stored as %q: %s", written, stored, summary(got))
		}
	}
	emojis := []string{"😀", "😃", "😄", "😁", "😆", "😅", "😂", "🤣", "😊", "😇"}
	for _, e := range emojis {
		w.react(t, "co", "PUT", root, e)
	}
	wantError(t, w.api.do(t, "ed", "PUT", "/api/v1/messages/"+root+"/reactions/"+url.PathEscape("🎉"), ""), http.StatusUnprocessableEntity, "too_many_reactions", "")
	joined := w.react(t, "ed", "PUT", root, "😀").Reactions
	if got := joined[slices.IndexFunc(joined, func(r reactionOut) bool { return r.Emoji == "😀" })]; got.Count != 2 || !got.Mine {
		t.Errorf("joining a used emoji = %+v", got)
	}
}

func TestOnlyReadersReactAndAReactionOnADashboardThreadIsLive(t *testing.T) {
	t.Parallel()
	w := newWorld(t, false)
	ad := w.user(t, "ad", auth.RoleAdmin, "payments")
	w.user(t, "out", auth.RoleEditor)
	folder := w.restricted(t, "Payments", "payments")
	board := w.dashboard(t, ad, folder, "Ledger")
	root := w.open(t, "ad", `{"target":"dashboard:`+board.String()+`","body":"Look"}`).Message.ID

	wantError(t, w.api.do(t, "out", "PUT", "/api/v1/messages/"+root+"/reactions/"+url.PathEscape("👀"), ""), http.StatusNotFound, "not_found", "")
	wantError(t, w.api.do(t, "ad", "PUT", "/api/v1/messages/00000000-0000-0000-0000-000000000001/reactions/"+url.PathEscape("👀"), ""), http.StatusNotFound, "not_found", "")
	w.react(t, "ad", "PUT", root, "👀")
	if n := w.count(t, `SELECT count(*) FROM message_reactions`); n != 1 {
		t.Errorf("reactions = %d", n)
	}
}

func TestOnlyTheOwnerAndAnAdminReactInAnOpenChat(t *testing.T) {
	t.Parallel()
	w := newWorld(t, false)
	ed := w.user(t, "ed", auth.RoleEditor)
	co := w.user(t, "co", auth.RoleEditor)
	ad := w.superuser(t, "ad")
	turn := w.chatAsk(t, ed, nil, nil)

	got, err := w.svc.React(ctxAs(t, ed), ed, conversations.Reactor{}, turn, "👀")
	if err != nil || summary(outOf(got.Reactions)) != "[👀 1* user:ed]" {
		t.Fatalf("owner = %s %v", summary(outOf(got.Reactions)), err)
	}
	if _, err := w.svc.React(ctxAs(t, co), co, conversations.Reactor{}, turn, "👀"); !errors.Is(err, conversations.ErrNotFound) {
		t.Errorf("another editor = %v", err)
	}
	if got, err := w.svc.React(ctxAs(t, ad), ad, conversations.Reactor{}, turn, "👀"); err != nil || summary(outOf(got.Reactions)) != "[👀 2* user:ed user:ad]" {
		t.Errorf("admin = %s %v", summary(outOf(got.Reactions)), err)
	}
	if _, err := w.svc.Unreact(ctxAs(t, ad), ad, conversations.Reactor{}, turn, "👀"); err != nil {
		t.Fatal(err)
	}
	if got, err := w.svc.Unreact(ctxAs(t, ed), ed, conversations.Reactor{}, turn, "👀"); err != nil || got.Reactions == nil || len(got.Reactions) != 0 {
		t.Errorf("the last one taken back = %#v %v", got, err)
	}
	w.exec(t, `INSERT INTO user_bookmarks (workspace_id, user_id, kind, conversation_id) SELECT '00000000-0000-0000-0000-000000000001', owner_id, 'archive', id FROM conversations WHERE id = (SELECT conversation_id FROM messages WHERE id = $1)`, turn)
	if _, err := w.svc.React(ctxAs(t, ed), ed, conversations.Reactor{}, turn, "👀"); !errors.Is(err, conversations.ErrNotFound) {
		t.Errorf("archived = %v", err)
	}
}

func TestAConnectedAgentReactsAsItselfOnAnObservationsDiscussion(t *testing.T) {
	t.Parallel()
	w := newWorld(t, false)
	ed := w.user(t, "ed", auth.RoleEditor)
	obs := w.observation(t, ed, w.general, "Cold cache")
	root := id(t, w.open(t, "ed", `{"target":"observation:`+obs.String()+`","body":"Look"}`).Message.ID)
	as := conversations.Reactor{Agent: revisions.Assignee{Kind: revisions.AssignMCP, ID: w.grant(t, ed, "claude-code")}}

	got, err := w.svc.React(ctxAs(t, ed), ed, as, root, "👀")
	if err != nil || len(got.Reactions) != 1 || got.Reactions[0].Actors[0].Kind != conversations.ReactorAgent || got.Reactions[0].Actors[0].Name != "claude-code" || !got.Reactions[0].Mine {
		t.Fatalf("react = %+v %v", got, err)
	}
	if n := w.count(t, `SELECT count(*) FROM message_reactions WHERE actor_kind = 'user'`); n != 0 {
		t.Errorf("the agent reacted as its user %d times", n)
	}
}

func outOf(list []conversations.Reaction) []reactionOut {
	out := make([]reactionOut, 0, len(list))
	for _, r := range list {
		o := reactionOut{Emoji: r.Emoji, Count: r.Count, Mine: r.Mine}
		for _, a := range r.Actors {
			o.Actors = append(o.Actors, struct {
				Kind string `json:"kind"`
				ID   string `json:"id"`
				Name string `json:"name"`
			}{a.Kind, a.ID, a.Name})
		}
		out = append(out, o)
	}
	return out
}

func TestARunReactsAsItsAgentOnlyInItsOwnConversation(t *testing.T) {
	t.Parallel()
	w := newWorld(t, false)
	ed := w.user(t, "ed", auth.RoleEditor)
	turn := w.chatAsk(t, ed, nil, nil)
	in := conversations.Reactor{RunID: turn}

	got, err := w.svc.React(ctxAs(t, ed), ed, in, pgtype.UUID{}, "👀")
	if err != nil || got.MessageID != turn || len(got.Reactions) != 1 || got.Reactions[0].Actors[0].Kind != conversations.ReactorAgent || !got.Reactions[0].Mine {
		t.Fatalf("react to the asking message = %+v %v", got, err)
	}
	if got, err := w.svc.Unreact(ctxAs(t, ed), ed, in, turn, "👀"); err != nil || len(got.Reactions) != 0 {
		t.Errorf("unreact = %+v %v", got, err)
	}

	obs := w.observation(t, ed, w.general, "Cold cache")
	root := id(t, w.open(t, "ed", `{"target":"observation:`+obs.String()+`","body":"Look"}`).Message.ID)
	if _, err := w.svc.React(ctxAs(t, ed), ed, in, root, "👀"); !isCode(err, conversations.CodeOutsideRun) {
		t.Errorf("another conversation = %v", err)
	}
	loose := w.uuid(t, `INSERT INTO runs (workspace_id, kind, intent, input, requested_by_kind, requested_by_id, requested_by_name, origin)
		VALUES ('00000000-0000-0000-0000-000000000001', 'ask', 'ask', '{"prompt":"why"}', 'user', $1, 'ed', 'user') RETURNING id`, ed.ID)
	if _, err := w.svc.React(ctxAs(t, ed), ed, conversations.Reactor{RunID: loose}, turn, "👀"); !isCode(err, conversations.CodeOutsideRun) {
		t.Errorf("a run with no conversation = %v", err)
	}
	if _, err := w.svc.React(ctxAs(t, ed), ed, conversations.Reactor{RunID: loose}, pgtype.UUID{}, "👀"); !errors.Is(err, conversations.ErrNotFound) {
		t.Errorf("a run that asked in no message = %v", err)
	}
	if _, err := w.svc.React(ctxAs(t, ed), ed, conversations.Reactor{}, pgtype.UUID{}, "👀"); !errors.Is(err, conversations.ErrNotFound) {
		t.Errorf("no message and no run = %v", err)
	}
	if _, err := w.svc.React(ctxAs(t, ed), ed, conversations.Reactor{RunID: obs}, turn, "👀"); !errors.Is(err, conversations.ErrNotFound) {
		t.Errorf("an unknown run = %v", err)
	}
}

func TestAServiceAccountKeyReactsAsItsAgent(t *testing.T) {
	t.Parallel()
	w := newWorld(t, false)
	ed := w.user(t, "ed", auth.RoleEditor)
	bot := w.key(t, "runner", auth.RoleEditor)
	obs := w.observation(t, ed, w.general, "Cold cache")
	root := id(t, w.open(t, "ed", `{"target":"observation:`+obs.String()+`","body":"Look"}`).Message.ID)

	got, err := w.svc.React(ctxAs(t, bot), bot, conversations.Reactor{}, root, "✅")
	if err != nil || len(got.Reactions) != 1 || got.Reactions[0].Actors[0].Kind != conversations.ReactorAgent || got.Reactions[0].Actors[0].Name != "runner" {
		t.Fatalf("react = %+v %v", got, err)
	}
}

func isCode(err error, code string) bool {
	var bad *conversations.InvalidInputError
	return errors.As(err, &bad) && bad.Code == code
}

func TestACustomAgentsChatIsReactedToByWhoeverViewsTheAgent(t *testing.T) {
	t.Parallel()
	w := newWorld(t, false)
	ada := w.user(t, "ada", auth.RoleEditor)
	viewer := w.user(t, "vi", auth.RoleViewer)
	outsider := w.user(t, "ou", auth.RoleViewer, "nobody")
	ad := w.user(t, "ad", auth.RoleAdmin)
	secret := w.restricted(t, "Secret", "ops")
	open := w.observation(t, ada, w.general, "Watch")
	hidden := w.observation(t, ad, secret, "Hidden watch")
	shown, _ := w.agentChat(t, ada, open, "wake")
	kept, _ := w.agentChat(t, ada, hidden, "wake")
	reply, _ := w.agentChat(t, ada, open, "run")

	for _, p := range []auth.Principal{ada, viewer, ad} {
		if _, err := w.svc.React(ctxAs(t, p), p, conversations.Reactor{}, shown, "👀"); err != nil {
			t.Errorf("%s on a visible agent's chat = %v", p.Name, err)
		}
	}
	if got, err := w.svc.React(ctxAs(t, ada), ada, conversations.Reactor{}, kept, "👀"); err != nil || len(got.Reactions) != 1 {
		t.Errorf("the owner on a hidden observation's agent = %+v %v", got, err)
	}
	if _, err := w.svc.React(ctxAs(t, outsider), outsider, conversations.Reactor{}, kept, "👀"); !errors.Is(err, conversations.ErrNotFound) {
		t.Errorf("an outsider = %v", err)
	}
	for _, p := range []auth.Principal{viewer, ad} {
		if _, err := w.svc.React(ctxAs(t, p), p, conversations.Reactor{}, reply, "👀"); err != nil {
			t.Errorf("%s on a run's reply = %v", p.Name, err)
		}
	}
	w.exec(t, `UPDATE agents SET observation_id = NULL WHERE id = (SELECT agent_id FROM conversations WHERE id = (SELECT conversation_id FROM messages WHERE id = $1))`, shown)
	if _, err := w.svc.React(ctxAs(t, viewer), viewer, conversations.Reactor{}, shown, "✅"); !errors.Is(err, conversations.ErrNotFound) {
		t.Errorf("an agent with no observation = %v", err)
	}
}

func TestACustomAgentsRunReactsAsTheAgentToItsWake(t *testing.T) {
	t.Parallel()
	w := newWorld(t, false)
	ada := w.user(t, "ada", auth.RoleEditor)
	key := w.key(t, "bot", auth.RoleEditor)
	for _, owner := range []auth.Principal{ada, key} {
		wake, agent := w.agentChat(t, owner, w.observation(t, ada, w.general, "Watch "+owner.Name), "wake")
		run := w.uuid(t, `INSERT INTO runs (workspace_id, kind, intent, input, requested_by_kind, requested_by_id, requested_by_name, origin, agent_id, conversation_id, message_id)
			SELECT '00000000-0000-0000-0000-000000000001', 'investigate', 'ask', '{"prompt":"look"}', $1, $2, 'owner', 'agent', $3, conversation_id, id FROM messages WHERE id = $4 RETURNING id`, string(owner.Kind), owner.ID, agent, wake)
		got, err := w.svc.React(ctxAs(t, owner), owner, conversations.Reactor{RunID: run}, pgtype.UUID{}, "👀")
		if err != nil || got.MessageID != wake || len(got.Reactions) != 1 || got.Reactions[0].Actors[0].Kind != conversations.ReactorAgent || got.Reactions[0].Actors[0].ID != agent.String() {
			t.Errorf("a run of %s's agent = %+v %v", owner.Name, got, err)
		}
	}
}

func (w *world) agentChat(t *testing.T, owner auth.Principal, observation pgtype.UUID, kind string) (message, agent pgtype.UUID) {
	t.Helper()
	agent = w.uuid(t, `INSERT INTO agents (workspace_id, name, owner_kind, owner_id, cost_cap_usd, observation_id, kind) VALUES ('00000000-0000-0000-0000-000000000001', 'watcher ' || gen_random_uuid()::text, $1, $2, 1, $3::uuid, 'custom') RETURNING id`, string(owner.Kind), owner.ID, observation)
	chat := w.uuid(t, `INSERT INTO conversations (workspace_id, subject_kind, agent_id, visibility) VALUES ('00000000-0000-0000-0000-000000000001', 'agent', $1, 'shared') RETURNING id`, agent)
	message = w.uuid(t, `INSERT INTO messages (workspace_id, conversation_id, kind, author_kind, author_id, author_name, body) VALUES ('00000000-0000-0000-0000-000000000001', $1, $2, 'agent', $3, 'watcher', 'Woke on a rule') RETURNING id`, chat, kind, agent)
	return message, agent
}
