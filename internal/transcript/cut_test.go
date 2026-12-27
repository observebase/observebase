package transcript

import (
	"encoding/json"
	"fmt"
	"reflect"
	"strings"
	"testing"
	"time"
)

func text(n int) string { return strings.Repeat("x", n) }

func message(id string, body int, digest string) Message {
	return Message{ID: id, Author: "Dana", Kind: "message", CreatedAt: time.Unix(0, 0).UTC(), Body: text(body), Digest: digest}
}

func digest(n int) Digest { return Digest{ThreadID: "t", Text: text(n), State: "open"} }

func note(n int) Note { return Note{ID: "n", ObservationID: "o", Kind: "text", Text: text(n)} }

func card(n int) Card { return Card{Kind: "dashboard", ID: "d", Title: "t", Text: text(n)} }

func small() RunInput {
	return RunInput{
		Version: Version,
		Layers: Layers{
			Definition: Definition{Kind: "observer", Name: "Observer", Scope: "scope"},
			Cause:      Cause{Kind: "message", Message: message("m", 5, "")},
		},
		Finish: Finish{Result: ResultAnswer, Tool: EndTool},
	}
}

func full() RunInput {
	in := small()
	in.Layers.Thread = []Message{message("a", 2900, ""), message("b", 2900, "")}
	in.Layers.Chat = Chat{Messages: []Message{message("c", 950, ""), message("d", 950, "")}}
	in.Layers.Siblings = []Digest{digest(700), digest(700)}
	in.Layers.References = []Card{card(1200), card(1200)}
	in.Layers.Changes = []string{text(700), text(700)}
	return in
}

func TestTheBudgetsAreTheOneTable(t *testing.T) {
	t.Parallel()
	want := map[Layer]int{
		LayerDefinition: 2500, LayerSubject: 2000, LayerCause: 1500, LayerThread: 6000,
		LayerChat: 4000, LayerSiblings: 1500, LayerReferences: 2500, LayerNotes: 4500, LayerChanges: 1500,
	}
	for l, n := range want {
		if Budget(l) != n {
			t.Errorf("Budget(%s) = %d, want %d", l, Budget(l), n)
		}
	}
	if got, want := CutOrder(), []Layer{LayerChanges, LayerReferences, LayerSiblings, LayerNotes, LayerChat, LayerThread}; !reflect.DeepEqual(got, want) {
		t.Errorf("CutOrder() = %v, want %v", got, want)
	}
}

func TestCutOrderReturnsACopy(t *testing.T) {
	t.Parallel()
	order := CutOrder()
	order[0] = LayerDefinition
	if CutOrder()[0] != LayerChanges {
		t.Fatal("changing the returned order changed the table")
	}
}

func TestEachLayerIsCutToItsOwnBudget(t *testing.T) {
	t.Parallel()
	tests := []struct {
		name  string
		layer Layer
		build func(*RunInput)
		left  func(LeftOut) int
	}{
		{"definition", LayerDefinition, func(in *RunInput) { in.Layers.Definition.Instructions = text(4000) }, func(l LeftOut) int { return l.Definition }},
		{"subject", LayerSubject, func(in *RunInput) { c := card(5000); in.Layers.Subject = &c }, func(l LeftOut) int { return l.Subject }},
		{"cause", LayerCause, func(in *RunInput) { in.Layers.Cause.Message.Body = text(3000) }, func(l LeftOut) int { return l.Cause }},
		{"thread", LayerThread, func(in *RunInput) {
			in.Layers.Thread = []Message{message("a", 4000, ""), message("b", 4000, "")}
		}, func(l LeftOut) int { return l.Thread }},
		{"chat", LayerChat, func(in *RunInput) {
			in.Layers.Chat.Messages = []Message{message("a", 2500, ""), message("b", 2500, "")}
		}, func(l LeftOut) int { return l.Chat }},
		{"siblings", LayerSiblings, func(in *RunInput) {
			in.Layers.Siblings = []Digest{digest(1000), digest(1000)}
		}, func(l LeftOut) int { return l.Siblings }},
		{"references", LayerReferences, func(in *RunInput) {
			in.Layers.References = []Card{card(2000), card(2000)}
		}, func(l LeftOut) int { return l.References }},
		{"notes", LayerNotes, func(in *RunInput) {
			in.Layers.Notes = []Note{note(3000), note(3000)}
		}, func(l LeftOut) int { return l.Notes }},
		{"changes", LayerChanges, func(in *RunInput) {
			in.Layers.Changes = []string{text(1000), text(1000)}
		}, func(l LeftOut) int { return l.Changes }},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			in := small()
			tc.build(&in)
			out := Fit(in, 1<<20)
			if got := LayerSize(out, tc.layer); got > Budget(tc.layer) {
				t.Errorf("size %d is over the budget %d", got, Budget(tc.layer))
			}
			if got := tc.left(out.LeftOut); got != 1 {
				t.Errorf("left out = %d, want 1", got)
			}
		})
	}
}

