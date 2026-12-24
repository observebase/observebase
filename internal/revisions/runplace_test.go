package revisions

import (
	"testing"

	"github.com/jackc/pgx/v5/pgtype"

	"github.com/observebase/observebase/internal/auth"
)

func placeUUID(b byte) pgtype.UUID {
	return pgtype.UUID{Bytes: [16]byte{b}, Valid: true}
}

func TestARunNamesItsMessageAndThreadOnlyToWhoReadsTheChat(t *testing.T) {
	t.Parallel()
	requester := placeUUID(1)
	row := Run{
		RequestedByKind: string(auth.KindUser),
		RequestedByID:   requester,
		ChatID:          placeUUID(2),
		MessageID:       placeUUID(3),
		ThreadID:        placeUUID(4),
	}
	reader := auth.Principal{Kind: auth.KindUser, ID: requester.String(), Role: auth.RoleEditor}
	other := auth.Principal{Kind: auth.KindUser, ID: placeUUID(9).String(), Role: auth.RoleEditor}
	admin := auth.Principal{Kind: auth.KindUser, ID: placeUUID(8).String(), Role: auth.RoleSuperuser}

	for _, tc := range []struct {
		name   string
		caller auth.Principal
		shown  bool
	}{
		{"requester", reader, true},
		{"admin", admin, true},
		{"another user", other, false},
	} {
		chat, message, thread := placeShownTo(row, tc.caller)
		if !tc.shown {
			if chat != nil || message != nil || thread != nil {
				t.Errorf("%s: got chat %v message %v thread %v, want none", tc.name, chat, message, thread)
			}
			continue
		}
		if chat == nil || *chat != row.ChatID.String() || message == nil || *message != row.MessageID.String() || thread == nil || *thread != row.ThreadID.String() {
			t.Errorf("%s: got chat %v message %v thread %v, want the run's own ids", tc.name, chat, message, thread)
		}
	}
}

func TestARunOutsideAThreadHasNoThreadId(t *testing.T) {
	t.Parallel()
	requester := placeUUID(1)
	row := Run{RequestedByKind: string(auth.KindUser), RequestedByID: requester, ChatID: placeUUID(2)}
	caller := auth.Principal{Kind: auth.KindUser, ID: requester.String(), Role: auth.RoleEditor}
	chat, message, thread := placeShownTo(row, caller)
	if chat == nil || message != nil || thread != nil {
		t.Errorf("got chat %v message %v thread %v, want the chat alone", chat, message, thread)
	}
}
