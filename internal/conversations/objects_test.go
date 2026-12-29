package conversations_test

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5/pgtype"

	"github.com/observebase/observebase/internal/auth"
	"github.com/observebase/observebase/internal/conversations"
	"github.com/observebase/observebase/internal/objects"
	"github.com/observebase/observebase/internal/revisions"
)

func (w *world) cards() *objects.Registry {
	return objects.New(w.svc.Objects()...)
}

func (w *world) card(t *testing.T, by auth.Principal, kind, id string, budget int) (objects.Card, error) {
	t.Helper()
	return w.cards().Card(ctxAs(t, by), by, objects.Ref{Kind: kind, ID: id}, budget)
}

func (w *world) rootOf(t *testing.T, thread string) pgtype.UUID {
	t.Helper()
	return w.uuid(t, `SELECT id FROM messages WHERE id = $1 AND thread_id IS NULL`, id(t, thread))
}

func (w *world) conversationOf(t *testing.T, root pgtype.UUID) pgtype.UUID {
	t.Helper()
	return w.uuid(t, `SELECT conversation_id FROM messages WHERE id = $1`, root)
}

func hasLink(card objects.Card, kind, id string) bool {
	return slices.ContainsFunc(card.Links, func(l objects.Ref) bool { return l.Kind == kind && l.ID == id })
}

func TestASharedChatAndItsThreadAreCardsForWhoeverReadsTheSubject(t *testing.T) {
	t.Parallel()
	w := newWorld(t, false)
	ed := w.user(t, "ed", auth.RoleEditor)
	board := w.dashboard(t, ed, w.general, "Checkout")
	opened := w.open(t, "ed", `{"target":"dashboard:`+board.String()+`","panel_id":"note","body":"Why is this flat?"}`)
	w.reply(t, "ed", opened.Thread.ID, `{"body":"Looking"}`)
	root := w.rootOf(t, opened.Thread.ID)
	chat := w.conversationOf(t, root)
	w.exec(t, `UPDATE messages SET last_reply_at = now(), digest = '{"v":1,"root":"Why is this flat?","run":{"id":"r","state":"succeeded","result_kind":"answer"},"answer":{"title":"Cache misses"}}' WHERE id = $1`, root)

	card, err := w.card(t, ed, "chat", chat.String(), 0)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"Chat, shared, subject: dashboard.", "Open threads: 1.", "Latest threads:", "- open: Why is this flat?; run succeeded, answer; answer: Cache misses"} {
		if !strings.Contains(card.Text, want) {
			t.Errorf("chat card text %q lacks %q", card.Text, want)
		}
	}
	if card.Title != "Discussion" || card.Folder != w.general.String() || card.AdminsOnly ||
		!hasLink(card, "dashboard", board.String()) || !hasLink(card, "thread", root.String()) {
		t.Errorf("chat card = %+v", card)
	}
	view, err := w.cards().State(ctxAs(t, ed), ed, objects.Ref{Kind: "chat", ID: chat.String()})
	if err != nil || view.State != "active" {
		t.Errorf("chat state = %+v %v", view, err)
	}

	card, err = w.card(t, ed, "thread", root.String(), 0)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"Thread, open, 1 replies, anchored to", "panel note", "Why is this flat?", "Digest: Why is this flat?; run succeeded, answer; answer: Cache misses"} {
		if !strings.Contains(card.Text, want) {
			t.Errorf("thread card text %q lacks %q", card.Text, want)
		}
	}
	if card.Title != "Why is this flat?" || !hasLink(card, "chat", chat.String()) || !hasLink(card, "dashboard", board.String()) {
		t.Errorf("thread card = %+v", card)
	}
	view, err = w.cards().State(ctxAs(t, ed), ed, objects.Ref{Kind: "thread", ID: root.String()})
	if err != nil || view.State != "open" || !slices.Contains(view.Actions, "resolve") {
		t.Errorf("open thread state = %+v %v", view, err)
	}

	w.exec(t, `UPDATE messages SET resolved_at = now(), resolved_by_kind = 'user', resolved_by_id = $2, resolved_by_name = 'ed' WHERE id = $1`, root, id(t, ed.ID))
	card, err = w.card(t, ed, "thread", root.String(), 0)
	if err != nil || !strings.HasPrefix(card.Text, "Thread, resolved, 1 replies") {
		t.Errorf("resolved thread card = %+v %v", card, err)
	}
	view, err = w.cards().State(ctxAs(t, ed), ed, objects.Ref{Kind: "thread", ID: root.String()})
	if err != nil || view.State != "resolved" || !slices.Contains(view.Actions, "reopen") {
		t.Errorf("resolved thread state = %+v %v", view, err)
	}
}

