package conversations_test

import (
	"testing"

	"github.com/observebase/observebase/internal/auth"
)

func TestAMentionRunTakesItsConversationMessageAndThreadFromTheMessageThatAskedIt(t *testing.T) {
	t.Parallel()
	w := newWorld(t, true)
	ed := w.user(t, "ed", auth.RoleEditor)
	board := w.dashboard(t, ed, w.general, "Checkout")
	first := w.open(t, "ed", `{"target":"dashboard:`+board.String()+`","body":"@observer why is it slow?"}`)
	second := w.reply(t, "ed", first.Thread.ID, `{"to":"agent","body":"and since when?"}`)
	if first.Message.Run == nil || second.Message.Run == nil {
		t.Fatalf("runs = %+v %+v", first.Message.Run, second.Message.Run)
	}
	root := w.text(t, `SELECT id::text FROM messages WHERE id = $1 AND thread_id IS NULL`, first.Thread.ID)

	for _, tc := range []struct{ name, run, message string }{
		{"the root", first.Message.Run.ID, first.Message.ID},
		{"a reply", second.Message.Run.ID, second.Message.ID},
	} {
		got := w.text(t, `SELECT concat_ws('|', r.conversation_id = m.conversation_id, r.message_id::text, r.thread_id::text, c.visibility)
			FROM runs r JOIN messages m ON m.id = r.message_id JOIN conversations c ON c.id = r.conversation_id WHERE r.id = $1`, tc.run)
		if want := "t|" + tc.message + "|" + root + "|shared"; got != want {
			t.Errorf("%s: run is placed at %s, want %s", tc.name, got, want)
		}
	}
}
