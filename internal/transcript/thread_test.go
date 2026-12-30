package transcript

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/observebase/observebase/internal/db"
	"github.com/observebase/observebase/internal/db/dbsqlc"
	"github.com/observebase/observebase/internal/objects"
)

type chatMessage struct {
	kind, body, thread, digest string
	at                         time.Time
}

func (e *causeEnv) post(t *testing.T, m chatMessage) pgtype.UUID {
	t.Helper()
	return e.postIn(t, e.conversation, m)
}

func (e *causeEnv) postIn(t *testing.T, conversation string, m chatMessage) pgtype.UUID {
	t.Helper()
	var thread, digest any
	if m.thread != "" {
		thread = m.thread
	}
	if m.digest != "" {
		digest = m.digest
	}
	var id string
	mustScan(t, e.d, &id, `INSERT INTO messages (workspace_id, conversation_id, thread_id, kind, author_kind, author_id, author_name, body, digest, created_at)
VALUES ($1, $2, $3::uuid, $4, 'agent', $5, 'Latency watcher', $6, $7::jsonb, $8) RETURNING id::text`, workspaceID, conversation, thread, m.kind, e.agent, m.body, digest, m.at)
	out, err := db.ParseUUID(id)
	if err != nil {
		t.Fatal(err)
	}
	return out
}

func (e *causeEnv) react(t *testing.T, message pgtype.UUID, emoji string) {
	t.Helper()
	if _, err := e.d.SQLDB(t).ExecContext(t.Context(), `INSERT INTO message_reactions (workspace_id, message_id, actor_kind, actor_id, actor_name, emoji)
VALUES ($1, $2, 'user', gen_random_uuid(), 'Ada', $3)`, workspaceID, message.String(), emoji); err != nil {
		t.Fatal(err)
	}
}

func (e *causeEnv) conversationID(t *testing.T) pgtype.UUID {
	t.Helper()
	id, err := db.ParseUUID(e.conversation)
	if err != nil {
		t.Fatal(err)
	}
	return id
}

var t0 = time.Date(2026, 12, 1, 10, 0, 0, 0, time.UTC)

func at(minutes int) time.Time { return t0.Add(time.Duration(minutes) * time.Minute) }

func TestTheThreadLayerHoldsTheRepliesBeforeTheCauseOldestFirstWithTheirReactions(t *testing.T) {
	e := newCauseEnv(t)
	root := e.post(t, chatMessage{kind: "wake", body: "scheduled every 5 minutes", at: at(0)})
	long := strings.Repeat("latency moved ", 30)
	first := e.post(t, chatMessage{kind: "run", body: long, thread: root.String(), at: at(1)})
	second := e.post(t, chatMessage{kind: "message", body: "Check Redis too.", thread: root.String(), at: at(2)})
	e.react(t, second, "👍")
	e.react(t, second, "👍")
	e.react(t, second, "👀")
	cause := e.post(t, chatMessage{kind: "message", body: "Why now?", thread: root.String(), at: at(3)})
	e.post(t, chatMessage{kind: "message", body: "Written after the run started.", thread: root.String(), at: at(4)})
	e.post(t, chatMessage{kind: "message", body: "Another thread's root.", at: at(2)})

	thread, leftOut, err := ReadThread(t.Context(), e.d.Queries(), PlaceRequest{ConversationID: e.conversationID(t), ThreadID: root, CauseID: cause, Before: at(3)})
	if err != nil {
		t.Fatal(err)
	}
	if leftOut != 0 || len(thread) != 2 || thread[0].ID != first.String() || thread[1].ID != second.String() {
		t.Fatalf("thread = %+v (left out %d), want the two replies before the cause, oldest first", thread, leftOut)
	}
	if thread[0].Body != long || thread[0].Digest != objects.Cut(long, 200) || thread[0].Kind != "run" {
		t.Errorf("a long reply = %+v, want its whole body and a 200-character digest to cut to", thread[0])
	}
	if thread[1].Reactions != "👍 2, 👀 1" || thread[1].Digest != "" || thread[1].Author != "Latency watcher" {
		t.Errorf("a short reply = %+v, want its reactions counted and no digest", thread[1])
	}
}

func TestTheThreadLayerCountsTheRepliesItLeavesOut(t *testing.T) {
	e := newCauseEnv(t)
	root := e.post(t, chatMessage{kind: "wake", body: "scheduled every 5 minutes", at: at(0)})
	if _, err := e.d.SQLDB(t).ExecContext(t.Context(), `INSERT INTO messages (workspace_id, conversation_id, thread_id, kind, author_kind, author_id, author_name, body, created_at)
SELECT $1, $2, $3, 'message', 'agent', $4, 'Latency watcher', 'reply ' || i, $5::timestamptz + (i + 1) * interval '1 second'
FROM generate_series(0, $6::int - 1) i`, workspaceID, e.conversation, root.String(), e.agent, at(0), threadMessages+3); err != nil {
		t.Fatal(err)
	}
	thread, leftOut, err := ReadThread(t.Context(), e.d.Queries(), PlaceRequest{ConversationID: e.conversationID(t), ThreadID: root, CauseID: root, Before: at(30)})
	if err != nil {
		t.Fatal(err)
	}
	if len(thread) != threadMessages || leftOut != 3 || thread[0].Body != "reply 3" || thread[len(thread)-1].Body != fmt.Sprintf("reply %d", threadMessages+2) {
		t.Errorf("%d replies kept (first %q), %d left out, want the newest %d and 3 left out", len(thread), thread[0].Body, leftOut, threadMessages)
	}
}

func TestARunWithNoThreadHasAnEmptyThreadLayer(t *testing.T) {
	e := newCauseEnv(t)
	thread, leftOut, err := ReadThread(t.Context(), e.d.Queries(), PlaceRequest{ConversationID: e.conversationID(t)})
	if err != nil || thread == nil || len(thread) != 0 || leftOut != 0 {
		t.Errorf("thread = %#v, %d, %v, want an empty list", thread, leftOut, err)
	}
}

func TestTheChatLayerOfAThreadHoldsItsRootAndTheChatsLastTenDigests(t *testing.T) {
	e := newCauseEnv(t)
	for i := range chatDigests + 2 {
		e.post(t, chatMessage{kind: "wake", body: fmt.Sprintf("wake %d", i), at: at(i),
			digest: fmt.Sprintf(`{"v":1,"root":"wake %d","run":{"id":"r%d","state":"succeeded","result_kind":"observation"},"answer":{"title":"finding %d"}}`, i, i, i)})
	}
	e.post(t, chatMessage{kind: "wake", body: "a thread with no digest yet", at: at(20)})
	e.post(t, chatMessage{kind: "wake", body: "a later thread", at: at(40),
		digest: `{"v":1,"root":"a later thread","proposal":{"title":"later"}}`})
	root := e.post(t, chatMessage{kind: "message", body: "Is checkout slow?", at: at(30),
		digest: `{"v":1,"root":"Is checkout slow?"}`})
	e.react(t, root, "👍")
	cause := e.post(t, chatMessage{kind: "message", body: "Look again.", thread: root.String(), at: at(31)})

	chat, err := ReadChat(t.Context(), e.d.Queries(), PlaceRequest{ConversationID: e.conversationID(t), ThreadID: root, CauseID: cause, Before: at(31)})
	if err != nil {
		t.Fatal(err)
	}
	if chat.Root == nil || chat.Root.ID != root.String() || chat.Root.Body != "Is checkout slow?" || chat.Root.Reactions != "👍 1" {
		t.Errorf("root = %+v, want the thread's root with its reactions", chat.Root)
	}
	if len(chat.Messages) != 0 || len(chat.Digests) != chatDigests {
		t.Fatalf("chat = %+v, want %d digests and no messages", chat, chatDigests)
	}
	first, last := chat.Digests[0], chat.Digests[chatDigests-1]
	if first.Text != "wake 2" || last.Text != "wake 11" {
		t.Errorf("digests run from %q to %q, want the last ten before the cause, oldest first", first.Text, last.Text)
	}
	if last.State != "succeeded" || last.ResultKind != "observation" || last.Title != "finding 11" || last.ThreadID == "" || last.RunID != "r11" {
		t.Errorf("a digest = %+v, want its run's id, state, result kind and answer title", last)
	}
}

