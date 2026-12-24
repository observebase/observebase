package proposals

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/observebase/observebase/internal/auth"
	"github.com/observebase/observebase/internal/dashboards"
	"github.com/observebase/observebase/internal/db"
	"github.com/observebase/observebase/internal/folders"
	"github.com/observebase/observebase/internal/lifecycle"
	"github.com/observebase/observebase/internal/objects"
)

func (s *Service) Objects() []objects.Kind {
	return []objects.Kind{proposalObjects{s}}
}

type proposalObjects struct{ s *Service }

func (proposalObjects) Name() string { return "proposal" }

func (k proposalObjects) Card(ctx context.Context, p auth.Principal, ref objects.Ref, budget int) (objects.Card, error) {
	prop, folder, err := k.s.readable(ctx, p, ref.ID)
	if err != nil {
		return objects.Card{}, err
	}
	var text strings.Builder
	fmt.Fprintf(&text, "Proposal to change a dashboard, %s, revision %d on version %d of %d, by %s.\n", prop.State, prop.Revision, prop.BaseVersion, prop.LatestVersion, prop.Author.Name)
	if prop.Summary != "" {
		fmt.Fprintf(&text, "Summary: %s\n", prop.Summary)
	}
	fmt.Fprintf(&text, "Panels: %d added, %d changed, %d removed, %d moved.\n", prop.Counts.Added, prop.Counts.Changed, prop.Counts.Removed, prop.Counts.Moved)
	for _, change := range prop.Panels {
		if text.Len() > budget {
			break
		}
		fmt.Fprintf(&text, "- panel %s (%s): %s\n", change.ID, change.Title, change.Change)
	}
	return objects.Card{
		Ref:        objects.Ref{Kind: "proposal", ID: prop.ID},
		Title:      prop.Title,
		Text:       strings.TrimSuffix(text.String(), "\n"),
		Links:      []objects.Ref{{Kind: "dashboard", ID: prop.DashboardID}},
		Folder:     folder.ID.String(),
		AdminsOnly: folder.AdminsOnly,
	}, nil
}

func (k proposalObjects) State(ctx context.Context, p auth.Principal, ref objects.Ref) (lifecycle.View, error) {
	prop, _, err := k.s.readable(ctx, p, ref.ID)
	if err != nil {
		return lifecycle.View{}, err
	}
	return lifecycle.ViewOf(prop.State, prop.AllowedActions), nil
}

func (s *Service) readable(ctx context.Context, p auth.Principal, rawID string) (Proposal, folders.Folder, error) {
	id, err := db.ParseUUID(rawID)
	if err != nil {
		return Proposal{}, folders.Folder{}, objects.ErrNotFound
	}
	_, access, err := s.load(ctx, p, id)
	var prop Proposal
	if err == nil {
		prop, err = s.Get(ctx, p, id)
	}
	switch {
	case errors.Is(err, ErrNotFound), errors.Is(err, dashboards.ErrNotFound), errors.Is(err, folders.ErrForbidden), errors.Is(err, folders.ErrNoAccess):
		return Proposal{}, folders.Folder{}, objects.ErrNotFound
	case err != nil:
		return Proposal{}, folders.Folder{}, err
	}
	return prop, access.Folder, nil
}
