package conversations_test

import (
	"encoding/json"
	"testing"

	"github.com/observebase/observebase/internal/auth"
	"github.com/observebase/observebase/internal/observations"
)

func TestOnlyAQuestionInAPagesDiscussionLetsItsRunEditTheBlocks(t *testing.T) {
	t.Parallel()
	w := newWorld(t, true)
	ed := w.user(t, "ed", auth.RoleEditor)
	co := w.user(t, "co", auth.RoleCommenter)
	o, err := w.obs.Create(ctxAs(t, ed), ed, observations.CreateInput{FolderID: w.general, Title: "Outage", Blocks: []observations.BlockInput{
		{Kind: observations.KindText, Body: json.RawMessage(`{"markdown":"checkout failed"}`)},
	}})
	if err != nil {
		t.Fatal(err)
	}
	block := o.Blocks[0].ID
	page := `{"target":"observation:` + o.ID + `",`
	discussion := w.open(t, "ed", page+`"body":"@observer correct the first line"}`)
	onBlock := w.open(t, "ed", page+`"block_id":"`+block+`","body":"@observer correct this"}`)
	onWords := w.open(t, "ed", page+`"block_id":"`+block+`","anchor":{"kind":"text","pos":{"x":0.5,"y":0.5},"quote":"checkout"},"body":"@observer correct this"}`)
	for _, tc := range []struct {
		name string
		by   auth.Principal
		run  string
		want bool
	}{
		{"the discussion", ed, discussion.Message.Run.ID, true},
		{"a reply in the discussion", ed, w.reply(t, "ed", discussion.Thread.ID, `{"body":"and the second"}`).Message.Run.ID, true},
		{"a commenter in the discussion", co, w.reply(t, "co", discussion.Thread.ID, `{"body":"and the third"}`).Message.Run.ID, false},
		{"a comment on a block", ed, onBlock.Message.Run.ID, false},
		{"a comment on words", ed, onWords.Message.Run.ID, false},
		{"a reply in a comment on words", ed, w.reply(t, "ed", onWords.Thread.ID, `{"body":"go on"}`).Message.Run.ID, false},
	} {
		w.exec(t, `UPDATE runs SET input = input || '{"origin":"web"}' WHERE id = $1`, id(t, tc.run))
		if may, err := w.obs.RunMayEditBlock(ctxAs(t, tc.by), tc.by, id(t, tc.run), id(t, block)); err != nil || may != tc.want {
			t.Errorf("a run asked in %s may edit = %v, %v, want %v", tc.name, may, err, tc.want)
		}
	}
}
