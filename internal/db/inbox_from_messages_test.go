package db_test

import (
	"testing"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/observebase/observebase/internal/db/dbsqlc"
	"github.com/observebase/observebase/internal/db/dbtest"
	"github.com/observebase/observebase/internal/workspace"
)

func execWithoutKeys(t *testing.T, raw *dbtest.Database, statements map[string][]any) {
	t.Helper()
	tx, err := raw.SQLDB(t).BeginTx(t.Context(), nil)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = tx.Rollback() }()
	if _, err := tx.ExecContext(t.Context(), "SET LOCAL session_replication_role = replica"); err != nil {
		t.Fatal(err)
	}
	for stmt, args := range statements {
		if _, err := tx.ExecContext(t.Context(), stmt, args...); err != nil {
			t.Fatalf("%s: %v", stmt, err)
		}
	}
	if err := tx.Commit(); err != nil {
		t.Fatal(err)
	}
}

type inboxMessages struct {
	t      *testing.T
	raw    *dbtest.Database
	reader uuid.UUID
	other  uuid.UUID
}

func (m inboxMessages) conversation() uuid.UUID {
	id := uuid.New()
	execWithoutKeys(m.t, m.raw, map[string][]any{
		`INSERT INTO conversations (id, workspace_id, subject_kind, visibility) VALUES ($1, $2, 'home', 'shared')`: {id, workspace.DefaultID},
	})
	return id
}

func (m inboxMessages) message(conversation uuid.UUID, thread any, author uuid.UUID, minutesAgo int, run any) uuid.UUID {
	id := uuid.New()
	execWithoutKeys(m.t, m.raw, map[string][]any{
		`INSERT INTO messages (id, workspace_id, conversation_id, thread_id, run_id, kind, author_kind, author_id, author_name, body, created_at)
		 VALUES ($1, $2, $3, $4, $5, CASE WHEN $5::uuid IS NULL THEN 'message' ELSE 'run' END, 'user', $6, 'Someone', 'hi', now() - make_interval(mins => $7))`: {id, workspace.DefaultID, conversation, thread, run, author, minutesAgo},
	})
	return id
}

func (m inboxMessages) answerRoot(conversation uuid.UUID) uuid.UUID {
	id := m.message(conversation, nil, m.other, 6, nil)
	execWithoutKeys(m.t, m.raw, map[string][]any{
		`UPDATE messages SET refs = '{"anchor":{"kind":"answer","finding_id":"00000000-0000-0000-0000-000000000009"}}' WHERE id = $1`: {id},
	})
	return id
}

func (m inboxMessages) pageConversation() (conversation, page uuid.UUID) {
	conversation, page = uuid.New(), uuid.New()
	execWithoutKeys(m.t, m.raw, map[string][]any{
		`INSERT INTO conversations (id, workspace_id, subject_kind, observation_id, visibility) VALUES ($1, $2, 'observation', gen_random_uuid(), 'shared')`:               {conversation, workspace.DefaultID},
		`INSERT INTO messages (id, workspace_id, conversation_id, kind, author_kind, author_id, author_name, body) VALUES ($1, $2, $3, 'page', 'user', $4, 'Someone', '')`: {page, workspace.DefaultID, conversation, m.other},
	})
	return conversation, page
}

func (m inboxMessages) anchoredRoot(conversation, author uuid.UUID, minutesAgo int) uuid.UUID {
	id := m.message(conversation, nil, author, minutesAgo, nil)
	execWithoutKeys(m.t, m.raw, map[string][]any{
		`UPDATE messages SET refs = '{"anchor":{"kind":"text"}}' WHERE id = $1`: {id},
	})
	return id
}

func (m inboxMessages) run(state string) uuid.UUID {
	id := uuid.New()
	execWithoutKeys(m.t, m.raw, map[string][]any{
		`INSERT INTO runs (id, workspace_id, kind, intent, requested_by_kind, requested_by_id, requested_by_name, origin, state)
		 VALUES ($1, $2, 'ask', 'ask', 'user', $3, 'Reader', 'user', $4)`: {id, workspace.DefaultID, m.reader, state},
	})
	return id
}

func (m inboxMessages) replied(thread, message uuid.UUID) int64 {
	return rawScalar[int64](m.t, m.raw, `INSERT INTO activity (workspace_id, type, target_kind, target_id, actor_kind, actor_id, actor_name, data)
		VALUES ($1, 'thread.replied', 'thread', $2, 'user', $3, 'Other', jsonb_build_object('message_id', $4::text)) RETURNING seq`, workspace.DefaultID, thread, m.other, message.String())
}

func (m inboxMessages) reason(seq int64) string {
	return rawScalar[string](m.t, m.raw, `SELECT coalesce(inbox_reason(a, $2::uuid, '{}', 'repair'), 'none') FROM activity a WHERE seq = $1`, seq, m.reader)
}

