package signals

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/observebase/observebase/internal/auth"
	"github.com/observebase/observebase/internal/datasource"
	"github.com/observebase/observebase/internal/lifecycle"
	"github.com/observebase/observebase/internal/objects"
	"github.com/observebase/observebase/internal/queryproxy"
	"github.com/observebase/observebase/internal/services"
	"github.com/observebase/observebase/internal/usertext"
)

const (
	maxServiceNameRunes = 200
	maxCardNeighbours   = 20
)

func (s *Service) Objects() []objects.Kind {
	return []objects.Kind{serviceObjects{s}}
}

type serviceObjects struct{ s *Service }

func (serviceObjects) Name() string { return "service" }

func (k serviceObjects) Card(ctx context.Context, p auth.Principal, ref objects.Ref, _ int) (objects.Card, error) {
	ref, ok := k.s.readableService(ctx, p, ref)
	if !ok {
		return objects.Card{}, objects.ErrNotFound
	}
	card := objects.Card{Ref: ref, Title: ref.ID, Text: "Service " + ref.ID + "."}
	if ref.Parent != "" {
		card.Text = "Service " + ref.ID + ", seen through datasource " + ref.Parent + "."
		card.Links = []objects.Ref{{Kind: "datasource", ID: ref.Parent}}
	}
	about, err := k.s.directoryText(datasource.WithAccess(ctx, datasource.Access{By: p, Audience: datasource.AudienceEveryone}), ref.ID)
	card.Text += about
	return card, err
}

func (s *Service) directoryText(ctx context.Context, name string) (string, error) {
	if s.deps.Directory == nil {
		return "", nil
	}
	found, around, err := s.deps.Directory.Named(ctx, name)
	if errors.Is(err, services.ErrNotFound) {
		return "", nil
	}
	if err != nil {
		return "", err
	}
	var text strings.Builder
	if found.Owner != nil {
		fmt.Fprintf(&text, "\nOwner: %s (%s).", found.Owner.Name, strings.ReplaceAll(string(found.Owner.Kind), "_", " "))
	}
	for _, link := range found.Links {
		fmt.Fprintf(&text, "\nLink: %s, %s", link.Title, link.URL)
	}
	calls, calledBy := around.Around(found.ID)
	for _, side := range []struct {
		label string
		found []services.Neighbour
	}{{"Calls", calls}, {"Called by", calledBy}} {
		if len(side.found) == 0 {
			continue
		}
		fmt.Fprintf(&text, "\n%s: ", side.label)
		for i, n := range side.found[:min(len(side.found), maxCardNeighbours)] {
			if i > 0 {
				text.WriteString(", ")
			}
			fmt.Fprintf(&text, "%s (last seen %s)", n.Service.Name, n.LastSeenAt.UTC().Format(time.RFC3339))
		}
		if more := len(side.found) - maxCardNeighbours; more > 0 {
			fmt.Fprintf(&text, " and %d more", more)
		}
		text.WriteString(".")
	}
	return text.String(), nil
}

func (k serviceObjects) State(ctx context.Context, p auth.Principal, ref objects.Ref) (lifecycle.View, error) {
	if _, ok := k.s.readableService(ctx, p, ref); !ok {
		return lifecycle.View{}, objects.ErrNotFound
	}
	return lifecycle.ViewOf[string, string]("observed", nil), nil
}

func (s *Service) readableService(ctx context.Context, p auth.Principal, ref objects.Ref) (objects.Ref, bool) {
	name, err := usertext.Clean("service", strings.TrimSpace(ref.ID), usertext.Line(maxServiceNameRunes))
	if err != nil || name == "" {
		return objects.Ref{}, false
	}
	parent := strings.TrimSpace(ref.Parent)
	if parent == "" {
		return objects.Ref{Kind: "service", ID: name}, true
	}
	ctx = datasource.AccessFor(ctx, p)
	for _, in := range s.deps.Datasources.Visible(ctx) {
		if in.UID == parent && s.lists(ctx, in, name) {
			return objects.Ref{Kind: "service", ID: name, Parent: parent}, true
		}
	}
	return objects.Ref{}, false
}

func (s *Service) lists(ctx context.Context, in datasource.Instance, name string) bool {
	if s.deps.Runner == nil {
		return false
	}
	ctx, cancel := context.WithTimeout(ctx, servicesDeadline)
	defer cancel()
	for _, target := range serviceTargets([]datasource.Instance{in}, "") {
		listed, err := s.deps.Runner.Services(ctx, queryproxy.ServicesRequest{Datasource: target.uid, Signal: target.signal, Window: queryproxy.DefaultServicesWindow})
		if err == nil && slices.Contains(listed.Services, name) {
			return true
		}
	}
	return false
}