func TestAChatOrThreadOfASubjectTheCallerCannotReadIsNotFound(t *testing.T) {
	t.Parallel()
	w := newWorld(t, false)
	admin := w.user(t, "root", auth.RoleAdmin, "secops")
	reader := w.user(t, "ada", auth.RoleEditor)
	insider := w.user(t, "sam", auth.RoleEditor, "secops")
	folder := w.restricted(t, "Secret", "secops")
	board := w.dashboard(t, admin, folder, "Secret board")
	opened := w.open(t, "root", `{"target":"dashboard:`+board.String()+`","body":"Rotate the key"}`)
	root := w.rootOf(t, opened.Thread.ID)
	chat := w.conversationOf(t, root)

	for kind, target := range map[string]string{"chat": chat.String(), "thread": root.String()} {
		if _, err := w.card(t, reader, kind, target, 0); !errors.Is(err, objects.ErrNotFound) {
			t.Errorf("a %s of a hidden dashboard = %v, want not found", kind, err)
		}
		if _, err := w.cards().State(ctxAs(t, reader), reader, objects.Ref{Kind: kind, ID: target}); !errors.Is(err, objects.ErrNotFound) {
			t.Errorf("the state of a %s of a hidden dashboard = %v, want not found", kind, err)
		}
		if _, err := w.card(t, insider, kind, target, 0); err != nil {
			t.Errorf("a %s read by the folder's group = %v", kind, err)
		}
		for _, bad := range []string{"not-a-uuid", unknownID} {
			if _, err := w.card(t, reader, kind, bad, 0); !errors.Is(err, objects.ErrNotFound) {
				t.Errorf("a %s with id %q = %v, want not found", kind, bad, err)
			}
		}
	}
	if _, err := w.card(t, reader, "thread", chat.String(), 0); !errors.Is(err, objects.ErrNotFound) {
		t.Errorf("a chat id read as a thread = %v, want not found", err)
	}
}

func TestACardInAnAdminsOnlyFolderCarriesTheFolderForTheTitleRule(t *testing.T) {
	t.Parallel()
	w := newWorld(t, false)
	admin := w.user(t, "root", auth.RoleAdmin)
	folder := w.restricted(t, "Audit", "secops")
	w.exec(t, `UPDATE folders SET admins_only = true WHERE id = $1`, folder)
	board := w.dashboard(t, admin, folder, "Audit board")
	opened := w.open(t, "root", `{"target":"dashboard:`+board.String()+`","body":"Check"}`)
	root := w.rootOf(t, opened.Thread.ID)
	card, err := w.card(t, admin, "thread", root.String(), 0)
	if err != nil || card.Folder != folder.String() || !card.AdminsOnly {
		t.Errorf("card = %+v %v", card, err)
	}
}

func TestAPrivateChatIsACardForItsOwnerAndReadOnlyForAdmins(t *testing.T) {
	t.Parallel()
	w := newWorld(t, true)
	ada, grace := w.user(t, "Ada", auth.RoleEditor), w.user(t, "Grace", auth.RoleEditor)
	admin := w.superuser(t, "Root")
	first, err := w.queue.Start(ctxAs(t, ada), ada, revisions.StartRequest{Prompt: new("Why is checkout slow?"), NewChat: new(true)})
	if err != nil {
		t.Fatal(err)
	}
	chat := first.ChatID.String()

	card, err := w.card(t, ada, "chat", chat, 0)
	if err != nil || !strings.HasPrefix(card.Text, "Chat, private, subject: home.") || card.Title != "Why is checkout slow?" || len(card.Links) != 0 {
		t.Errorf("the owner's chat card = %+v %v", card, err)
	}
	card, err = w.card(t, admin, "chat", chat, 0)
	if err != nil || !strings.HasPrefix(card.Text, "Chat, private to Ada, read only for you, subject: home.") {
		t.Errorf("an Admin's chat card = %+v %v", card, err)
	}
	if _, err := w.card(t, grace, "chat", chat, 0); !errors.Is(err, objects.ErrNotFound) {
		t.Errorf("another user's private chat = %v, want not found", err)
	}

	if err := w.queue.ArchiveChat(ctxAs(t, ada), ada, first.ChatID); err != nil {
		t.Fatal(err)
	}
	card, err = w.card(t, ada, "chat", chat, 0)
	if err != nil || !strings.HasPrefix(card.Text, "Chat, private, subject: home.") {
		t.Errorf("an archived chat's card = %+v %v", card, err)
	}
	if _, err := w.card(t, admin, "chat", chat, 0); !errors.Is(err, objects.ErrNotFound) {
		t.Errorf("an Admin's archived chat = %v, want not found", err)
	}
}