func TestANoteOverTheBudgetIsLeftOutWholeAndTheOthersStay(t *testing.T) {
	t.Parallel()
	in := small()
	in.Layers.Notes = []Note{note(9000), note(1000), note(500)}
	out := Fit(in, 1<<20)
	if got := out.Layers.Notes; len(got) != 2 || len(got[0].Text) != 1000 || len(got[1].Text) != 500 || out.LeftOut.Notes != 1 {
		t.Errorf("notes = %+v, left out %d", got, out.LeftOut.Notes)
	}
}

func TestLayersOneToThreeAreTrimmedNeverDropped(t *testing.T) {
	t.Parallel()
	in := small()
	in.Layers.Definition.Instructions = text(9000)
	c := card(9000)
	in.Layers.Subject = &c
	in.Layers.Cause.Message.Body = text(9000)
	in.Layers.Cause.ContinueNote = text(9000)
	out := Fit(in, 0)
	ls := out.Layers
	if ls.Definition.Name != "Observer" || ls.Definition.Instructions == "" {
		t.Errorf("definition = %+v", ls.Definition)
	}
	if ls.Subject == nil || ls.Subject.Text == "" || ls.Subject.Title != "t" {
		t.Errorf("subject = %+v", ls.Subject)
	}
	if ls.Cause.Message.Body == "" {
		t.Errorf("cause = %+v", ls.Cause)
	}
	for _, l := range []Layer{LayerDefinition, LayerSubject, LayerCause} {
		if LayerSize(out, l) > Budget(l) {
			t.Errorf("%s size %d is over %d", l, LayerSize(out, l), Budget(l))
		}
	}
}

func TestTheContinueNoteIsTrimmedBeforeTheMessage(t *testing.T) {
	t.Parallel()
	in := small()
	in.Layers.Cause.Message.Body = text(1000)
	in.Layers.Cause.ContinueNote = text(1000)
	out := Fit(in, 1<<20)
	if len(out.Layers.Cause.Message.Body) != 1000 {
		t.Errorf("message body was trimmed to %d", len(out.Layers.Cause.Message.Body))
	}
	if len(out.Layers.Cause.ContinueNote) >= 1000 {
		t.Error("the continue note was not trimmed")
	}
}

func TestCauseRefsAreDroppedOnlyWhenTextCannotMakeRoom(t *testing.T) {
	t.Parallel()
	in := small()
	in.Layers.Cause.Message.Body = text(10)
	for range 100 {
		in.Layers.Cause.Refs = append(in.Layers.Cause.Refs, Ref{Kind: "service", ID: "checkout-service", Name: "checkout-service"})
	}
	out := Fit(in, 1<<20)
	if got := LayerSize(out, LayerCause); got > Budget(LayerCause) {
		t.Errorf("cause size %d is over the budget", got)
	}
	if len(out.Layers.Cause.Refs) == 0 || out.LeftOut.Cause == 0 {
		t.Errorf("refs = %d, left out = %d", len(out.Layers.Cause.Refs), out.LeftOut.Cause)
	}
}

