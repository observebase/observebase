package conversations_test

import (
	"context"
	"net/http"
	"testing"

	"github.com/jackc/pgx/v5/pgtype"

	"github.com/observebase/observebase/internal/auth"
)

type removesAgent struct {
	*switchableA2A
	remove func()
}

func (r removesAgent) MayRunA2A(context.Context, auth.Principal, pgtype.UUID) (bool, error) {
	r.remove()
	return true, nil
}

func TestAnEditRewritesTheMentionsOfAMessageAndDropsTheKeyWhenNoneIsLeft(t *testing.T) {
	t.Parallel()
	w := newWorld(t, false)
	ad := w.user(t, "ad", auth.RoleAdmin)
	pal := w.user(t, "pal", auth.RoleEditor)
	sam := w.user(t, "sam", auth.RoleEditor)
	board := w.dashboard(t, ad, w.general, "Checkout")
	pals, sams := "@[Pal](user:"+pal.ID+")", "@[Sam](user:"+sam.ID+")"
	th := w.open(t, "ad", `{"target":"dashboard:`+board.String()+`","body":"`+pals+` and `+sams+` look"}`)
	if len(th.Message.Mentions) != 2 {
		t.Fatalf("mentions = %+v", th.Message.Mentions)
	}
	stored := func() int {
		return w.count(t, `SELECT coalesce(jsonb_array_length(refs -> 'mentions'), -1) FROM messages WHERE id = $1`, th.Message.ID)
	}
	if got := stored(); got != 2 {
		t.Fatalf("stored mentions = %d, want 2", got)
	}

	rec := w.api.do(t, "ad", "PATCH", "/api/v1/messages/"+th.Message.ID, `{"body":"`+sams+` look"}`)
	wantStatus(t, rec, http.StatusOK)
	if got := decode[opened](t, rec).Message.Mentions; len(got) != 1 || got[0].ID != sam.ID {
		t.Errorf("mentions after removing one = %+v", got)
	}
	if got := stored(); got != 1 {
		t.Errorf("stored mentions after removing one = %d, want 1", got)
	}

	rec = w.api.do(t, "ad", "PATCH", "/api/v1/messages/"+th.Message.ID, `{"body":"look"}`)
	wantStatus(t, rec, http.StatusOK)
	if got := decode[opened](t, rec).Message.Mentions; len(got) != 0 {
		t.Errorf("mentions after removing all = %+v", got)
	}
	if got := stored(); got != -1 {
		t.Errorf("stored mentions after removing all = %d, want the key gone", got)
	}
}

func TestAnA2AAgentDeletedBeforeItsMentionIsRecordedIsAnInvalidMention(t *testing.T) {
	t.Parallel()
	w := newWorld(t, false)
	ed := w.user(t, "ed", auth.RoleEditor)
	board := w.dashboard(t, ed, w.general, "Checkout")
	triage := w.a2aAgent(t, ed, "Triage")
	w.svc.A2AAgentsWith(removesAgent{switchableA2A: &switchableA2A{}, remove: func() {
		w.exec(t, `DELETE FROM agents WHERE id = $1`, triage)
	}})

	rec := w.api.do(t, "ed", "POST", "/api/v1/threads", `{"target":"dashboard:`+board.String()+`","body":"@[Triage](agent:`+triage.String()+`) look"}`)

	wantError(t, rec, http.StatusUnprocessableEntity, "invalid_mention", "")
	if n := w.count(t, `SELECT count(*) FROM messages WHERE body LIKE '%look%'`); n != 0 {
		t.Errorf("a message with the refused mention was written")
	}
}
