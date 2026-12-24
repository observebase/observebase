package transcript

import (
	"context"
	"errors"
	"testing"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/observebase/observebase/internal/activity"
	"github.com/observebase/observebase/internal/db/dbsqlc"
)

type failingWrites struct{}

func (failingWrites) MoveAgentBookmark(context.Context, dbsqlc.MoveAgentBookmarkParams) error {
	return errRead
}

func (failingWrites) MoveConversationBookmark(context.Context, dbsqlc.MoveConversationBookmarkParams) error {
	return errRead
}

func TestABookmarkMovesOnlyWhereItCanBeWritten(t *testing.T) {
	t.Parallel()
	id := "11111111-1111-4111-8111-111111111111"
	for name, b := range map[string]Bookmark{"agent": {Agent: id, Xid: 9}, "chat": {Conversation: id, Xid: 9}} {
		if err := MoveBookmark(t.Context(), failingWrites{}, b); !errors.Is(err, errRead) {
			t.Errorf("%s: %v", name, err)
		}
	}
	for name, b := range map[string]Bookmark{"agent": {Agent: "nope"}, "chat": {Conversation: "nope"}} {
		if err := MoveBookmark(t.Context(), failingWrites{}, b); err == nil || errors.Is(err, errRead) {
			t.Errorf("%s with a malformed id: %v", name, err)
		}
	}
}

func TestARunWithNoAgentAndNoChatKeepsNoBookmark(t *testing.T) {
	t.Parallel()
	at := activity.At(5, 2)
	if b := bookmarkAt(Source{}, KindObserver, at); b != nil {
		t.Errorf("an observer run in no chat = %+v", b)
	}
	if b := bookmarkAt(Source{ConversationID: pgtype.UUID{Valid: true}}, KindCustomAgent, at); b != nil {
		t.Errorf("an agent run with no agent row = %+v", b)
	}
}

type recordedWrites struct{ moved []pgtype.UUID }

func (r *recordedWrites) MoveAgentBookmark(_ context.Context, arg dbsqlc.MoveAgentBookmarkParams) error {
	r.moved = append(r.moved, arg.ID)
	return nil
}

func (r *recordedWrites) MoveConversationBookmark(_ context.Context, arg dbsqlc.MoveConversationBookmarkParams) error {
	r.moved = append(r.moved, arg.ID)
	return nil
}

func TestABookmarkMovesTheRowItNames(t *testing.T) {
	t.Parallel()
	id := "11111111-1111-4111-8111-111111111111"
	w := &recordedWrites{}
	for _, b := range []Bookmark{{Agent: id, Xid: 9}, {Conversation: id, Xid: 9}} {
		if err := MoveBookmark(t.Context(), w, b); err != nil {
			t.Fatal(err)
		}
	}
	if len(w.moved) != 2 || w.moved[0] != w.moved[1] || !w.moved[0].Valid {
		t.Errorf("moved %v", w.moved)
	}
}

type rowlessReads struct{ Reads }

func (rowlessReads) GetAgentBookmark(context.Context, pgtype.UUID) (dbsqlc.GetAgentBookmarkRow, error) {
	return dbsqlc.GetAgentBookmarkRow{}, pgx.ErrNoRows
}

func (rowlessReads) GetConversationBookmark(context.Context, pgtype.UUID) (dbsqlc.GetConversationBookmarkRow, error) {
	return dbsqlc.GetConversationBookmarkRow{}, pgx.ErrNoRows
}

func (rowlessReads) GetTranscriptSubject(context.Context, pgtype.UUID) (dbsqlc.GetTranscriptSubjectRow, error) {
	return dbsqlc.GetTranscriptSubjectRow{}, errRead
}

func TestARunWhoseBookmarkRowIsGoneReadsFromTheStartAndKeepsNone(t *testing.T) {
	t.Parallel()
	for _, kind := range []string{KindObserver, KindCustomAgent} {
		at, owned, err := bookmark(t.Context(), rowlessReads{}, Source{}, kind)
		if err != nil || owned || at != (activity.Position{}) {
			t.Errorf("%s: %+v, owned %v, %v", kind, at, owned, err)
		}
	}
	if _, err := sharedChatAgent(t.Context(), rowlessReads{}, pgtype.UUID{}); !errors.Is(err, errRead) {
		t.Errorf("a failed subject read: %v", err)
	}
}