func TestSubjectLinksAreDroppedWhenTextIsGone(t *testing.T) {
	t.Parallel()
	in := small()
	c := Card{Kind: "dashboard", ID: "d", Title: "t", Text: "text"}
	for range 200 {
		c.Links = append(c.Links, Ref{Kind: "panel", ID: "panel-identifier", Name: "a panel with a long name"})
	}
	in.Layers.Subject = &c
	out := Fit(in, 1<<20)
	if got := LayerSize(out, LayerSubject); got > Budget(LayerSubject) {
		t.Errorf("subject size %d is over the budget", got)
	}
	if out.LeftOut.Subject == 0 {
		t.Error("no links were counted as left out")
	}
}

func TestTheTotalCutsChangesFirstThenReferencesSiblingsChatAndThread(t *testing.T) {
	t.Parallel()
	in := full()
	whole := Size(in)
	size := func(l Layer) int { return LayerSize(in, l) }
	changes, references, siblings := size(LayerChanges), size(LayerReferences), size(LayerSiblings)
	chat := size(LayerChat)
	tests := []struct {
		name  string
		total int
		cut   []bool
	}{
		{"nothing", whole, []bool{false, false, false, false, false}},
		{"changes", whole - 1, []bool{true, false, false, false, false}},
		{"references", whole - changes - 1, []bool{true, true, false, false, false}},
		{"siblings", whole - changes - references - 1, []bool{true, true, true, false, false}},
		{"chat", whole - changes - references - siblings - 1, []bool{true, true, true, true, false}},
		{"thread", whole - changes - references - siblings - chat - 1, []bool{true, true, true, true, true}},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			out := Fit(in, tc.total)
			got := []bool{
				out.LeftOut.Changes > 0, out.LeftOut.References > 0, out.LeftOut.Siblings > 0,
				out.LeftOut.Chat > 0, out.LeftOut.Thread > 0,
			}
			if !reflect.DeepEqual(got, tc.cut) {
				t.Errorf("layers cut = %v, want %v", got, tc.cut)
			}
			if Size(out) > tc.total {
				t.Errorf("size %d is over the total %d", Size(out), tc.total)
			}
		})
	}
}

func TestAnEmptyTotalLeavesOnlyLayersOneToThree(t *testing.T) {
	t.Parallel()
	out := Fit(full(), 0)
	for _, l := range CutOrder() {
		if LayerSize(out, l) != 0 {
			t.Errorf("%s still holds %d", l, LayerSize(out, l))
		}
	}
	if out.Layers.Definition.Name == "" || out.Layers.Cause.Message.Body == "" {
		t.Errorf("layers one to three were cut: %+v", out.Layers)
	}
	want := LeftOut{Thread: 2, Chat: 2, Siblings: 2, References: 2, Changes: 2}
	if out.LeftOut != want {
		t.Errorf("left out = %+v, want %+v", out.LeftOut, want)
	}
}

func TestOldestMessagesBecomeDigestsBeforeAnyIsDropped(t *testing.T) {
	t.Parallel()
	in := small()
	in.Layers.Thread = []Message{
		message("a", 3000, "digest a"), message("b", 3000, "digest b"), message("c", 3000, "digest c"),
	}
	in.Layers.Thread[0].Reactions = "👍 3"
	out := Fit(in, 1<<20)
	got := out.Layers.Thread
	if len(got) != 3 || out.LeftOut.Thread != 0 {
		t.Fatalf("thread = %d messages, left out %d", len(got), out.LeftOut.Thread)
	}
	if !got[0].Digested || got[0].Body != "digest a" || got[0].Reactions != "" {
		t.Errorf("first = %+v", got[0])
	}
	if !got[1].Digested || got[1].Body != "digest b" {
		t.Errorf("second = %+v", got[1])
	}
	if got[2].Digested || len(got[2].Body) != 3000 {
		t.Errorf("newest was replaced: %+v", got[2])
	}
}