func TestTheChatLayerOfAThreadUnderItsCauseLeavesTheRootToTheCause(t *testing.T) {
	e := newCauseEnv(t)
	wake := e.post(t, chatMessage{kind: "wake", body: "scheduled every 5 minutes", at: at(0)})
	chat, err := ReadChat(t.Context(), e.d.Queries(), PlaceRequest{ConversationID: e.conversationID(t), ThreadID: wake, CauseID: wake, Before: at(0)})
	if err != nil || chat.Root != nil || chat.Digests == nil || chat.Messages == nil {
		t.Errorf("chat = %#v, %v, want no root and empty lists", chat, err)
	}
}

func TestTheChatLayerOfAnInlineAnswerHoldsTheLastSixMessagesCut(t *testing.T) {
	e := newCauseEnv(t)
	prompt := strings.Repeat("p", 900)
	answer := strings.Repeat("a", 1500)
	for i := range chatMessages + 2 {
		kind, body := "message", prompt
		if i%2 == 1 {
			kind, body = "run", answer
		}
		e.post(t, chatMessage{kind: kind, body: body, at: at(i)})
	}
	wake := e.post(t, chatMessage{kind: "wake", body: "a wake is not a chat turn", at: at(10)})
	e.post(t, chatMessage{kind: "message", body: "a reply in a thread", thread: wake.String(), at: at(11)})
	cause := e.post(t, chatMessage{kind: "message", body: "And now?", at: at(12)})
	e.post(t, chatMessage{kind: "message", body: "after the cause", at: at(13)})

	chat, err := ReadChat(t.Context(), e.d.Queries(), PlaceRequest{ConversationID: e.conversationID(t), CauseID: cause, Before: at(12)})
	if err != nil {
		t.Fatal(err)
	}
	if chat.Root != nil || len(chat.Digests) != 0 || len(chat.Messages) != chatMessages {
		t.Fatalf("chat = %+v, want %d messages and no root or digests", chat, chatMessages)
	}
	for i, m := range chat.Messages {
		want := objects.Cut(prompt, chatPromptCut)
		if m.Kind == "run" {
			want = objects.Cut(answer, chatAnswerCut)
		}
		if m.Body != want || !m.CreatedAt.Equal(at(i+2)) {
			t.Errorf("message %d = %s at %s with %d characters, want the turn at %s cut to %d", i, m.Kind, m.CreatedAt, len(m.Body), at(i+2), len(want))
		}
	}
}

func (e *causeEnv) runIn(t *testing.T, thread pgtype.UUID, state string) string {
	t.Helper()
	var id string
	mustScan(t, e.d, &id, `INSERT INTO runs (workspace_id, conversation_id, message_id, thread_id, kind, intent, input, state, requested_by_kind, requested_by_id, requested_by_name, origin)
SELECT workspace_id, conversation_id, id, id, 'investigate', 'ask', '{}', $2, 'user', gen_random_uuid(), 'Ada', 'user' FROM messages WHERE id = $1 RETURNING id::text`, thread.String(), state)
	return id
}

func TestTheMainChatKnowsItsOwnThreadsAndTheirLatestStep(t *testing.T) {
	e := newCauseEnv(t)
	home := func() string {
		var id string
		mustScan(t, e.d, &id, `INSERT INTO conversations (workspace_id, subject_kind, visibility, owner_kind, owner_id) VALUES ($1, 'home', 'private', 'user', gen_random_uuid()) RETURNING id::text`, workspaceID)
		return id
	}
	chatID := home()
	done := e.postIn(t, chatID, chatMessage{kind: "message", body: "Look at checkout", at: at(0),
		digest: `{"v":1,"title":"Checkout errors","root":"Look at checkout","run":{"id":"r","state":"succeeded","result_kind":"observation"},"answer":{"title":"Cold cache","first_line":"The cache was cold."}}`})
	doneRun := e.runIn(t, done, "succeeded")
	running := e.postIn(t, chatID, chatMessage{kind: "message", body: "Look at payments", at: at(1)})
	runningRun := e.runIn(t, running, "running")
	if _, err := e.d.SQLDB(t).ExecContext(t.Context(), `UPDATE messages SET refs = '{"started":{"title":"Payments latency"}}' WHERE id = $1`, running.String()); err != nil {
		t.Fatal(err)
	}
	if _, err := e.d.SQLDB(t).ExecContext(t.Context(), `INSERT INTO run_events (workspace_id, run_id, seq, kind, tool, status, data) VALUES ($1, $2, 1, 'step', 'measure', 'ok', '{"message":"Measured errors"}'), ($1, $2, 2, 'step', 'measure', 'ok', '{"message":"Measured p99"}')`, workspaceID, runningRun); err != nil {
		t.Fatal(err)
	}
	result := e.postIn(t, chatID, chatMessage{kind: "run", body: "The cache was cold.", at: at(2)})
	if _, err := e.d.SQLDB(t).ExecContext(t.Context(), `UPDATE messages SET refs = '{"result":{"thread_id":"x"}}' WHERE id = $1`, result.String()); err != nil {
		t.Fatal(err)
	}
	cause := e.postIn(t, chatID, chatMessage{kind: "message", body: "How far are you?", at: at(3)})
	conversation, err := db.ParseUUID(chatID)
	if err != nil {
		t.Fatal(err)
	}

	chat, err := ReadChat(t.Context(), e.d.Queries(), PlaceRequest{ConversationID: conversation, CauseID: cause, Before: at(3)})
	if err != nil {
		t.Fatal(err)
	}
	want := []Digest{
		{ThreadID: done.String(), RunID: doneRun, Text: "Look at checkout", Title: "Checkout errors", State: "succeeded", ResultKind: "observation", FirstLine: "The cache was cold."},
		{ThreadID: running.String(), RunID: runningRun, Text: "Look at payments", Title: "Payments latency", State: "running", Step: "Measured p99"},
	}
	if !slices.Equal(chat.Digests, want) {
		t.Errorf("threads = %+v, want %+v", chat.Digests, want)
	}
	if len(chat.Messages) != 1 || chat.Messages[0].Body != "Look at checkout" {
		t.Errorf("messages = %+v, want neither the started thread nor the result", chat.Messages)
	}
	if line := digestLine(chat.Digests[1]); line != "- Look at payments [running] - Payments latency - latest step: Measured p99 (thread "+running.String()+", run "+runningRun+")" {
		t.Errorf("line = %q", line)
	}
}

