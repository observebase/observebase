package knowledge

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/observebase/observebase/internal/auth"
	"github.com/observebase/observebase/internal/db"
	"github.com/observebase/observebase/internal/lifecycle"
	"github.com/observebase/observebase/internal/objects"
)

func (s *Service) Objects() []objects.Kind {
	return []objects.Kind{entryObjects{s}}
}

type entryObjects struct{ s *Service }

func (entryObjects) Name() string { return "knowledge" }

func (k entryObjects) Card(ctx context.Context, p auth.Principal, ref objects.Ref, _ int) (objects.Card, error) {
	entry, err := k.s.readable(ctx, p, ref.ID)
	if err != nil {
		return objects.Card{}, err
	}
	place, err := k.s.Place(ctx, p)
	if err != nil {
		return objects.Card{}, err
	}
	text := strings.ToUpper(entry.Kind[:1]) + entry.Kind[1:]
	links := make([]objects.Ref, len(entry.Services))
	for i, name := range entry.Services {
		links[i] = objects.Ref{Kind: "service", ID: name}
	}
	if len(entry.Services) > 0 {
		text += " about " + strings.Join(entry.Services, ", ")
	}
	return objects.Card{
		Ref:        objects.Ref{Kind: "knowledge", ID: entry.ID},
		Title:      entry.Title,
		Text:       fmt.Sprintf("%s, version %d.\n%s", text, entry.Version, entry.Body),
		Links:      links,
		Folder:     place.Folder.ID.String(),
		AdminsOnly: place.Folder.AdminsOnly,
	}, nil
}

func (k entryObjects) State(ctx context.Context, p auth.Principal, ref objects.Ref) (lifecycle.View, error) {
	entry, err := k.s.readable(ctx, p, ref.ID)
	if err != nil {
		return lifecycle.View{}, err
	}
	return lifecycle.ViewOf("saved", entry.AllowedActions), nil
}

func (s *Service) readable(ctx context.Context, by auth.Principal, rawID string) (Entry, error) {
	id, err := db.ParseUUID(rawID)
	if err != nil {
		return Entry{}, objects.ErrNotFound
	}
	entry, err := s.Get(ctx, by, id)
	if errors.Is(err, ErrNotFound) {
		err = objects.ErrNotFound
	}
	return entry, err
}