func TestDigestsStopWhenTheThreadFits(t *testing.T) {
	t.Parallel()
	in := small()
	in.Layers.Thread = []Message{
		message("a", 3000, "digest a"), message("b", 2900, "digest b"), message("c", 100, "digest c"),
	}
	out := Fit(in, 1<<20)
	if got := out.Layers.Thread; !got[0].Digested || got[1].Digested || got[2].Digested {
		t.Errorf("digested = %v %v %v", got[0].Digested, got[1].Digested, got[2].Digested)
	}
}

func TestMessagesWithoutADigestAreDroppedOldestFirst(t *testing.T) {
	t.Parallel()
	in := small()
	in.Layers.Thread = []Message{message("a", 4000, ""), message("b", 4000, ""), message("c", 1000, "")}
	out := Fit(in, 1<<20)
	got := out.Layers.Thread
	if len(got) != 2 || got[0].ID != "b" || got[1].ID != "c" || out.LeftOut.Thread != 1 {
		t.Errorf("thread = %+v, left out %d", got, out.LeftOut.Thread)
	}
}

func TestTheChatLosesMessagesThenDigestsThenItsRoot(t *testing.T) {
	t.Parallel()
	root := message("root", 400, "")
	states := []Chat{
		{Root: &root, Digests: []Digest{digest(400), digest(400)}, Messages: []Message{message("b", 400, "")}},
		{Root: &root, Digests: []Digest{digest(400), digest(400)}},
		{Root: &root, Digests: []Digest{digest(400)}},
		{Root: &root},
		{},
	}
	in := small()
	in.Layers.Chat = Chat{
		Root:     &root,
		Digests:  []Digest{digest(400), digest(400)},
		Messages: []Message{message("a", 400, ""), message("b", 400, "")},
	}
	fixed := Size(in) - LayerSize(in, LayerChat)
	for i, want := range states {
		at := fixed + chatSize(want)
		if got := Fit(in, at).Layers.Chat; !reflect.DeepEqual(got, withEmptyLists(want)) {
			t.Errorf("state %d at %d: chat = %+v", i, at, got)
		}
		if i+1 < len(states) {
			if got := Fit(in, at-1).Layers.Chat; !reflect.DeepEqual(got, withEmptyLists(states[i+1])) {
				t.Errorf("state %d just under %d: chat = %+v", i, at, got)
			}
		}
	}
}

func withEmptyLists(c Chat) Chat {
	c.Digests = nonNil(c.Digests)
	c.Messages = nonNil(c.Messages)
	return c
}

func TestSiblingsReferencesAndChangesLoseTheirLastEntries(t *testing.T) {
	t.Parallel()
	in := small()
	in.Layers.Siblings = []Digest{digest(800), digest(800)}
	in.Layers.References = []Card{card(1500), card(1500)}
	in.Layers.References[0].ID = "first"
	in.Layers.Changes = []string{text(800), text(800)}
	out := Fit(in, 1<<20)
	if len(out.Layers.Siblings) != 1 || len(out.Layers.References) != 1 || len(out.Layers.Changes) != 1 {
		t.Fatalf("kept %d, %d, %d", len(out.Layers.Siblings), len(out.Layers.References), len(out.Layers.Changes))
	}
	if out.Layers.References[0].ID != "first" {
		t.Error("the first reference was dropped")
	}
}

func TestFitAddsToWhatTheBuilderAlreadyLeftOut(t *testing.T) {
	t.Parallel()
	in := small()
	in.LeftOut.Thread = 4
	in.Layers.Thread = []Message{message("a", 4000, ""), message("b", 4000, "")}
	if got := Fit(in, 1<<20).LeftOut.Thread; got != 5 {
		t.Errorf("left out = %d, want 5", got)
	}
}