func TestARunWithNoChatHasAnEmptyChatLayer(t *testing.T) {
	e := newCauseEnv(t)
	chat, err := ReadChat(t.Context(), e.d.Queries(), PlaceRequest{})
	if err != nil || chat.Root != nil || chat.Digests == nil || chat.Messages == nil || len(chat.Digests)+len(chat.Messages) != 0 {
		t.Errorf("chat = %#v, %v, want empty lists", chat, err)
	}
}

type failingThreadReads struct{ failRoot bool }

var errRead = errors.New("the database is gone")

func (f failingThreadReads) ListThreadLayerMessages(context.Context, dbsqlc.ListThreadLayerMessagesParams) ([]dbsqlc.ListThreadLayerMessagesRow, error) {
	return nil, errRead
}

func (f failingThreadReads) GetChatLayerRoot(context.Context, dbsqlc.GetChatLayerRootParams) (dbsqlc.GetChatLayerRootRow, error) {
	if f.failRoot {
		return dbsqlc.GetChatLayerRootRow{}, errRead
	}
	return dbsqlc.GetChatLayerRootRow{}, pgx.ErrNoRows
}

func (f failingThreadReads) ListChatLayerDigests(context.Context, dbsqlc.ListChatLayerDigestsParams) ([]dbsqlc.ListChatLayerDigestsRow, error) {
	return nil, errRead
}

func (f failingThreadReads) ListChatLayerMessages(context.Context, dbsqlc.ListChatLayerMessagesParams) ([]dbsqlc.ListChatLayerMessagesRow, error) {
	return nil, errRead
}

func (f failingThreadReads) ListPrivateChatThreads(context.Context, dbsqlc.ListPrivateChatThreadsParams) ([]dbsqlc.ListPrivateChatThreadsRow, error) {
	return nil, errRead
}

func (f failingThreadReads) GetChatLayerResult(context.Context, dbsqlc.GetChatLayerResultParams) (dbsqlc.GetChatLayerResultRow, error) {
	return dbsqlc.GetChatLayerResultRow{}, errRead
}

func (f failingThreadReads) GetLastInlineTurn(context.Context, dbsqlc.GetLastInlineTurnParams) (dbsqlc.GetLastInlineTurnRow, error) {
	return dbsqlc.GetLastInlineTurnRow{}, errRead
}

func (f failingThreadReads) GetLastShownCards(context.Context, dbsqlc.GetLastShownCardsParams) (dbsqlc.GetLastShownCardsRow, error) {
	return dbsqlc.GetLastShownCardsRow{}, errRead
}

type failingOwnThreads struct{ failingThreadReads }

func (failingOwnThreads) ListChatLayerMessages(context.Context, dbsqlc.ListChatLayerMessagesParams) ([]dbsqlc.ListChatLayerMessagesRow, error) {
	return nil, nil
}

func (failingOwnThreads) GetLastInlineTurn(context.Context, dbsqlc.GetLastInlineTurnParams) (dbsqlc.GetLastInlineTurnRow, error) {
	return dbsqlc.GetLastInlineTurnRow{}, pgx.ErrNoRows
}

func TestAFailedReadOfTheThreadOrChatIsAnError(t *testing.T) {
	t.Parallel()
	place := PlaceRequest{ConversationID: pgtype.UUID{Bytes: [16]byte{1}, Valid: true}, ThreadID: pgtype.UUID{Bytes: [16]byte{2}, Valid: true}, Before: t0}
	if _, _, err := ReadThread(t.Context(), failingThreadReads{}, place); !errors.Is(err, errRead) {
		t.Errorf("thread error = %v", err)
	}
	if _, err := ReadChat(t.Context(), failingThreadReads{failRoot: true}, place); !errors.Is(err, errRead) {
		t.Errorf("root error = %v", err)
	}
	if _, err := ReadChat(t.Context(), failingThreadReads{}, place); !errors.Is(err, errRead) {
		t.Errorf("digests error = %v", err)
	}
	place.ThreadID = pgtype.UUID{}
	if _, err := ReadChat(t.Context(), failingThreadReads{}, place); !errors.Is(err, errRead) {
		t.Errorf("messages error = %v", err)
	}
	if _, err := ReadChat(t.Context(), failingOwnThreads{}, place); !errors.Is(err, errRead) {
		t.Errorf("own threads error = %v", err)
	}
}

func TestAChatLayerSkipsAMissingRootAndAnUnreadableDigestAndReadsAProposalsTitle(t *testing.T) {
	e := newCauseEnv(t)
	e.post(t, chatMessage{kind: "wake", body: "broken", at: at(0), digest: `[1, 2]`})
	e.post(t, chatMessage{kind: "wake", body: "null", at: at(0), digest: `null`})
	e.post(t, chatMessage{kind: "wake", body: "a later shape", at: at(0), digest: `{"v":2,"root":"a later shape"}`})
	e.post(t, chatMessage{kind: "message", body: "a revise", at: at(1), digest: `{"v":1,"root":"a revise","proposal":{"title":"Add an errors panel"}}`})
	root := e.post(t, chatMessage{kind: "message", body: "queued", at: at(2)})
	if _, err := e.d.SQLDB(t).ExecContext(t.Context(), `UPDATE messages SET state = 'queued' WHERE id = $1`, root.String()); err != nil {
		t.Fatal(err)
	}
	chat, err := ReadChat(t.Context(), e.d.Queries(), PlaceRequest{ConversationID: e.conversationID(t), ThreadID: root, Before: at(5)})
	if err != nil {
		t.Fatal(err)
	}
	if chat.Root != nil || len(chat.Digests) != 1 || chat.Digests[0].Title != "Add an errors panel" || chat.Digests[0].State != "" {
		t.Errorf("chat = %+v, want no root and only the proposal's digest", chat)
	}
}

func TestAPlaceWithoutACutoffIsRefused(t *testing.T) {
	t.Parallel()
	place := PlaceRequest{ConversationID: pgtype.UUID{Bytes: [16]byte{1}, Valid: true}, ThreadID: pgtype.UUID{Bytes: [16]byte{2}, Valid: true}}
	if _, _, err := ReadThread(t.Context(), failingThreadReads{}, place); !errors.Is(err, ErrNoCutoff) {
		t.Errorf("thread error = %v, want ErrNoCutoff", err)
	}
	if _, err := ReadChat(t.Context(), failingThreadReads{}, place); !errors.Is(err, ErrNoCutoff) {
		t.Errorf("chat error = %v, want ErrNoCutoff", err)
	}
}

