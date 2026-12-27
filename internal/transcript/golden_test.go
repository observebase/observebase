package transcript

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"
)

var goldenDir = os.DirFS("../../spec/examples/run_input")

func goldens(t *testing.T) []string {
	t.Helper()
	files, err := fs.Glob(goldenDir, "*.json")
	if err != nil || len(files) == 0 {
		t.Fatalf("no goldens: %v", err)
	}
	return files
}

func canonical(t *testing.T, raw []byte) any {
	t.Helper()
	var v any
	if err := json.Unmarshal(raw, &v); err != nil {
		t.Fatal(err)
	}
	return v
}

func TestEveryGoldenRoundTripsThroughRunInput(t *testing.T) {
	t.Parallel()
	for _, file := range goldens(t) {
		t.Run(file, func(t *testing.T) {
			t.Parallel()
			raw, err := fs.ReadFile(goldenDir, file)
			if err != nil {
				t.Fatal(err)
			}
			var in RunInput
			dec := json.NewDecoder(bytes.NewReader(raw))
			dec.DisallowUnknownFields()
			if err := dec.Decode(&in); err != nil {
				t.Fatal(err)
			}
			if in.Version != Version {
				t.Errorf("version = %q", in.Version)
			}
			again, err := json.Marshal(in)
			if err != nil {
				t.Fatal(err)
			}
			if !reflect.DeepEqual(canonical(t, raw), canonical(t, again)) {
				t.Errorf("the golden changed on a round trip:\n%s", again)
			}
			if fitted, err := json.Marshal(Fit(in, 1<<20)); err != nil || !reflect.DeepEqual(canonical(t, raw), canonical(t, fitted)) {
				t.Errorf("the golden is not a fixed point of Fit: %v\n%s", err, fitted)
			}
		})
	}
}

func TestTheOverBudgetThreadMatchesItsGolden(t *testing.T) {
	t.Parallel()
	raw, err := fs.ReadFile(goldenDir, "thread-over-budget.json")
	if err != nil {
		t.Fatal(err)
	}
	var want RunInput
	if err := json.Unmarshal(raw, &want); err != nil {
		t.Fatal(err)
	}
	in := want
	in.LeftOut.Thread = 3
	first := Message{
		ID: "4e6a8c0e-2d3f-4a5b-97c9-0a2c4e6a8c2b", Author: "Dana Rao", Kind: "message",
		CreatedAt: time.Date(2026, 12, 1, 11, 50, 0, 0, time.UTC),
		Body:      strings.Repeat("x", 6100), Digest: "the first message, shortened to its digest",
	}
	in.Layers.Thread = []Message{first, want.Layers.Thread[1]}
	got, err := json.Marshal(Fit(in, 1<<20))
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(canonical(t, raw), canonical(t, got)) {
		t.Errorf("Fit = %s", got)
	}
}

func id(kind string, n int) string {
	return fmt.Sprintf("%s%04d-0000-4f6c-8c0e-2a7f0f6f9a11", kind[:4], n)
}

func sentence(n int, seed string) string {
	return strings.TrimSpace(strings.Repeat(seed+" ", n/len(seed)+1))[:n]
}

func atBudget() RunInput {
	at := time.Date(2026, 12, 1, 9, 0, 0, 0, time.UTC)
	msg := func(n int, body int) Message {
		m := Message{
			ID: id("mess", n), Author: []string{"Dana Rao", "Lee Park", "Observer"}[n%3], Kind: "message",
			CreatedAt: at.Add(time.Duration(n) * time.Minute), Body: sentence(body, "the checkout p99 moved after the deploy"),
			Digest: fmt.Sprintf("message %d, shortened", n),
		}
		if n%4 == 0 {
			m.Reactions = "👍 2, 👀 1"
		}
		return m
	}
	digest := func(n int) Digest {
		return Digest{ThreadID: id("thre", n), Text: sentence(200, "is the cart service healthy"), State: "resolved", ResultKind: "answer", Title: fmt.Sprintf("answer number %d", n)}
	}
	card := func(kind string, n, text int) Card {
		return Card{Kind: kind, ID: id(kind, n), Title: fmt.Sprintf("%s %d", kind, n), Text: sentence(text, "version 14 with six panels")}
	}
	var refs []Ref
	for i := range 20 {
		refs = append(refs, Ref{Kind: "panel", ID: id("pane", i), ParentID: id("dash", 1), Name: fmt.Sprintf("panel %d", i)})
	}
	subject := card("dashboard", 1, 2500)
	subject.Links = refs
	in := RunInput{
		Version: Version,
		Run:     Run{ID: id("runn", 1), Kind: "investigate", Intent: "investigate", Place: Place{ChatID: id("chat", 1), MessageID: id("mess", 1)}},
		Layers: Layers{
			Definition: Definition{Kind: "observer", Name: "Observer", Scope: "Dana Rao can read the folders Payments and Platform."},
			Subject:    &subject,
			Cause: Cause{
				Kind: "message", Message: msg(99, 800), Refs: refs,
				Pointer: Pointer{Anchor: json.RawMessage(`{"kind":"time","from":"2026-12-01T10:05:00Z"}`)},
			},
			Chat: Chat{Root: func() *Message { m := msg(98, 300); return &m }()},
		},
		Finish: Finish{Result: ResultAnswer, Tool: EndTool},
	}
	for i := range 40 {
		in.Layers.Thread = append(in.Layers.Thread, msg(i, 300))
	}
	for i := range 24 {
		in.Layers.Chat.Digests = append(in.Layers.Chat.Digests, digest(i))
	}
	for i := range 12 {
		in.Layers.Siblings = append(in.Layers.Siblings, digest(100+i))
	}
	for i := range 8 {
		in.Layers.References = append(in.Layers.References, card("observation", i, 500))
	}
	for i := range 6 {
		in.Layers.Notes = append(in.Layers.Notes, Note{
			ID: id("note", i), ObservationID: id("obse", 1), Kind: "run", Title: fmt.Sprintf("finding %d", i),
			Text: sentence(600, "the cart deploy raised checkout p99"), WrittenAt: at.Add(-time.Duration(i) * time.Hour),
		})
	}
	for i := range 30 {
		in.Layers.Changes = append(in.Layers.Changes, fmt.Sprintf("%d dashboards changed (%s)", i, sentence(60, "checkout latency")))
	}
	return Fit(in, 1<<20)
}

func TestTheAtBudgetGoldenIsWhatFitBuilds(t *testing.T) {
	t.Parallel()
	got, err := json.MarshalIndent(atBudget(), "", "  ")
	if err != nil {
		t.Fatal(err)
	}
	got = append(got, '\n')
	const name = "layers-at-budget.json"
	if os.Getenv("UPDATE_GOLDENS") == "1" {
		if err := os.WriteFile(filepath.Join("../../spec/examples/run_input", name), got, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	want, err := fs.ReadFile(goldenDir, name)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(canonical(t, want), canonical(t, got)) {
		t.Error("the golden differs from what Fit builds; rerun with UPDATE_GOLDENS=1")
	}
}

func TestTheAtBudgetGoldenFillsEveryCuttableLayer(t *testing.T) {
	t.Parallel()
	in := atBudget()
	for _, l := range append(CutOrder(), LayerSubject, LayerCause) {
		if got := LayerSize(in, l); got > Budget(l) || got < Budget(l)*8/10 {
			t.Errorf("%s holds %d of %d", l, got, Budget(l))
		}
	}
}