func TestFitNeverChangesItsInput(t *testing.T) {
	t.Parallel()
	in := full()
	root := message("root", 100, "")
	in.Layers.Chat.Root = &root
	c := card(5000)
	in.Layers.Subject = &c
	in.Layers.Thread[0].Digest = "digest"
	before, err := json.Marshal(in)
	if err != nil {
		t.Fatal(err)
	}
	size, body, digested := Size(in), in.Layers.Thread[0].Body, in.Layers.Thread[0].Digested
	Fit(in, 0)
	after, err := json.Marshal(in)
	if err != nil {
		t.Fatal(err)
	}
	if string(before) != string(after) || Size(in) != size || in.Layers.Thread[0].Body != body || in.Layers.Thread[0].Digested != digested {
		t.Error("Fit changed its input")
	}
}

func TestAnEmptyRunInputHasNoNullLayers(t *testing.T) {
	t.Parallel()
	raw, err := json.Marshal(Fit(RunInput{Version: Version}, DefaultTotal))
	if err != nil {
		t.Fatal(err)
	}
	var got struct {
		Layers map[string]json.RawMessage `json:"layers"`
	}
	if err := json.Unmarshal(raw, &got); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"thread", "siblings", "references", "changes"} {
		if string(got.Layers[name]) != "[]" {
			t.Errorf("%s = %s, want []", name, got.Layers[name])
		}
	}
	if !strings.Contains(string(got.Layers["chat"]), `"digests":[]`) || !strings.Contains(string(got.Layers["chat"]), `"messages":[]`) {
		t.Errorf("chat = %s", got.Layers["chat"])
	}
	if string(got.Layers["subject"]) != "null" {
		t.Errorf("subject = %s, want null", got.Layers["subject"])
	}
}

func TestTheDefaultTotalHoldsLayersOneToThreeAndAShareOfTheRest(t *testing.T) {
	t.Parallel()
	fixed := Budget(LayerDefinition) + Budget(LayerSubject) + Budget(LayerCause)
	var rest int
	for _, l := range CutOrder() {
		rest += Budget(l)
	}
	if DefaultTotal < fixed || DefaultTotal >= fixed+rest {
		t.Errorf("DefaultTotal %d must sit between %d and %d", DefaultTotal, fixed, fixed+rest)
	}
}

func uuidRefs(n int) []Ref {
	refs := make([]Ref, n)
	for i := range refs {
		id := fmt.Sprintf("6f1c7c52-1f3e-4a77-9a50-%012d", i)
		refs[i] = Ref{Kind: "dashboard", ID: id, ParentID: id, Name: "Checkout latency"}
	}
	return refs
}

func TestManyRefsNeverEmptyTheQuestion(t *testing.T) {
	t.Parallel()
	in := small()
	in.Layers.Cause.Message.Body = text(700)
	in.Layers.Cause.Refs = uuidRefs(20)
	out := Fit(in, 1<<20)
	c := out.Layers.Cause
	if len(c.Message.Body) != 700 {
		t.Errorf("the question was cut to %d", len(c.Message.Body))
	}
	if len(c.Refs) == 0 || len(c.Refs) == 20 || LayerSize(out, LayerCause) > Budget(LayerCause) {
		t.Errorf("%d refs, size %d", len(c.Refs), LayerSize(out, LayerCause))
	}
	if out.LeftOut.Cause != 20-len(c.Refs) {
		t.Errorf("left out = %d", out.LeftOut.Cause)
	}
}

func TestALongQuestionKeepsAtLeastHalfTheLayerBesideManyRefs(t *testing.T) {
	t.Parallel()
	in := small()
	in.Layers.Cause.Message.Body = text(5000)
	in.Layers.Cause.Refs = uuidRefs(20)
	out := Fit(in, 1<<20)
	if got := len(out.Layers.Cause.Message.Body); got < Budget(LayerCause)/2 {
		t.Errorf("the question keeps %d bytes", got)
	}
	if LayerSize(out, LayerCause) > Budget(LayerCause) {
		t.Errorf("size %d is over the budget", LayerSize(out, LayerCause))
	}
}