func TestARunWhoseCauseIsGoneStillReadsItsThreadAndChat(t *testing.T) {
	e := newCauseEnv(t)
	root := e.post(t, chatMessage{kind: "message", body: "Is checkout slow?", at: at(0)})
	e.post(t, chatMessage{kind: "run", body: "It was.", thread: root.String(), at: at(1)})
	e.post(t, chatMessage{kind: "message", body: "An earlier turn.", at: at(2)})
	thread, _, err := ReadThread(t.Context(), e.d.Queries(), PlaceRequest{ConversationID: e.conversationID(t), ThreadID: root, Before: at(5)})
	if err != nil || len(thread) != 1 {
		t.Errorf("thread = %+v, %v, want the reply though the run has no cause message", thread, err)
	}
	chat, err := ReadChat(t.Context(), e.d.Queries(), PlaceRequest{ConversationID: e.conversationID(t), Before: at(5)})
	if err != nil || len(chat.Messages) != 2 {
		t.Errorf("chat = %+v, %v, want both turns though the run has no cause message", chat, err)
	}
}

func TestAThreadOrRootFromAnotherChatIsNotRead(t *testing.T) {
	e := newCauseEnv(t)
	root := e.post(t, chatMessage{kind: "message", body: "Is checkout slow?", at: at(0)})
	e.post(t, chatMessage{kind: "run", body: "It was.", thread: root.String(), at: at(1)})
	var other string
	mustScan(t, e.d, &other, `INSERT INTO conversations (workspace_id, subject_kind, visibility, owner_kind, owner_id) VALUES ($1, 'home', 'private', 'user', gen_random_uuid()) RETURNING id::text`, workspaceID)
	elsewhere, err := db.ParseUUID(other)
	if err != nil {
		t.Fatal(err)
	}
	place := PlaceRequest{ConversationID: elsewhere, ThreadID: root, Before: at(5)}
	thread, _, err := ReadThread(t.Context(), e.d.Queries(), place)
	if err != nil || len(thread) != 0 {
		t.Errorf("thread = %+v, %v, want nothing from another chat", thread, err)
	}
	chat, err := ReadChat(t.Context(), e.d.Queries(), place)
	if err != nil || chat.Root != nil {
		t.Errorf("root = %+v, %v, want nothing from another chat", chat.Root, err)
	}
}

func TestTheChatLayerCutsALongRootAndPicksDigestsByWhenTheirThreadsBegan(t *testing.T) {
	e := newCauseEnv(t)
	early := e.post(t, chatMessage{kind: "wake", body: "early", at: at(0), digest: `{"v":1,"root":"early"}`})
	e.post(t, chatMessage{kind: "wake", body: "late", at: at(1), digest: `{"v":1,"root":"late"}`})
	if _, err := e.d.SQLDB(t).ExecContext(t.Context(), `UPDATE messages SET last_reply_at = $1 WHERE id = $2`, at(9), early.String()); err != nil {
		t.Fatal(err)
	}
	root := e.post(t, chatMessage{kind: "message", body: strings.Repeat("log line\n", 400), at: at(2)})
	chat, err := ReadChat(t.Context(), e.d.Queries(), PlaceRequest{ConversationID: e.conversationID(t), ThreadID: root, Before: at(3)})
	if err != nil {
		t.Fatal(err)
	}
	if chat.Root == nil || len(chat.Root.Body) > chatPromptCut {
		t.Errorf("root = %+v, want its body cut to %d", chat.Root, chatPromptCut)
	}
	if len(chat.Digests) != 2 || chat.Digests[0].Text != "early" || chat.Digests[1].Text != "late" {
		t.Errorf("digests = %+v, want them in the order their threads began", chat.Digests)
	}
}

type resultReads struct {
	ThreadReads
	rows   map[pgtype.UUID]dbsqlc.GetChatLayerResultRow
	asked  []pgtype.UUID
	inline *dbsqlc.GetLastInlineTurnRow

	failResult, failInline error
}

func (r *resultReads) GetLastInlineTurn(ctx context.Context, arg dbsqlc.GetLastInlineTurnParams) (dbsqlc.GetLastInlineTurnRow, error) {
	if r.failInline != nil && r.inline == nil {
		return dbsqlc.GetLastInlineTurnRow{}, r.failInline
	}
	if r.inline == nil {
		return r.ThreadReads.GetLastInlineTurn(ctx, arg)
	}
	return *r.inline, nil
}

func (r *resultReads) GetChatLayerResult(_ context.Context, arg dbsqlc.GetChatLayerResultParams) (dbsqlc.GetChatLayerResultRow, error) {
	r.asked = append(r.asked, arg.RunID)
	if r.failResult != nil {
		return dbsqlc.GetChatLayerResultRow{}, r.failResult
	}
	row, ok := r.rows[arg.RunID]
	if !ok {
		return dbsqlc.GetChatLayerResultRow{}, pgx.ErrNoRows
	}
	return row, nil
}

func turnDigest(root, run, extra string) string {
	return fmt.Sprintf(`{"v":1,"root":%q,"run":{"id":%q,"state":"succeeded","result_kind":"observation"}%s}`, root, run, extra)
}

func TestTheChatLayerOfAChatTurnCarriesTheAnswerOfItsLastTurnAndNoOther(t *testing.T) {
	e := newCauseEnv(t)
	older, newer := "11111111-1111-4111-8111-111111111111", "22222222-2222-4222-8222-222222222222"
	e.post(t, chatMessage{kind: "message", body: "Is the cart slow?", at: at(1), digest: turnDigest("Is the cart slow?", older, `,"answer":{"title":"Cart is fine"},"links":[{"kind":"answer","id":"a1"}]`)})
	last := e.post(t, chatMessage{kind: "message", body: "Why is checkout slow?", at: at(2), digest: turnDigest("Why is checkout slow?", newer, `,"answer":{"title":"Payments","leading_cause":"A cold cache"},"links":[{"kind":"answer","id":"a2"}]`)})
	cause := e.post(t, chatMessage{kind: "message", body: "and the cart?", at: at(3)})
	prose := strings.Repeat("The payment call is slow. ", 200)
	reads := &resultReads{ThreadReads: e.d.Queries(), rows: map[pgtype.UUID]dbsqlc.GetChatLayerResultRow{
		mustUUID(t, newer): {Answer: pgtype.Text{String: prose, Valid: true}},
		mustUUID(t, older): {Answer: pgtype.Text{String: "Not read.", Valid: true}},
	}}

	chat, err := ReadChat(t.Context(), reads, PlaceRequest{ConversationID: e.conversationID(t), ThreadID: cause, CauseID: cause, Before: at(3)})
	if err != nil {
		t.Fatal(err)
	}
	if len(reads.asked) != 1 || reads.asked[0] != mustUUID(t, newer) {
		t.Errorf("results read for %v, want only the last turn's run", reads.asked)
	}
	if len(chat.Messages) != 1 {
		t.Fatalf("chat messages = %+v, want the last turn's answer", chat.Messages)
	}
	if m := chat.Messages[0]; m.ID != last.String() || m.Kind != "run" || m.Body != objects.Cut(prose, lastAnswerCut)+"\n(Shortened. Read the rest with get_run and the id "+newer+".)" {
		t.Errorf("answer message = %+v, want the answer prose cut to %d and how to read the rest", m, lastAnswerCut)
	}
	if got := chat.Digests[1]; got.Title != "Payments" || got.LeadingCause != "A cold cache" {
		t.Errorf("digest = %+v, want the title and the leading cause", got)
	}
}

