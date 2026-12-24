package transcript

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/observebase/observebase/internal/auth"
	"github.com/observebase/observebase/internal/lifecycle"
	"github.com/observebase/observebase/internal/objects"
)

type shelf struct {
	name  string
	cards map[string]objects.Card
	err   error
}

func (s shelf) Name() string { return s.name }

func (s shelf) Card(_ context.Context, _ auth.Principal, ref objects.Ref, _ int) (objects.Card, error) {
	if s.err != nil {
		return objects.Card{}, s.err
	}
	card, ok := s.cards[ref.ID]
	if !ok {
		return objects.Card{}, objects.ErrNotFound
	}
	card.Ref = ref
	return card, nil
}

func (s shelf) State(context.Context, auth.Principal, objects.Ref) (lifecycle.View, error) {
	return lifecycle.View{}, nil
}

var dana = auth.Principal{Kind: auth.KindUser, ID: "dana", Name: "Dana Rao", Role: auth.RoleEditor}

func fakeRegistry() *objects.Registry {
	return objects.New(
		shelf{name: "dashboard", cards: map[string]objects.Card{
			"d1": {Title: "Checkout latency", Text: "Version 14, 6 panels.", Links: []objects.Ref{{Kind: "observation", ID: "o1"}}},
		}},
		shelf{name: "observation", cards: map[string]objects.Card{
			"o1": {Title: "Redis failover", Text: "Lag peaked at 4s."},
			"o2": {Title: "Payroll audit", Text: "Salaries.", Folder: "f1", AdminsOnly: true},
		}},
	)
}

func TestTheSubjectIsACardAndHomeHasNone(t *testing.T) {
	t.Parallel()
	reg := fakeRegistry()

	card, left, err := Subject(t.Context(), reg, dana, objects.Ref{Kind: "dashboard", ID: "d1"}, View{Reader: objects.Reader{}})
	if err != nil || left != 0 || card == nil {
		t.Fatalf("subject = %+v, %d, %v", card, left, err)
	}
	if card.Kind != "dashboard" || card.ID != "d1" || card.Title != "Checkout latency" || len(card.Links) != 1 || card.Links[0].Kind != "observation" {
		t.Errorf("subject card = %+v", card)
	}
	if card, left, err := Subject(t.Context(), reg, dana, objects.Ref{}, View{Reader: objects.Reader{}}); card != nil || left != 0 || err != nil {
		t.Errorf("Home subject = %+v, %d, %v, want none", card, left, err)
	}
	if card, left, err := Subject(t.Context(), reg, dana, objects.Ref{Kind: "dashboard", ID: "gone"}, View{Reader: objects.Reader{}}); card != nil || left != 1 || err != nil {
		t.Errorf("a hidden or unknown subject = %+v, %d, %v, want none left out", card, left, err)
	}
	if _, _, err := Subject(t.Context(), objects.New(shelf{name: "dashboard", err: errors.New("down")}), dana, objects.Ref{Kind: "dashboard", ID: "d1"}, View{Reader: objects.Reader{}}); err == nil {
		t.Error("a failing registry read was swallowed")
	}
}

func TestReferenceCardsAreOneForEachNamedObject(t *testing.T) {
	t.Parallel()
	reg := fakeRegistry()
	subject := &Card{Kind: "dashboard", ID: "d1"}
	named := []Ref{
		{Kind: "dashboard", ID: "d1"},
		{Kind: "observation", ID: "o1"},
		{Kind: "observation", ID: "o1"},
		{Kind: "user", ID: "u1", Name: "Dana"},
		{Kind: "observation", ID: "missing"},
		{Kind: "time_range", From: "2026-12-01T00:00:00Z", To: "2026-12-01T01:00:00Z"},
	}

	cards, left, err := References(t.Context(), reg, dana, named, subject, View{Reader: objects.Reader{}})
	if err != nil {
		t.Fatal(err)
	}
	if len(cards) != 1 || cards[0].ID != "o1" || cards[0].Title != "Redis failover" {
		t.Errorf("cards = %+v, want one for the observation, none for the subject, a repeat, a user or a time range", cards)
	}
	if left != 1 {
		t.Errorf("left out = %d, want the missing observation counted once", left)
	}
}

