package transcript

import (
	"context"
	"errors"
	"slices"

	"github.com/observebase/observebase/internal/auth"
	"github.com/observebase/observebase/internal/objects"
)

type Cards interface {
	Card(ctx context.Context, p auth.Principal, ref objects.Ref, budget int) (objects.Card, error)
}

func cardOf(c objects.Card) Card {
	links := make([]Ref, len(c.Links))
	for i, l := range c.Links {
		links[i] = Ref{Kind: l.Kind, ID: l.ID, ParentID: l.Parent}
	}
	return Card{Kind: c.Ref.Kind, ID: c.Ref.ID, Parent: c.Ref.Parent, Title: c.Title, Text: c.Text, Links: links}
}

type View struct {
	Reader       objects.Reader
	About        []string
	WriteFolders []string
}

func (v View) titles() objects.Titles {
	return objects.Titles{Rule: v.Reader.TitleRule(false), Exempt: func(folder string, ref objects.Ref) bool {
		return slices.Contains(v.WriteFolders, folder) || slices.Contains(v.About, ref.ID) || (ref.Parent != "" && slices.Contains(v.About, ref.Parent))
	}}
}

func readCard(ctx context.Context, cards Cards, p auth.Principal, ref objects.Ref, view View, budget int) (Card, bool, error) {
	titles := view.titles()
	card, err := cards.Card(objects.WithTitles(ctx, titles), p, ref, budget)
	switch {
	case errors.Is(err, objects.ErrNotFound):
		return Card{}, false, nil
	case err != nil:
		return Card{}, false, err
	case !titles.Shows(card):
		return Card{}, false, nil
	}
	return cardOf(card), true, nil
}

func Subject(ctx context.Context, cards Cards, p auth.Principal, ref objects.Ref, view View) (*Card, int, error) {
	if ref.Kind == "" {
		return nil, 0, nil
	}
	view.About = append(slices.Clip(view.About), ref.ID)
	card, ok, err := readCard(ctx, cards, p, ref, view, budgets[LayerSubject])
	if err != nil || !ok {
		return nil, leftOutIf(!ok && err == nil), err
	}
	return &card, 0, nil
}

func leftOutIf(b bool) int {
	if b {
		return 1
	}
	return 0
}