func TestManyLinksNeverEmptyTheCard(t *testing.T) {
	t.Parallel()
	in := small()
	c := card(5000)
	c.Links = append(c.Links, uuidRefs(20)...)
	in.Layers.Subject = &c
	out := Fit(in, 1<<20)
	got := out.Layers.Subject
	if len(got.Text) < Budget(LayerSubject)/2-len(got.Title) {
		t.Errorf("the card text keeps %d bytes", len(got.Text))
	}
	if LayerSize(out, LayerSubject) > Budget(LayerSubject) {
		t.Errorf("size %d is over the budget", LayerSize(out, LayerSubject))
	}
	if len(got.Links) == 20 || out.LeftOut.Subject == 0 {
		t.Errorf("%d links kept, left out %d", len(got.Links), out.LeftOut.Subject)
	}
}

func TestAWakeIsCappedFieldByField(t *testing.T) {
	t.Parallel()
	in := small()
	in.Layers.Cause.Wake = &Wake{Trigger: text(3000), Rule: text(3000), Value: text(3000)}
	in.Layers.Cause.Pointer.Anchor = json.RawMessage(`"` + text(3000) + `"`)
	in.Layers.Definition.Name = text(3000)
	out := Fit(in, 0)
	c := out.Layers.Cause
	if len(c.Wake.Value) > maxWakeValue || len(c.Wake.Trigger) > maxWakeTrigger || len(c.Wake.Rule) > maxWakeRule {
		t.Errorf("wake = %d, %d, %d", len(c.Wake.Trigger), len(c.Wake.Rule), len(c.Wake.Value))
	}
	if c.Pointer.Anchor != nil {
		t.Errorf("the oversized anchor was kept: %d bytes", len(c.Pointer.Anchor))
	}
	if len(out.Layers.Definition.Name) > maxName {
		t.Errorf("name = %d", len(out.Layers.Definition.Name))
	}
	for _, l := range []Layer{LayerDefinition, LayerCause} {
		if LayerSize(out, l) > Budget(l) {
			t.Errorf("%s size %d is over %d", l, LayerSize(out, l), Budget(l))
		}
	}
	if out.LeftOut.Cause != 4 || out.LeftOut.Definition != 1 {
		t.Errorf("left out = %+v", out.LeftOut)
	}
}

func TestSizesCountIdsAndFraming(t *testing.T) {
	t.Parallel()
	m := Message{ID: "id", Author: "a", Body: "b", Reactions: "r"}
	if got, want := messageSize(m), 2+1+1+1+messageFraming+reactionsFraming; got != want {
		t.Errorf("messageSize = %d, want %d", got, want)
	}
	m.Digested = true
	if got, want := messageSize(m), 2+1+1+1+messageFraming+reactionsFraming+digestedFraming; got != want {
		t.Errorf("digested messageSize = %d, want %d", got, want)
	}
	if got, want := digestSize(Digest{ThreadID: "t1", Text: "x", State: "s", ResultKind: "r", Title: "t"}), 2+1+1+1+1+digestFraming; got != want {
		t.Errorf("digestSize = %d, want %d", got, want)
	}
}

func TestAnAnchorCountsWithoutItsWhitespace(t *testing.T) {
	t.Parallel()
	if got := anchorSize(json.RawMessage("{\n  \"kind\": \"time\"\n}")); got != len(`{"kind":"time"}`) {
		t.Errorf("anchorSize = %d", got)
	}
	if got := anchorSize(json.RawMessage("{broken")); got != len("{broken") {
		t.Errorf("anchorSize of broken JSON = %d", got)
	}
}