func (m inboxMessages) superseded(seq int64) bool {
	return rawScalar[bool](m.t, m.raw, `SELECT inbox_superseded(a, $2::uuid) FROM activity a WHERE seq = $1`, seq, m.reader)
}

func TestAReplyReachesTheInboxOfWhoeverSpokeEarlierInTheSameThread(t *testing.T) {
	t.Parallel()
	m := inboxMessages{t: t, raw: dbtest.New(t), reader: uuid.New(), other: uuid.New()}
	conv, page := m.pageConversation()
	otherConv, pageOnly := m.pageConversation()

	anchored := m.anchoredRoot(conv, m.reader, 10)
	anchoredReply := m.message(conv, anchored, m.other, 5, nil)

	m.message(conv, page, m.reader, 20, nil)
	pageReply := m.message(conv, page, m.other, 3, nil)

	strangers := m.anchoredRoot(conv, m.other, 9)
	strangersReply := m.message(conv, strangers, m.other, 2, nil)

	m.message(otherConv, pageOnly, m.other, 30, nil)
	m.anchoredRoot(otherConv, m.reader, 25)
	pageOnlyReply := m.message(otherConv, pageOnly, m.other, 1, nil)

	for name, c := range map[string]struct {
		thread, message uuid.UUID
		want            string
	}{
		"an anchored thread, the reader wrote the root":                         {anchored, anchoredReply, "reply"},
		"a page thread the reader spoke in earlier":                             {page, pageReply, "reply"},
		"a thread of the same conversation the reader never spoke in":           {strangers, strangersReply, "none"},
		"a page thread where the reader only started an anchored thread beside": {pageOnly, pageOnlyReply, "none"},
	} {
		if got := m.reason(m.replied(c.thread, c.message)); got != c.want {
			t.Errorf("%s: reason = %s, want %s", name, got, c.want)
		}
	}
}

func TestAReplyThatReportsAFailedRunSupersedesItsInboxItemOnlyForTheRunsRequester(t *testing.T) {
	t.Parallel()
	m := inboxMessages{t: t, raw: dbtest.New(t), reader: uuid.New(), other: uuid.New()}
	conv := m.conversation()
	thread := m.message(conv, nil, m.reader, 10, nil)
	root := thread

	failed, succeeded := m.run("failed"), m.run("succeeded")
	for name, c := range map[string]struct {
		run  any
		want bool
	}{
		"a failed run's reply":    {failed, true},
		"a succeeded run's reply": {succeeded, false},
		"a reply no run wrote":    {nil, false},
	} {
		reply := m.message(conv, root, m.other, 1, c.run)
		if got := m.superseded(m.replied(thread, reply)); got != c.want {
			t.Errorf("%s: superseded = %v, want %v", name, got, c.want)
		}
	}

	retry := m.run("failed")
	execWithoutKeys(t, m.raw, map[string][]any{`UPDATE runs SET continues_id = $1 WHERE id = $2`: {failed, retry}})
	reply := m.message(conv, root, m.other, 1, failed)
	if got := m.superseded(m.replied(thread, reply)); got {
		t.Error("a failed run that a later run continues still supersedes its reply")
	}
}

func TestAnAnswerThreadsTextIsHiddenFromEveryoneButAdmins(t *testing.T) {
	t.Parallel()
	m := inboxMessages{t: t, raw: dbtest.New(t), reader: uuid.New(), other: uuid.New()}
	conv := m.conversation()
	plainRoot := m.message(conv, nil, m.other, 9, nil)
	plainReply := m.message(conv, plainRoot, m.other, 8, nil)
	answerRoot := m.answerRoot(conv)
	answerReply := m.message(conv, answerRoot, m.other, 5, nil)

	q := m.raw.Queries()
	ctx := workspace.With(t.Context(), workspace.Default())
	general := pgUUID(t, rawScalar[string](t, m.raw, `SELECT id::text FROM folders WHERE general`))
	texts := func(readsPrivate bool) map[uuid.UUID]bool {
		rows, err := q.InboxThreadTexts(ctx, dbsqlc.InboxThreadTextsParams{
			Ids:          []pgtype.UUID{pgUUID(t, plainRoot.String()), pgUUID(t, plainReply.String()), pgUUID(t, answerRoot.String()), pgUUID(t, answerReply.String())},
			ReadsPrivate: readsPrivate,
			Folders:      []pgtype.UUID{general},
		})
		if err != nil {
			t.Fatal(err)
		}
		got := map[uuid.UUID]bool{}
		for _, r := range rows {
			got[uuid.UUID(r.ID.Bytes)] = true
		}
		return got
	}
	if got := texts(false); !got[plainRoot] || !got[plainReply] || got[answerRoot] || got[answerReply] {
		t.Errorf("a reader of the folder gets texts for %v, want the plain thread only", got)
	}
	if got := texts(true); len(got) != 4 {
		t.Errorf("a superuser gets texts for %v, want all four messages", got)
	}
}