func TestTheChatLayerCarriesTheSavedVersionOfALastTurnWithNoAnswer(t *testing.T) {
	e := newCauseEnv(t)
	run := "33333333-3333-4333-8333-333333333333"
	e.post(t, chatMessage{kind: "message", body: "Build a dashboard", at: at(1), digest: turnDigest("Build a dashboard", run, "")})
	cause := e.post(t, chatMessage{kind: "message", body: "Add latency", at: at(2)})
	reads := &resultReads{ThreadReads: e.d.Queries(), rows: map[pgtype.UUID]dbsqlc.GetChatLayerResultRow{
		mustUUID(t, run): {ResultVersion: pgtype.Int4{Int32: 3, Valid: true}, VersionSummary: "Created a checkout dashboard"},
	}}
	chat, err := ReadChat(t.Context(), reads, PlaceRequest{ConversationID: e.conversationID(t), ThreadID: cause, CauseID: cause, Before: at(2)})
	if err != nil || len(chat.Messages) != 1 || chat.Messages[0].Body != "Saved version 3 of the dashboard: Created a checkout dashboard" {
		t.Errorf("chat = %+v, %v", chat, err)
	}
}

func TestTheChatLayerLeavesOutTheAnswerOfATurnKeptWithAdminsAndOfAReplyInAnOlderThread(t *testing.T) {
	e := newCauseEnv(t)
	run := "44444444-4444-4444-8444-444444444444"
	e.post(t, chatMessage{kind: "message", body: "Who got paid?", at: at(1), digest: turnDigest("Who got paid?", run, `,"answer":{}`)})
	root := e.post(t, chatMessage{kind: "message", body: "Older thread", at: at(0)})
	cause := e.post(t, chatMessage{kind: "message", body: "and the cart?", at: at(3)})
	reads := &resultReads{ThreadReads: e.d.Queries(), rows: map[pgtype.UUID]dbsqlc.GetChatLayerResultRow{
		mustUUID(t, run): {Answer: pgtype.Text{String: "Payroll leak", Valid: true}, KeptWithAdmins: true},
	}}
	chat, err := ReadChat(t.Context(), reads, PlaceRequest{ConversationID: e.conversationID(t), ThreadID: cause, CauseID: cause, Before: at(3)})
	if err != nil || len(chat.Messages) != 0 || len(chat.Digests) != 1 {
		t.Errorf("a turn kept with Admins gave chat %+v, %v", chat, err)
	}
	reads.asked = nil
	reads.rows[mustUUID(t, run)] = dbsqlc.GetChatLayerResultRow{Answer: pgtype.Text{String: "Prose", Valid: true}}
	chat, err = ReadChat(t.Context(), reads, PlaceRequest{ConversationID: e.conversationID(t), ThreadID: root, CauseID: cause, Before: at(3)})
	if err != nil || len(chat.Messages) != 0 || len(reads.asked) != 0 {
		t.Errorf("a reply in an older thread gave chat %+v, asked %v, %v", chat, reads.asked, err)
	}
}

func TestTheChatLayerOfAnInlineAnswerCarriesTheAnswerOfItsLastTurn(t *testing.T) {
	e := newCauseEnv(t)
	run := "66666666-6666-4666-8666-666666666666"
	prompt := e.post(t, chatMessage{kind: "message", body: "Why is checkout slow?", at: at(1)})
	cause := e.post(t, chatMessage{kind: "message", body: "and the cart?", at: at(3)})
	reads := &resultReads{
		ThreadReads: e.d.Queries(),
		rows:        map[pgtype.UUID]dbsqlc.GetChatLayerResultRow{mustUUID(t, run): {Answer: pgtype.Text{String: "The payment call is slow.", Valid: true}}},
		inline:      &dbsqlc.GetLastInlineTurnRow{RunID: mustUUID(t, run), MessageID: prompt, FinishedAt: timestamp(at(2))},
	}
	chat, err := ReadChat(t.Context(), reads, PlaceRequest{ConversationID: e.conversationID(t), CauseID: cause, Before: at(3)})
	if err != nil || len(chat.Messages) != 2 || chat.Messages[0].Body != "Why is checkout slow?" || chat.Messages[1].Body != "The payment call is slow." || chat.Messages[1].Kind != "run" {
		t.Fatalf("chat = %+v, %v, want the prompt and then its answer", chat, err)
	}
	if chat.Messages[1].ID != run || !chat.Messages[1].CreatedAt.Equal(at(2)) {
		t.Errorf("answer message = %+v, want the run's id and the time it finished, not the prompt's", chat.Messages[1])
	}
}

func TestTheChatLayerOfAnInlineAnswerPutsTheAnswerInTheRunMessageItAlreadyHas(t *testing.T) {
	e := newCauseEnv(t)
	run := "88888888-8888-4888-8888-888888888888"
	prompt := e.post(t, chatMessage{kind: "message", body: "Why is checkout slow?", at: at(1)})
	reply := e.post(t, chatMessage{kind: "run", body: "Answered.", at: at(2)})
	cause := e.post(t, chatMessage{kind: "message", body: "and the cart?", at: at(3)})
	reads := &resultReads{
		ThreadReads: e.d.Queries(),
		rows:        map[pgtype.UUID]dbsqlc.GetChatLayerResultRow{mustUUID(t, run): {Answer: pgtype.Text{String: "The payment call is slow.", Valid: true}}},
		inline:      &dbsqlc.GetLastInlineTurnRow{RunID: mustUUID(t, run), MessageID: prompt, FinishedAt: timestamp(at(2)), RunMessageID: reply},
	}
	chat, err := ReadChat(t.Context(), reads, PlaceRequest{ConversationID: e.conversationID(t), CauseID: cause, Before: at(3)})
	if err != nil || len(chat.Messages) != 2 || chat.Messages[0].ID != prompt.String() || chat.Messages[1].ID != reply.String() || chat.Messages[1].Body != "The payment call is slow." {
		t.Errorf("chat = %+v, %v, want the prompt and the run message holding the answer", chat, err)
	}
}

