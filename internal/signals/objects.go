package signals

import (
	"context"
	"slices"
	"strings"

	"github.com/observebase/observebase/internal/auth"
	"github.com/observebase/observebase/internal/datasource"
	"github.com/observebase/observebase/internal/lifecycle"
	"github.com/observebase/observebase/internal/objects"
	"github.com/observebase/observebase/internal/queryproxy"
	"github.com/observebase/observebase/internal/usertext"
)

const maxServiceNameRunes = 200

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
	return card, nil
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
