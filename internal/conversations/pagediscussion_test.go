package conversations_test

import (
	"net/http"
	"net/http/httptest"
	"slices"
	"strconv"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgtype"

	"github.com/observebase/observebase/internal/auth"
	"github.com/observebase/observebase/internal/transcript"
)

func (w *world) pageRoot(t *testing.T, by auth.Principal, observation pgtype.UUID) string {
	t.Helper()
	chat := w.uuid(t, `INSERT INTO conversations (workspace_id, subject_kind, observation_id, visibility) VALUES (`+workspaceLiteral+`, 'observation', $1, 'shared') RETURNING id`, observation)
	return w.uuid(t, `INSERT INTO messages (workspace_id, conversation_id, kind, author_kind, author_id, author_name, body) VALUES (`+workspaceLiteral+`, $1, 'page', 'user', $2, $3, '') RETURNING id`, chat, by.ID, by.Name).String()
}

func TestEachMainMessageOnAnObservationStartsItsOwnThread(t *testing.T) {
	t.Parallel()
	w := newWorld(t, false)
	ed := w.user(t, "ed", auth.RoleEditor)
	observation := w.observation(t, ed, w.general, "Outage")
	target := `{"target":"observation:` + observation.String() + `","body":`

	first := w.open(t, "ed", target+`"who is on this?"}`)
	second := w.open(t, "ed", target+`"checkout is back"}`)

	if first.Thread.ID == second.Thread.ID {
		t.Fatalf("both main messages are in thread %s", first.Thread.ID)
	}
	for _, sent := range []opened{first, second} {
		if sent.Message.ID != sent.Thread.ID || !slices.Contains(sent.Thread.AllowedActions, "resolve") {
			t.Errorf("a main message = %+v %+v, want the root of a thread that can be resolved", sent.Thread, sent.Message)
		}
	}
	reply := w.reply(t, "ed", first.Thread.ID, `{"body":"me"}`)
	if reply.Thread.ID != first.Thread.ID {
		t.Errorf("the reply went to thread %s, want %s", reply.Thread.ID, first.Thread.ID)
	}

	wantStatus(t, w.api.do(t, "ed", http.MethodDelete, "/api/v1/messages/"+second.Message.ID, ""), http.StatusNoContent)
	left := w.list(t, "ed", "target=observation:"+observation.String())
	if len(left.Threads) != 1 || len(left.Messages) != 2 {
		t.Errorf("after deleting the second message = %d threads and %d messages, want the first thread with its reply", len(left.Threads), len(left.Messages))
	}
}

func TestConcurrentFirstPostsOnAnObservationEachStartAThread(t *testing.T) {
	t.Parallel()
	w := newWorld(t, false)
	ed := w.user(t, "ed", auth.RoleEditor)
	w.user(t, "co", auth.RoleCommenter)
	observation := w.observation(t, ed, w.general, "Outage")

	recs := make([]*httptest.ResponseRecorder, 4)
	var wg sync.WaitGroup
	for i := range recs {
		wg.Go(func() {
			recs[i] = w.api.do(t, []string{"ed", "co"}[i%2], http.MethodPost, "/api/v1/threads", `{"target":"observation:`+observation.String()+`","body":"first `+strconv.Itoa(i)+`"}`)
		})
	}
	wg.Wait()

	threads := map[string]bool{}
	for _, rec := range recs {
		wantStatus(t, rec, http.StatusCreated)
		threads[decode[opened](t, rec).Thread.ID] = true
	}
	if len(threads) != len(recs) {
		t.Errorf("%d first posts made %d threads", len(recs), len(threads))
	}
	if n := w.count(t, `SELECT count(*) FROM conversations WHERE observation_id = $1 AND visibility = 'shared'`, observation); n != 1 {
		t.Errorf("shared conversations of the observation = %d, want 1", n)
	}
}

