package conversations_test

import (
	"net/http"
	"testing"
	"time"

	"github.com/observebase/observebase/internal/auth"
	"github.com/observebase/observebase/internal/httpapi"
)

func TestAThreadIsReadAsItsOwnMessagesOldestFirst(t *testing.T) {
	t.Parallel()
	w := newWorld(t, false)
	ada := w.user(t, "Ada", auth.RoleEditor)
	w.user(t, "Vi", auth.RoleViewer)
	board := w.dashboard(t, ada, w.general, "Checkout")
	first := w.open(t, "Ada", `{"target":"dashboard:`+board.String()+`","body":"Looks off"}`)
	w.open(t, "Ada", `{"target":"dashboard:`+board.String()+`","body":"Another thing"}`)
	w.reply(t, "Ada", first.Thread.ID, `{"body":"Still off"}`)
	last := w.reply(t, "Ada", first.Thread.ID, `{"body":"Fixed now"}`)
	path := "/api/v1/threads/" + first.Thread.ID + "/messages"

	rec := w.api.do(t, "Vi", http.MethodGet, path+"?limit=2", "")
	wantStatus(t, rec, http.StatusOK)
	one := decode[page](t, rec)
	if len(one.Threads) != 1 || len(one.Messages) != 2 || one.Messages[0].Body != "Looks off" || one.Messages[1].Body != "Still off" || one.NextCursor == nil || one.CanComment {
		t.Fatalf("first page = %s", rec.Body)
	}
	rec = w.api.do(t, "Vi", http.MethodGet, path+"?limit=2&cursor="+*one.NextCursor, "")
	two := decode[page](t, rec)
	if len(two.Messages) != 1 || two.Messages[0].Body != "Fixed now" || two.NextCursor != nil {
		t.Fatalf("second page = %s", rec.Body)
	}

	root := w.uuid(t, `SELECT id FROM messages WHERE id = $1 AND thread_id IS NULL`, id(t, first.Thread.ID))
	for _, by := range []string{root.String(), last.Message.ID} {
		rec = w.api.do(t, "Ada", http.MethodGet, "/api/v1/threads/"+by+"/messages", "")
		if got := decode[page](t, rec); len(got.Messages) != 3 || !got.CanComment {
			t.Errorf("read by %s = %s", by, rec.Body)
		}
	}

	past := httpapi.EncodeTimeCursor(time.Now().Add(time.Hour), root.String())
	rec = w.api.do(t, "Vi", http.MethodGet, path+"?cursor="+past, "")
	if got := decode[page](t, rec); len(got.Threads) != 1 || len(got.Messages) != 0 || got.NextCursor != nil {
		t.Errorf("past the last message = %s", rec.Body)
	}
	wantStatus(t, w.api.do(t, "Vi", http.MethodGet, path+"?cursor=nope", ""), http.StatusBadRequest)
	wantStatus(t, w.api.do(t, "Vi", http.MethodGet, path+"?limit=0", ""), http.StatusBadRequest)
	wantStatus(t, w.api.do(t, "Vi", http.MethodGet, "/api/v1/threads/nope/messages", ""), http.StatusBadRequest)
}
