package dashboards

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
	"github.com/observebase/observebase/pkg/spec"
)

const savedState = "saved"

func (s *Service) Objects() []objects.Kind {
	return []objects.Kind{dashboardObjects{s}, panelObjects{s}}
}

type dashboardObjects struct{ s *Service }

func (dashboardObjects) Name() string { return "dashboard" }

func (k dashboardObjects) Card(ctx context.Context, p auth.Principal, ref objects.Ref, budget int) (objects.Card, error) {
	dash, ver, err := k.s.readable(ctx, p, ref.ID)
	if err != nil {
		return objects.Card{}, err
	}
	var text strings.Builder
	fmt.Fprintf(&text, "Dashboard in folder %s, version %d, %d panels.\n", dash.Folder.Title, ver.Number, ver.Spec.PanelCount())
	if ver.Spec.Description != "" {
		fmt.Fprintf(&text, "Description: %s\n", ver.Spec.Description)
	}
	if len(dash.Tags) > 0 {
		fmt.Fprintf(&text, "Tags: %s\n", strings.Join(dash.Tags, ", "))
	}
	card := placed(objects.Ref{Kind: "dashboard", ID: dash.ID}, dash)
	for _, entry := range ver.Spec.AllPanels() {
		if text.Len() > budget {
			break
		}
		fmt.Fprintf(&text, "- panel %s: %s\n", entry.Panel.ID, panelLine(entry.Panel))
		card.Links = append(card.Links, objects.Ref{Kind: "panel", ID: entry.Panel.ID, Parent: dash.ID})
	}
	card.Title, card.Text = dash.Title, strings.TrimSuffix(text.String(), "\n")
	return card, nil
}

func (k dashboardObjects) State(ctx context.Context, p auth.Principal, ref objects.Ref) (lifecycle.View, error) {
	if _, _, err := k.s.readable(ctx, p, ref.ID); err != nil {
		return lifecycle.View{}, err
	}
	return lifecycle.ViewOf[string, string](savedState, nil), nil
}

type panelObjects struct{ s *Service }

func (panelObjects) Name() string { return "panel" }

func (k panelObjects) Card(ctx context.Context, p auth.Principal, ref objects.Ref, _ int) (objects.Card, error) {
	dash, entry, err := k.panel(ctx, p, ref)
	if err != nil {
		return objects.Card{}, err
	}
	var text strings.Builder
	fmt.Fprintf(&text, "Panel on dashboard %s: %s.\n", dash.Title, panelLine(entry.Panel))
	if entry.Row != nil {
		fmt.Fprintf(&text, "In row %s.\n", panelTitle(entry.Row))
	}
	if entry.Panel.Description != "" {
		fmt.Fprintf(&text, "Description: %s\n", entry.Panel.Description)
	}
	for _, q := range entry.Panel.Queries {
		if q.Query != "" {
			fmt.Fprintf(&text, "%s: %s\n", strings.TrimSpace("Query "+q.Ref), q.Query)
		}
	}
	card := placed(objects.Ref{Kind: "panel", ID: entry.Panel.ID, Parent: dash.ID}, dash)
	card.Title, card.Text = panelTitle(entry.Panel), strings.TrimSuffix(text.String(), "\n")
	card.Links = []objects.Ref{{Kind: "dashboard", ID: dash.ID}}
	return card, nil
}

func (k panelObjects) State(ctx context.Context, p auth.Principal, ref objects.Ref) (lifecycle.View, error) {
	if _, _, err := k.panel(ctx, p, ref); err != nil {
		return lifecycle.View{}, err
	}
	return lifecycle.ViewOf[string, string](savedState, nil), nil
}

func (k panelObjects) panel(ctx context.Context, p auth.Principal, ref objects.Ref) (Dashboard, spec.PanelEntry, error) {
	if ref.ID == "" || ref.Parent == "" {
		return Dashboard{}, spec.PanelEntry{}, objects.ErrNotFound
	}
	dash, ver, err := k.s.readable(ctx, p, ref.Parent)
	if err != nil {
		return Dashboard{}, spec.PanelEntry{}, err
	}
	entry, ok := ver.Spec.FindPanel(ref.ID)
	if !ok {
		return Dashboard{}, spec.PanelEntry{}, objects.ErrNotFound
	}
	return dash, entry, nil
}

func (s *Service) readable(ctx context.Context, p auth.Principal, rawID string) (Dashboard, Version, error) {
	id, err := db.ParseUUID(rawID)
	if err != nil {
		return Dashboard{}, Version{}, objects.ErrNotFound
	}
	access, err := s.need(ctx, p, id, folders.NeedView)
	if err == nil {
		var dash Dashboard
		var ver Version
		if dash, ver, err = s.Get(ctx, id); err == nil {
			return dash.WithAccess(access), ver, nil
		}
	}
	if errors.Is(err, ErrNotFound) || errors.Is(err, folders.ErrNoAccess) || errors.Is(err, folders.ErrForbidden) {
		return Dashboard{}, Version{}, objects.ErrNotFound
	}
	return Dashboard{}, Version{}, err
}

func placed(ref objects.Ref, dash Dashboard) objects.Card {
	return objects.Card{Ref: ref, Folder: dash.Folder.ID.String(), AdminsOnly: dash.Folder.AdminsOnly}
}

func panelTitle(p *spec.Panel) string {
	if p.Title != "" {
		return p.Title
	}
	return p.ID
}

func panelLine(p *spec.Panel) string {
	line := panelTitle(p) + " (" + string(p.Type)
	if p.Datasource != "" {
		line += ", datasource " + p.Datasource
	}
	return line + ")"
}