func TestAnOldPageDiscussionStillReadsAndTakesRepliesWhileNewMessagesStartThreads(t *testing.T) {
	t.Parallel()
	w := newWorld(t, false)
	ed := w.user(t, "ed", auth.RoleEditor)
	observation := w.observation(t, ed, w.general, "Outage")
	root := w.pageRoot(t, ed, observation)

	reply := w.reply(t, "ed", root, `{"body":"still here"}`)
	if reply.Thread.ID != root {
		t.Errorf("the reply went to thread %s, want the page discussion %s", reply.Thread.ID, root)
	}
	fresh := w.open(t, "ed", `{"target":"observation:`+observation.String()+`","body":"a new topic"}`)
	if fresh.Thread.ID == root {
		t.Error("a new main message joined the old page discussion")
	}
	if all := w.list(t, "ed", "target=observation:"+observation.String()); len(all.Threads) != 2 || len(all.Messages) != 2 {
		t.Errorf("the discussion lists %d threads and %d messages, want 2 and 2", len(all.Threads), len(all.Messages))
	}
}

func TestDeletingThePageRootDeletesItsDiscussion(t *testing.T) {
	t.Parallel()
	w := newWorld(t, false)
	ed := w.user(t, "ed", auth.RoleEditor)
	page := w.pageRoot(t, ed, w.observation(t, ed, w.general, "Outage"))
	w.reply(t, "ed", page, `{"body":"who is on this?"}`)
	w.reply(t, "ed", page, `{"body":"me"}`)
	root := id(t, page)
	if n := w.count(t, `SELECT count(*) FROM messages WHERE id = $1 OR thread_id = $1`, root); n != 3 {
		t.Fatalf("the page root and its messages = %d, want 3", n)
	}

	if err := w.db.Queries().DeleteThreadMessages(t.Context(), root); err != nil {
		t.Fatal(err)
	}
	if n := w.count(t, `SELECT count(*) FROM messages WHERE id = $1 OR thread_id = $1`, root); n != 0 {
		t.Errorf("messages left of the page discussion = %d, want 0", n)
	}
}

func TestAnAgentAskedInANewMainMessageReadsTheOtherThreadsOfTheDiscussion(t *testing.T) {
	t.Parallel()
	w := newWorld(t, true)
	ed := w.user(t, "ed", auth.RoleEditor)
	observation := w.observation(t, ed, w.general, "Outage")
	target := `{"target":"observation:` + observation.String() + `","body":`
	said := w.open(t, "ed", target+`"We rolled back checkout at 14:02"}`)
	before := w.open(t, "ed", target+`"@observer what broke?"}`)
	if before.Message.Run == nil {
		t.Fatalf("no run: %+v", before.Message)
	}
	run := id(t, before.Message.Run.ID)
	w.saveAnswer(t, run, ed, "Redis ran out of memory", "Redis eviction")
	w.exec(t, `UPDATE runs SET state = 'succeeded', finished_at = now() WHERE id = $1`, run)
	w.ended(t, run)

	asked := w.open(t, "ed", target+`"@observer is it over?"}`)

	root := w.rootOf(t, asked.Thread.ID)
	chat, err := transcript.ReadChat(ctxAs(t, ed), w.db.Queries(), transcript.PlaceRequest{ConversationID: w.conversationOf(t, root), ThreadID: root, CauseID: root, Before: time.Now().Add(time.Minute)})
	if err != nil {
		t.Fatal(err)
	}
	if len(chat.Digests) != 2 {
		t.Fatalf("digests = %+v, want the two earlier threads", chat.Digests)
	}
	if d := chat.Digests[0]; d.ThreadID != said.Thread.ID || d.Text != "We rolled back checkout at 14:02" {
		t.Errorf("the digest of a message nobody answered = %+v", d)
	}
	if d := chat.Digests[1]; d.ThreadID != before.Thread.ID || d.Title != "Redis ran out of memory" || d.LeadingCause != "Redis eviction" {
		t.Errorf("the digest of an answered thread = %+v", d)
	}
}
