package savedsearches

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
	return []objects.Kind{savedSearchObjects{s}}
}

type savedSearchObjects struct{ s *Service }

func (savedSearchObjects) Name() string { return "saved_search" }

func (k savedSearchObjects) Card(ctx context.Context, p auth.Principal, ref objects.Ref, _ int) (objects.Card, error) {
	saved, err := k.s.readable(ctx, p, ref.ID)
	if err != nil {
		return objects.Card{}, err
	}
	var text strings.Builder
	fmt.Fprintf(&text, "Saved %s search in folder %s, on datasource %s, from %s to %s.\n", saved.Kind, saved.Folder.Title, saved.DatasourceUID, saved.From, saved.To)
	if saved.Query != nil && *saved.Query != "" {
		fmt.Fprintf(&text, "Query: %s\n", *saved.Query)
	}
	return objects.Card{
		Ref:        objects.Ref{Kind: "saved_search", ID: saved.ID},
		Title:      saved.Title,
		Text:       strings.TrimSuffix(text.String(), "\n"),
		Links:      []objects.Ref{{Kind: "datasource", ID: saved.DatasourceUID}},
		Folder:     saved.Folder.ID.String(),
		AdminsOnly: saved.Folder.AdminsOnly,
	}, nil
}

func (k savedSearchObjects) State(ctx context.Context, p auth.Principal, ref objects.Ref) (lifecycle.View, error) {
	if _, err := k.s.readable(ctx, p, ref.ID); err != nil {
		return lifecycle.View{}, err
	}
	return lifecycle.ViewOf[string, string]("saved", nil), nil
}

func (s *Service) readable(ctx context.Context, by auth.Principal, rawID string) (SavedSearch, error) {
	id, err := db.ParseUUID(rawID)
	if err != nil {
		return SavedSearch{}, objects.ErrNotFound
	}
	row, err := s.store.get(ctx, id)
	if errors.Is(err, ErrNotFound) {
		return SavedSearch{}, objects.ErrNotFound
	}
	if err != nil {
		return SavedSearch{}, err
	}
	folder, abilities, err := s.access.Folder(ctx, by, row.FolderID)
	switch {
	case errors.Is(err, folders.ErrNotFound), errors.Is(err, folders.ErrNoAccess), errors.Is(err, folders.ErrForbidden), err == nil && !abilities.View:
		return SavedSearch{}, objects.ErrNotFound
	case err != nil:
		return SavedSearch{}, err
	}
	return s.item(ctx, row, folder, abilities)
}