func (e *causeEnv) turn(t *testing.T, minute int, state, markdown string, restricted bool) pgtype.UUID {
	t.Helper()
	root := e.post(t, chatMessage{kind: "message", body: fmt.Sprintf("question %d", minute), at: at(minute)})
	var run string
	mustScan(t, e.d, &run, `INSERT INTO runs (workspace_id, conversation_id, message_id, thread_id, kind, intent, input, requested_by_kind, requested_by_id, requested_by_name, origin, state, finished_at, read_restricted, failure_code)
VALUES ($1, $2, $3, $3, 'investigate', 'ask', '{}', 'user', gen_random_uuid(), 'Ada', 'agent', $4, now(), $5, nullif(CASE $4 WHEN 'failed' THEN 'internal' WHEN 'canceled' THEN 'canceled' ELSE '' END, '')) RETURNING id::text`, workspaceID, e.conversation, root.String(), state, restricted)
	if markdown != "" {
		if _, err := e.d.SQLDB(t).ExecContext(t.Context(), `INSERT INTO answers (workspace_id, answer_id, run_id, title, markdown, time_from, time_to, created_by_kind, created_by_id, created_by_name)
VALUES ($1, $2, $2, 'T', $3::text, now() - interval '1 hour', now(), 'user', gen_random_uuid(), 'Ada')`, workspaceID, run, markdown); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := e.d.SQLDB(t).ExecContext(t.Context(), `UPDATE messages SET digest = $2::jsonb WHERE id = $1`, root.String(), turnDigestOf(fmt.Sprintf("question %d", minute), run, state)); err != nil {
		t.Fatal(err)
	}
	return root
}

func turnDigestOf(root, run, state string) string {
	return fmt.Sprintf(`{"v":1,"root":%q,"run":{"id":%q,"state":%q,"result_kind":"none"}}`, root, run, state)
}

func TestTheChatLayerTakesTheNewestSucceededTurnWhateverCameAfterIt(t *testing.T) {
	e := newCauseEnv(t)
	first := e.turn(t, 1, "succeeded", "The payment call is slow.", false)
	e.turn(t, 2, "failed", "", false)
	e.turn(t, 3, "canceled", "", false)
	cause := e.post(t, chatMessage{kind: "message", body: "and the cart?", at: at(5)})

	chat, err := ReadChat(t.Context(), e.d.Queries(), PlaceRequest{ConversationID: e.conversationID(t), ThreadID: cause, CauseID: cause, Before: at(5)})
	if err != nil || len(chat.Digests) != 3 || len(chat.Messages) != 1 || chat.Messages[0].ID != first.String() || chat.Messages[0].Body != "The payment call is slow." {
		t.Errorf("chat = %+v, %v, want the first turn's answer after two ended without one", chat, err)
	}
}

func TestTheChatLayerLeavesOutTheAnswerOfARestrictedRunAndStopsAtIt(t *testing.T) {
	e := newCauseEnv(t)
	e.turn(t, 1, "succeeded", "Public prose.", false)
	e.turn(t, 2, "succeeded", "Payroll leak", true)
	cause := e.post(t, chatMessage{kind: "message", body: "and?", at: at(5)})

	chat, err := ReadChat(t.Context(), e.d.Queries(), PlaceRequest{ConversationID: e.conversationID(t), ThreadID: cause, CauseID: cause, Before: at(5)})
	if err != nil || len(chat.Digests) != 2 || len(chat.Messages) != 0 {
		t.Errorf("chat = %+v, %v, want both digests and no answer: the newest turn's stays with Admins and the one before is not its stand-in", chat, err)
	}
}

func TestARootWithNoDigestIsNotInTheChatLayer(t *testing.T) {
	e := newCauseEnv(t)
	e.post(t, chatMessage{kind: "message", body: "answered", at: at(1), digest: `{"v":1,"root":"answered"}`})
	e.post(t, chatMessage{kind: "message", body: "never digested", at: at(2)})
	cause := e.post(t, chatMessage{kind: "message", body: "next", at: at(3)})
	chat, err := ReadChat(t.Context(), e.d.Queries(), PlaceRequest{ConversationID: e.conversationID(t), ThreadID: cause, CauseID: cause, Before: at(3)})
	if err != nil || len(chat.Digests) != 1 || chat.Digests[0].Text != "answered" {
		t.Errorf("chat = %+v, %v, want only the digested root", chat, err)
	}
}

func TestACommentOnAnObservationWithNoDigestIsInTheChatLayerAsItsText(t *testing.T) {
	e := newCauseEnv(t)
	var chat string
	mustScan(t, e.d, &chat, `WITH o AS (INSERT INTO observations (workspace_id, folder_id, title, created_by_kind, created_by_id, created_by_name)
SELECT $1, folder_ids[1], 'Outage', 'user', gen_random_uuid(), 'Ada' FROM agents WHERE id = $2 RETURNING id)
INSERT INTO conversations (workspace_id, subject_kind, observation_id, visibility) SELECT $1, 'observation', id, 'shared' FROM o RETURNING id::text`, workspaceID, e.agent)
	comment := e.postIn(t, chat, chatMessage{kind: "message", body: "the deploy did it", at: at(1)})
	cause := e.postIn(t, chat, chatMessage{kind: "message", body: "is that so?", at: at(3)})
	got, err := ReadChat(t.Context(), e.d.Queries(), PlaceRequest{ConversationID: mustUUID(t, chat), ThreadID: cause, CauseID: cause, Before: at(3)})
	if err != nil || len(got.Digests) != 1 || got.Digests[0].ThreadID != comment.String() || got.Digests[0].Text != "the deploy did it" {
		t.Errorf("chat = %+v, %v, want the comment's text", got, err)
	}
}

func TestARerunReadsTheRepliesPostedAfterItsRequestAsLaterOnes(t *testing.T) {
	e := newCauseEnv(t)
	root := e.post(t, chatMessage{kind: "message", body: "Is checkout slow?", at: at(0)})
	e.post(t, chatMessage{kind: "message", body: "Since the deploy.", thread: root.String(), at: at(1)})
	cause := e.post(t, chatMessage{kind: "message", body: "@observer why?", thread: root.String(), at: at(2)})
	e.post(t, chatMessage{kind: "message", body: "Rolled back.", thread: root.String(), at: at(3)})

	place := PlaceRequest{ConversationID: e.conversationID(t), ThreadID: root, CauseID: cause, Before: at(5)}
	thread, leftOut, err := ReadThread(t.Context(), e.d.Queries(), place)
	if err != nil {
		t.Fatal(err)
	}
	read, err := ReadCause(t.Context(), e.d.Queries(), CauseRequest{MessageID: cause})
	if err != nil {
		t.Fatal(err)
	}
	in := RunInput{}
	in.Layers.Cause, in.Layers.Thread, in.LeftOut.Thread = read, thread, leftOut
	want := "The request was asked in this thread (earlier messages, oldest first):\n\n[" + thread[0].ID + "] Latency watcher: Since the deploy.\n\n" +
		"Posted in this thread after the request (oldest first):\n\n[" + thread[1].ID + "] Latency watcher: Rolled back."
	if got := ThreadContext(in); got != want {
		t.Errorf("thread context =\n%s\nwant\n%s", got, want)
	}
}

func mustUUID(t *testing.T, s string) pgtype.UUID {
	t.Helper()
	id, err := db.ParseUUID(s)
	if err != nil {
		t.Fatal(err)
	}
	return id
}

func TestTheLastTurnOfAChatReadsAsItsAnswerItsSavedVersionOrNothing(t *testing.T) {
	t.Parallel()
	version := pgtype.Int4{Int32: 2, Valid: true}
	for _, c := range []struct {
		name string
		row  dbsqlc.GetChatLayerResultRow
		want string
	}{
		{"an answer", dbsqlc.GetChatLayerResultRow{Answer: pgtype.Text{String: "Slow.", Valid: true}, ResultVersion: version}, "Slow."},
		{"an empty answer and a summary", dbsqlc.GetChatLayerResultRow{Answer: pgtype.Text{Valid: true}, ResultVersion: version, VersionSummary: "Added errors"}, "Saved version 2 of the dashboard: Added errors"},
		{"a version with no summary", dbsqlc.GetChatLayerResultRow{ResultVersion: version}, "Saved version 2 of the dashboard."},
		{"nothing", dbsqlc.GetChatLayerResultRow{}, ""},
	} {
		if got := lastTurnResult(c.row); got != c.want {
			t.Errorf("%s: %q, want %q", c.name, got, c.want)
		}
	}
}

func TestAFailedReadOfTheLastTurnIsAnErrorAndABadRunIdIsNoTurn(t *testing.T) {
	e := newCauseEnv(t)
	run := "77777777-7777-4777-8777-777777777777"
	e.post(t, chatMessage{kind: "message", body: "Why?", at: at(1), digest: turnDigest("Why?", run, "")})
	e.post(t, chatMessage{kind: "message", body: "What?", at: at(2), digest: turnDigest("What?", "not-a-uuid", "")})
	cause := e.post(t, chatMessage{kind: "message", body: "and?", at: at(4)})
	place := PlaceRequest{ConversationID: e.conversationID(t), ThreadID: cause, CauseID: cause, Before: at(4)}
	reads := &resultReads{ThreadReads: e.d.Queries(), failResult: errRead, failInline: errRead}
	if chat, err := ReadChat(t.Context(), reads, place); err != nil || len(chat.Messages) != 0 || len(reads.asked) != 0 {
		t.Errorf("a digest with a bad run id gave chat %+v, asked %v, %v", chat, reads.asked, err)
	}
	e.post(t, chatMessage{kind: "message", body: "Newest", at: at(3), digest: turnDigest("Newest", run, "")})
	if _, err := ReadChat(t.Context(), reads, place); !errors.Is(err, errRead) {
		t.Errorf("thread turn error = %v", err)
	}
	place.ThreadID = pgtype.UUID{}
	if _, err := ReadChat(t.Context(), reads, place); !errors.Is(err, errRead) {
		t.Errorf("inline turn error = %v", err)
	}
	reads.inline = &dbsqlc.GetLastInlineTurnRow{RunID: mustUUID(t, run), MessageID: cause, FinishedAt: timestamp(at(1))}
	if _, err := ReadChat(t.Context(), reads, place); !errors.Is(err, errRead) {
		t.Errorf("inline result error = %v", err)
	}
}

func (e *causeEnv) answeredRun(t *testing.T, root pgtype.UUID, markdown string, restricted bool) pgtype.UUID {
	t.Helper()
	var run string
	mustScan(t, e.d, &run, `INSERT INTO runs (workspace_id, conversation_id, message_id, thread_id, kind, intent, input, requested_by_kind, requested_by_id, requested_by_name, origin, state, finished_at, read_restricted)
VALUES ($1, $2, $3, $3, 'investigate', 'ask', '{}', 'user', gen_random_uuid(), 'Ada', 'agent', 'succeeded', now(), $4) RETURNING id::text`, workspaceID, e.conversation, root.String(), restricted)
	if _, err := e.d.SQLDB(t).ExecContext(t.Context(), `INSERT INTO answers (workspace_id, answer_id, run_id, title, markdown, time_from, time_to, created_by_kind, created_by_id, created_by_name)
VALUES ($1, $2, $2, 'T', $3::text, now() - interval '1 hour', now(), 'user', gen_random_uuid(), 'Ada')`, workspaceID, run, markdown); err != nil {
		t.Fatal(err)
	}
	reply := e.post(t, chatMessage{kind: "run", body: "Answered.", thread: root.String(), at: at(1)})
	if _, err := e.d.SQLDB(t).ExecContext(t.Context(), `UPDATE messages SET run_id = $2 WHERE id = $1`, reply.String(), run); err != nil {
		t.Fatal(err)
	}
	return reply
}

func TestTheThreadLayerShowsTheAnswerOfARunMessageCutAndNotOneKeptWithAdmins(t *testing.T) {
	e := newCauseEnv(t)
	prose := strings.Repeat("The payment call is slow. ", 100)
	open := e.post(t, chatMessage{kind: "message", body: "Why is checkout slow?", at: at(0)})
	answered := e.answeredRun(t, open, prose, false)
	kept := e.post(t, chatMessage{kind: "message", body: "Who got paid?", at: at(0)})
	hidden := e.answeredRun(t, kept, "Payroll leak", true)
	cause := e.post(t, chatMessage{kind: "message", body: "and the cart?", thread: open.String(), at: at(2)})
	keptCause := e.post(t, chatMessage{kind: "message", body: "and?", thread: kept.String(), at: at(2)})

	thread, _, err := ReadThread(t.Context(), e.d.Queries(), PlaceRequest{ConversationID: e.conversationID(t), ThreadID: open, CauseID: cause, Before: at(3)})
	if err != nil || len(thread) != 1 || thread[0].ID != answered.String() || thread[0].Body != objects.Cut(prose, chatAnswerCut) {
		t.Errorf("thread = %+v, %v, want the answer prose cut to %d", thread, err, chatAnswerCut)
	}
	thread, _, err = ReadThread(t.Context(), e.d.Queries(), PlaceRequest{ConversationID: e.conversationID(t), ThreadID: kept, CauseID: keptCause, Before: at(3)})
	if err != nil || len(thread) != 1 || thread[0].ID != hidden.String() || thread[0].Body != "Answered." {
		t.Errorf("thread = %+v, %v, want the run message as written", thread, err)
	}
}

func TestTheChatLayerShowsTheAnswerAThreadHangsFromAndTheAnswersOfEarlierTurns(t *testing.T) {
	e := newCauseEnv(t)
	prose := strings.Repeat("Seven services call flagd. ", 110)
	open := e.post(t, chatMessage{kind: "message", body: "Which has the most callers?", at: at(0)})
	answered := e.answeredRun(t, open, prose, false)
	kept := e.post(t, chatMessage{kind: "message", body: "Who got paid?", at: at(0)})
	hidden := e.answeredRun(t, kept, "Payroll leak", true)
	if _, err := e.d.SQLDB(t).ExecContext(t.Context(), `UPDATE messages SET thread_id = NULL WHERE id = ANY($1::uuid[])`, []string{answered.String(), hidden.String()}); err != nil {
		t.Fatal(err)
	}
	for root, want := range map[pgtype.UUID]string{answered: objects.Cut(prose, lastAnswerCut), hidden: "Answered."} {
		chat, err := ReadChat(t.Context(), e.d.Queries(), PlaceRequest{ConversationID: e.conversationID(t), ThreadID: root, Before: at(3)})
		if err != nil || chat.Root == nil || chat.Root.Body != want {
			t.Errorf("root = %+v, %v, want %d characters of the answer", chat.Root, err, len(want))
		}
	}
	chat, err := ReadChat(t.Context(), e.d.Queries(), PlaceRequest{ConversationID: e.conversationID(t), Before: at(3)})
	if err != nil {
		t.Fatal(err)
	}
	bodies := map[string]string{}
	for _, m := range chat.Messages {
		bodies[m.ID] = m.Body
	}
	if bodies[answered.String()] != objects.Cut(prose, chatAnswerCut) || bodies[hidden.String()] != "Answered." {
		t.Errorf("messages = %+v, want the earlier answer cut to %d and not the one kept with admins", chat.Messages, chatAnswerCut)
	}
}

func TestALongQuestionIsCutBeforeTheAnswerAPersonGave(t *testing.T) {
	const answer = "\n\nAda answered on 27 December 2026 at 10:20 UTC:\n> eu-west"
	got := cutKeepingAnswer(strings.Repeat("q", 500)+"\n\n- an option"+answer, 200)
	if len(got) > 200 || !strings.HasPrefix(got, "qqq") || !strings.HasSuffix(got, answer) {
		t.Errorf("cut = %q", got)
	}
	if got := cutKeepingAnswer(strings.Repeat("q", 50)+answer+strings.Repeat("w", 500), 200); len(got) > 200 || !strings.HasPrefix(got, "Ada answered") {
		t.Errorf("a long answer is cut to %q", got)
	}
	if long := strings.Repeat("q", 100) + "\n\n" + strings.Repeat("r", 300); cutKeepingAnswer(long, 200) != objects.Cut(long, 200) {
		t.Error("a body without an answer is cut in another way")
	}
}

func (e *causeEnv) shownCards(t *testing.T, minute int, inThread pgtype.UUID, restricted bool, queries ...string) pgtype.UUID {
	t.Helper()
	prompt := e.post(t, chatMessage{kind: "message", body: "show me", at: at(minute)})
	e.cardsFor(t, prompt, minute, inThread, restricted, queries...)
	return prompt
}

func (e *causeEnv) cardsFor(t *testing.T, prompt pgtype.UUID, minute int, inThread pgtype.UUID, restricted bool, queries ...string) {
	t.Helper()
	var run string
	mustScan(t, e.d, &run, `INSERT INTO runs (workspace_id, conversation_id, message_id, thread_id, kind, intent, input, requested_by_kind, requested_by_id, requested_by_name, origin, state, created_at, finished_at, read_restricted)
VALUES ($1, $2, $3, $4, 'investigate', 'ask', '{}', 'user', gen_random_uuid(), 'Ada', 'agent', 'succeeded', $5, $5::timestamptz + interval '1 second', $6) RETURNING id::text`, workspaceID, e.conversation, prompt.String(), inThread, at(minute), restricted)
	for i, query := range queries {
		if _, err := e.d.SQLDB(t).ExecContext(t.Context(), `INSERT INTO run_outputs (workspace_id, run_id, seq, kind, body)
VALUES ($4, $1, $2, 'result', jsonb_build_object('signal', 'logs', 'datasource_uid', 'loki', 'language', 'logql', 'query', $3::text, 'from', 'F', 'to', 'T', 'summary', '3 lines', 'snapshot', '{"lines":["secret line"]}'::jsonb))`, run, i+1, query, workspaceID); err != nil {
			t.Fatal(err)
		}
	}
}

func (e *causeEnv) shownIn(t *testing.T, thread, cause pgtype.UUID, minute int) string {
	t.Helper()
	chat, err := ReadChat(t.Context(), e.d.Queries(), PlaceRequest{ConversationID: e.conversationID(t), ThreadID: thread, CauseID: cause, Before: at(minute)})
	if err != nil {
		t.Fatal(err)
	}
	var shown []string
	for i, m := range chat.Messages {
		if m.Kind == "run" {
			shown = append(shown, m.Body)
		}
		if i > 0 && m.CreatedAt.Before(chat.Messages[i-1].CreatedAt) {
			t.Errorf("messages are not oldest first: %+v", chat.Messages)
		}
	}
	return strings.Join(shown, "\n")
}

func TestTheChatLayerCarriesTheQueriesOfTheLastCardsShown(t *testing.T) {
	e := newCauseEnv(t)
	e.shownCards(t, 1, pgtype.UUID{}, false, "{old}")
	e.shownCards(t, 2, pgtype.UUID{}, false, "{a}", "{b}")
	e.shownCards(t, 4, pgtype.UUID{}, false)
	cause := e.post(t, chatMessage{kind: "message", body: "only checkout", at: at(5)})
	want := "Showed the user these result cards, which is what \"this\", \"these\" or \"only ...\" in the request means:\n- logs from loki, F to T (3 lines)\n  logql: {a}\n- logs from loki, F to T (3 lines)\n  logql: {b}"
	for name, thread := range map[string]pgtype.UUID{"the main chat": {}, "a thread the request opened": cause} {
		if got := e.shownIn(t, thread, cause, 5); got != want {
			t.Errorf("%s shows %q, want %q", name, got, want)
		}
	}
}

func TestCardsKeptWithAdminsAreNotReplacedByOlderOnes(t *testing.T) {
	e := newCauseEnv(t)
	e.shownCards(t, 1, pgtype.UUID{}, false, "{old}")
	e.shownCards(t, 2, pgtype.UUID{}, true, "{admins}")
	cause := e.post(t, chatMessage{kind: "message", body: "only checkout", at: at(3)})
	if got := e.shownIn(t, pgtype.UUID{}, cause, 3); got != "" {
		t.Errorf("cards = %q, want none", got)
	}
}

func TestTheCardsOfAnotherThreadAreTheLastOnesShownInTheChat(t *testing.T) {
	e := newCauseEnv(t)
	e.shownCards(t, 1, pgtype.UUID{}, false, "{main}")
	root := e.post(t, chatMessage{kind: "message", body: "why?", at: at(2)})
	e.cardsFor(t, root, 2, root, false, "{thread}")
	cause := e.post(t, chatMessage{kind: "message", body: "build a dashboard from this", at: at(3)})
	for name, thread := range map[string]pgtype.UUID{"the main chat": {}, "a thread the request opened": cause} {
		if got := e.shownIn(t, thread, cause, 3); !strings.HasSuffix(got, "{thread}") {
			t.Errorf("%s shows %q, want the cards of the investigation", name, got)
		}
	}
}

func TestARerunsCardsReplaceTheFirstOnes(t *testing.T) {
	e := newCauseEnv(t)
	prompt := e.shownCards(t, 1, pgtype.UUID{}, false, "{first}")
	e.cardsFor(t, prompt, 2, pgtype.UUID{}, false, "{second}")
	cause := e.post(t, chatMessage{kind: "message", body: "only checkout", at: at(3)})
	if got := e.shownIn(t, pgtype.UUID{}, cause, 3); !strings.HasSuffix(got, "{second}") {
		t.Errorf("cards = %q, want those of the second run", got)
	}
}

func TestAThreadTakesItsOwnCardsOrThoseShownBeforeItBegan(t *testing.T) {
	e := newCauseEnv(t)
	e.shownCards(t, 0, pgtype.UUID{}, false, "{before}")
	root := e.post(t, chatMessage{kind: "message", body: "why?", at: at(1)})
	e.shownCards(t, 3, pgtype.UUID{}, false, "{after}")
	cause := e.post(t, chatMessage{kind: "message", body: "only checkout", thread: root.String(), at: at(5)})
	if got := e.shownIn(t, root, cause, 5); !strings.HasSuffix(got, "{before}") {
		t.Errorf("cards = %q, want those shown before the thread began", got)
	}
	e.shownCards(t, 2, root, false, "{thread}")
	if got := e.shownIn(t, root, cause, 5); !strings.HasSuffix(got, "{thread}") {
		t.Errorf("cards = %q, want those of the thread", got)
	}
}
