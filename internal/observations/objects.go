package observations

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/observebase/observebase/internal/auth"
	"github.com/observebase/observebase/internal/db"
	"github.com/observebase/observebase/internal/folders"
	"github.com/observebase/observebase/internal/lifecycle"
	"github.com/observebase/observebase/internal/objects"
)

func (s *Service) Objects() []objects.Kind {
	return []objects.Kind{observationObjects{s}, blockObjects{s}}
}

type observationObjects struct{ s *Service }

func (observationObjects) Name() string { return "observation" }

func (k observationObjects) Card(ctx context.Context, p auth.Principal, ref objects.Ref, budget int) (objects.Card, error) {
	o, err := k.s.readable(ctx, p, ref.ID)
	if err != nil {
		return objects.Card{}, err
	}
	var text strings.Builder
	fmt.Fprintf(&text, "Observation, %s, in folder %s", o.State, o.Folder.Title)
	if o.From != nil && o.To != nil {
		fmt.Fprintf(&text, ", from %s to %s", o.From.UTC().Format(timeFormat), o.To.UTC().Format(timeFormat))
	}
	text.WriteString(".\n")
	if o.Summary != "" {
		fmt.Fprintf(&text, "Summary: %s\n", o.Summary)
	}
	card := placedCard(objects.Ref{Kind: "observation", ID: o.ID}, o)
	if o.DashboardID != "" {
		card.Links = append(card.Links, objects.Ref{Kind: "dashboard", ID: o.DashboardID})
	}
	for _, b := range o.Blocks {
		if text.Len() > budget {
			break
		}
		fmt.Fprintf(&text, "- block %s: %s, %s\n", b.ID, b.Kind, b.State)
		card.Links = append(card.Links, objects.Ref{Kind: "block", ID: b.ID, Parent: o.ID})
	}
	card.Title, card.Text = o.Title, strings.TrimSuffix(text.String(), "\n")
	return card, nil
}

func (k observationObjects) State(ctx context.Context, p auth.Principal, ref objects.Ref) (lifecycle.View, error) {
	o, err := k.s.readable(ctx, p, ref.ID)
	if err != nil {
		return lifecycle.View{}, err
	}
	return lifecycle.ViewOf(o.State, o.AllowedActions), nil
}

type blockObjects struct{ s *Service }

func (blockObjects) Name() string { return "block" }

func (k blockObjects) Card(ctx context.Context, p auth.Principal, ref objects.Ref, _ int) (objects.Card, error) {
	o, b, err := k.block(ctx, p, ref)
	if err != nil {
		return objects.Card{}, err
	}
	var text strings.Builder
	fmt.Fprintf(&text, "Block %d of observation %s, %s.\n", b.Position+1, o.Title, b.State)
	var body TextBody
	switch {
	case b.Kind == KindText && decodeStrict(b.Body, &body) == nil:
		text.WriteString(body.Markdown)
	case len(b.Body) > 0:
		text.Write(b.Body)
	}
	card := placedCard(objects.Ref{Kind: "block", ID: b.ID, Parent: o.ID}, o)
	card.Title, card.Text = string(b.Kind)+" block", strings.TrimSuffix(text.String(), "\n")
	card.Links = []objects.Ref{{Kind: "observation", ID: o.ID}}
	return card, nil
}

func (k blockObjects) State(ctx context.Context, p auth.Principal, ref objects.Ref) (lifecycle.View, error) {
	_, b, err := k.block(ctx, p, ref)
	if err != nil {
		return lifecycle.View{}, err
	}
	return lifecycle.ViewOf(b.State, b.AllowedActions), nil
}

func (k blockObjects) block(ctx context.Context, p auth.Principal, ref objects.Ref) (Observation, Block, error) {
	o, err := k.s.readable(ctx, p, ref.Parent)
	if err != nil {
		return Observation{}, Block{}, err
	}
	for _, b := range o.Blocks {
		if b.ID == ref.ID {
			return o, b, nil
		}
	}
	return Observation{}, Block{}, objects.ErrNotFound
}

const timeFormat = "2006-01-02 15:04 UTC"

func (s *Service) readable(ctx context.Context, p auth.Principal, rawID string) (Observation, error) {
	id, err := db.ParseUUID(rawID)
	if err != nil {
		return Observation{}, objects.ErrNotFound
	}
	o, err := s.Get(ctx, p, id)
	if errors.Is(err, ErrNotFound) || errors.Is(err, folders.ErrNoAccess) {
		return Observation{}, objects.ErrNotFound
	}
	return o, err
}

func placedCard(ref objects.Ref, o Observation) objects.Card {
	return objects.Card{Ref: ref, Folder: o.Folder.ID.String(), AdminsOnly: o.Folder.AdminsOnly}
}