func TestAPrivateChatNeedsAChatGateToBeCarded(t *testing.T) {
	t.Parallel()
	w := newWorld(t, true)
	ada := w.user(t, "Ada", auth.RoleEditor)
	first, err := w.queue.Start(ctxAs(t, ada), ada, revisions.StartRequest{Prompt: new("Why?"), NewChat: new(true)})
	if err != nil {
		t.Fatal(err)
	}
	bare := conversations.NewService(w.db.DB, w.access, w.dash, w.ann, w.obs, w.props)
	_, err = objects.New(bare.Objects()...).Card(ctxAs(t, ada), ada, objects.Ref{Kind: "chat", ID: first.ChatID.String()}, 0)
	if !errors.Is(err, conversations.ErrChatsUnreadable) {
		t.Errorf("err = %v", err)
	}
}

func TestACardIsCutToItsBudget(t *testing.T) {
	t.Parallel()
	w := newWorld(t, false)
	ed := w.user(t, "ed", auth.RoleEditor)
	board := w.dashboard(t, ed, w.general, "Checkout")
	long := strings.Repeat("slow checkout ", 40)
	var root pgtype.UUID
	for range 6 {
		root = w.rootOf(t, w.open(t, "ed", `{"target":"dashboard:`+board.String()+`","body":"`+long+`"}`).Thread.ID)
	}
	chat := w.conversationOf(t, root)

	for kind, target := range map[string]string{"chat": chat.String(), "thread": root.String()} {
		whole, err := w.card(t, ed, kind, target, objects.MaxBudget)
		if err != nil {
			t.Fatal(err)
		}
		cut, err := w.card(t, ed, kind, target, objects.MinBudget)
		if err != nil {
			t.Fatal(err)
		}
		if whole.Size() <= objects.MinBudget || cut.Size() > objects.MinBudget || cut.Title == "" || !strings.HasSuffix(cut.Text, "…") {
			t.Errorf("%s card: whole %d bytes, cut to %d bytes with title %q and text %q", kind, whole.Size(), cut.Size(), cut.Title, cut.Text)
		}
	}
	whole, err := w.card(t, ed, "chat", chat.String(), objects.MaxBudget)
	if err != nil {
		t.Fatal(err)
	}
	if n := strings.Count(whole.Text, "\n- open:"); n != 6 {
		t.Errorf("the chat card lists %d threads, want 6: %q", n, whole.Text)
	}
}

func TestAnAgentsChatIsReadThroughTheAgentGate(t *testing.T) {
	t.Parallel()
	w := newWorld(t, false)
	ed := w.user(t, "ed", auth.RoleEditor)
	grace := w.user(t, "grace", auth.RoleEditor)
	const wsID = workspaceLiteral
	agent := w.uuid(t, `INSERT INTO agents (workspace_id, name, owner_kind, owner_id, instructions, cost_cap_usd, kind) VALUES (`+wsID+`, 'Watcher', 'user', $1, 'x', 1, 'custom') RETURNING id`, id(t, ed.ID))
	chat := w.uuid(t, `INSERT INTO conversations (workspace_id, subject_kind, agent_id, visibility, responder_id) VALUES (`+wsID+`, 'agent', $1, 'shared', $1) RETURNING id`, agent)
	w.svc.ReadAgentChatsWith(nil)
	if _, err := w.card(t, ed, "chat", chat.String(), 0); !errors.Is(err, objects.ErrNotFound) {
		t.Fatalf("without an agent gate = %v, want not found", err)
	}
	w.svc.ReadAgentChatsWith(func(_ context.Context, by auth.Principal, got pgtype.UUID) (conversations.Place, error) {
		if got != agent || by.ID != ed.ID {
			return conversations.Place{}, conversations.ErrNotFound
		}
		return conversations.Place{Folder: w.general.String()}, nil
	})
	card, err := w.card(t, ed, "chat", chat.String(), 0)
	if err != nil || !hasLink(card, "custom_agent", agent.String()) || card.Folder != w.general.String() {
		t.Errorf("the owner's card = %+v %v", card, err)
	}
	if _, err := w.card(t, grace, "chat", chat.String(), 0); !errors.Is(err, objects.ErrNotFound) {
		t.Errorf("a stranger's card = %v, want not found", err)
	}
}