func TestAFailingRegistryReadFailsTheReferences(t *testing.T) {
	t.Parallel()
	reg := objects.New(shelf{name: "observation", err: errors.New("down")})
	if _, _, err := References(t.Context(), reg, dana, []Ref{{Kind: "observation", ID: "o1"}}, nil, View{Reader: objects.Reader{}}); err == nil {
		t.Error("a failing registry read was swallowed")
	}
}

func TestARestrictedReferenceCardIsLeftOutByTheTitleRule(t *testing.T) {
	t.Parallel()
	reg := fakeRegistry()
	named := []Ref{{Kind: "observation", ID: "o2"}, {Kind: "observation", ID: "o1"}}

	cards, left, err := References(t.Context(), reg, dana, named, nil, View{Reader: objects.Reader{InRun: true, ReadsAdmins: true}})
	if err != nil {
		t.Fatal(err)
	}
	if len(cards) != 1 || cards[0].ID != "o1" || left != 1 {
		t.Errorf("an admin's run: cards %+v, left out %d, want only the open observation", cards, left)
	}
	cards, left, err = References(t.Context(), reg, dana, named, nil, View{Reader: objects.Reader{}})
	if err != nil || len(cards) != 2 || left != 0 {
		t.Errorf("outside a run: cards %+v, left out %d, %v, want both", cards, left, err)
	}
}

func TestTheRunsSubjectAndWriteFoldersShowWhateverTheTitleRule(t *testing.T) {
	t.Parallel()
	reg := fakeRegistry()
	named := []Ref{{Kind: "observation", ID: "o2"}}
	admin := objects.Reader{InRun: true, ReadsAdmins: true}

	for _, view := range []View{{Reader: admin, About: []string{"o2"}}, {Reader: admin, WriteFolders: []string{"f1"}}} {
		cards, left, err := References(t.Context(), reg, dana, named, nil, view)
		if err != nil || len(cards) != 1 || left != 0 {
			t.Errorf("%+v: cards %+v, left out %d, %v, want the restricted observation", view, cards, left, err)
		}
	}
	card, left, err := Subject(t.Context(), reg, dana, objects.Ref{Kind: "observation", ID: "o2"}, View{Reader: admin})
	if err != nil || card == nil || left != 0 {
		t.Errorf("a restricted subject = %+v, %d, %v, want it shown", card, left, err)
	}
}

func TestReferenceCardsAreCutBeforeTheOtherLayersOfTheHead(t *testing.T) {
	t.Parallel()
	in := RunInput{Version: Version, Layers: Layers{
		Definition: Definition{Kind: KindCustomAgent, Name: "A", Instructions: strings.Repeat("i", 400), Scope: "Reads nothing."},
		Subject:    &Card{Kind: "dashboard", ID: "d1", Title: "T", Text: strings.Repeat("s", 400)},
		Cause:      Cause{Kind: "message", Message: Message{ID: "m", Body: strings.Repeat("c", 400)}},
	}}
	for i := range 20 {
		in.Layers.References = append(in.Layers.References, Card{Kind: "observation", ID: string(rune('a' + i)), Title: "R", Text: strings.Repeat("r", 200)})
	}
	head := Size(in) - LayerSize(in, LayerReferences)

	out := Fit(in, head+500)
	if out.Layers.Definition.Instructions != in.Layers.Definition.Instructions || out.Layers.Subject.Text != in.Layers.Subject.Text || out.Layers.Cause.Message.Body != in.Layers.Cause.Message.Body {
		t.Error("a layer before the references was trimmed while references were left to cut")
	}
	if len(out.Layers.References) == 0 || len(out.Layers.References) >= 20 || out.LeftOut.References == 0 {
		t.Errorf("references kept = %d, left out = %d, want some cut", len(out.Layers.References), out.LeftOut.References)
	}
}
