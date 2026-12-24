package conversations_test

import (
	"net/http"
	"net/http/httptest"
	"strconv"
	"sync"
	"testing"

	"github.com/observebase/observebase/internal/auth"
)

func TestConcurrentFirstPostsOnAnObservationShareOnePageRoot(t *testing.T) {
	t.Parallel()
	w := newWorld(t, false)
	ed := w.user(t, "ed", auth.RoleEditor)
	observation := w.observation(t, ed, w.general, "Outage")

	recs := make([]*httptest.ResponseRecorder, 4)
	var wg sync.WaitGroup
	for i := range recs {
		wg.Go(func() {
			recs[i] = w.api.do(t, "ed", http.MethodPost, "/api/v1/threads", `{"target":"observation:`+observation.String()+`","body":"first `+strconv.Itoa(i)+`"}`)
		})
	}
	wg.Wait()

	threads := map[string]bool{}
	for _, rec := range recs {
		wantStatus(t, rec, http.StatusCreated)
		threads[decode[opened](t, rec).Thread.ID] = true
	}
	if len(threads) != 1 {
		t.Fatalf("the first posts landed in %d threads, want one", len(threads))
	}
	pages := `SELECT count(*) FROM messages m JOIN conversations c ON c.id = m.conversation_id WHERE c.observation_id = $1 AND m.kind = 'page'`
	if n := w.count(t, pages, observation); n != 1 {
		t.Errorf("page roots = %d, want 1", n)
	}
	for thread := range threads {
		if n := w.count(t, `SELECT count(*) FROM messages WHERE thread_id = $1 AND kind = 'message'`, id(t, thread)); n != len(recs) {
			t.Errorf("messages in the page discussion = %d, want %d", n, len(recs))
		}
	}
}

func TestDeletingThePageRootDeletesItsDiscussion(t *testing.T) {
	t.Parallel()
	w := newWorld(t, false)
	ed := w.user(t, "ed", auth.RoleEditor)
	observation := w.observation(t, ed, w.general, "Outage")
	page := w.open(t, "ed", `{"target":"observation:`+observation.String()+`","body":"who is on this?"}`)
	w.reply(t, "ed", page.Thread.ID, `{"body":"me"}`)
	root := id(t, page.Thread.ID)
	if n := w.count(t, `SELECT count(*) FROM messages WHERE id = $1 OR thread_id = $1`, root); n != 3 {
		t.Fatalf("the page root and its messages = %d, want 3", n)
	}

	if err := w.db.Queries().DeleteThreadMessages(t.Context(), root); err != nil {
		t.Fatal(err)
	}
	if n := w.count(t, `SELECT count(*) FROM messages WHERE id = $1 OR thread_id = $1`, root); n != 0 {
		t.Errorf("messages left of the page discussion = %d, want 0", n)
	}
	again := w.open(t, "ed", `{"target":"observation:`+observation.String()+`","body":"anyone?"}`)
	if again.Thread.ID == page.Thread.ID {
		t.Errorf("the next post reused the deleted page root %s", again.Thread.ID)
	}
}
