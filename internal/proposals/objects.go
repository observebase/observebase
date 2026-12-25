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
	if prop, onKnowledge, err := k.s.readableKnowledge(ctx, p, ref.ID); err != nil {
		return objects.Card{}, err
	} else if onKnowledge {
		return k.knowledgeCard(ctx, p, prop)
	}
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
	if prop, onKnowledge, err := k.s.readableKnowledge(ctx, p, ref.ID); err != nil {
		return lifecycle.View{}, err
	} else if onKnowledge {
		return lifecycle.ViewOf(prop.State, prop.AllowedActions), nil
	}
	prop, _, err := k.s.readable(ctx, p, ref.ID)
	if err != nil {
		return lifecycle.View{}, err
	}
	return lifecycle.ViewOf(prop.State, prop.AllowedActions), nil
}

func (k proposalObjects) knowledgeCard(ctx context.Context, p auth.Principal, prop KnowledgeProposal) (objects.Card, error) {
	place, err := k.s.knowledge.Place(ctx, p)
	if err != nil {
		return objects.Card{}, err
	}
	what, links := "add a "+prop.Entry.Kind, []objects.Ref{}
	if prop.KnowledgeID != "" {
		links = append(links, objects.Ref{Kind: SubjectKnowledge, ID: prop.KnowledgeID})
	}
	if prop.Base != nil {
		what = "change a " + prop.Entry.Kind
	}
	text := fmt.Sprintf("Proposal to %s, %s, revision %d, by %s.", what, prop.State, prop.Revision, prop.Author.Name)
	if prop.Summary != prop.Title {
		text += "\nSummary: " + prop.Summary
	}
	return objects.Card{
		Ref:        objects.Ref{Kind: "proposal", ID: prop.ID},
		Title:      prop.Title,
		Text:       text + "\n" + prop.Entry.Body,
		Links:      links,
		Folder:     place.Folder.ID.String(),
		AdminsOnly: place.Folder.AdminsOnly,
	}, nil
}

func (s *Service) readableKnowledge(ctx context.Context, p auth.Principal, rawID string) (KnowledgeProposal, bool, error) {
	id, err := db.ParseUUID(rawID)
	if err != nil {
		return KnowledgeProposal{}, false, objects.ErrNotFound
	}
	onKnowledge, err := s.OnKnowledge(ctx, id)
	if err == nil && onKnowledge {
		var prop KnowledgeProposal
		prop, err = s.GetKnowledge(ctx, p, id)
		if err == nil {
			return prop, true, nil
		}
	}
	if errors.Is(err, ErrNotFound) {
		err = objects.ErrNotFound
	}
	return KnowledgeProposal{}, false, err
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
