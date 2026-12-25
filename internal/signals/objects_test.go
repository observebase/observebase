package signals

import (
	"context"
	"errors"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/observebase/observebase/internal/auth"
	"github.com/observebase/observebase/internal/datasource"
	"github.com/observebase/observebase/internal/objects"
	"github.com/observebase/observebase/internal/queryproxy"
	"github.com/observebase/observebase/internal/services"
)

type audiences []datasource.Instance

func (a audiences) Visible(ctx context.Context) []datasource.Instance {
	access, _ := datasource.AccessFrom(ctx)
	return slices.DeleteFunc(slices.Clone(a), func(in datasource.Instance) bool { return !access.Reads(in.Audience) })
}

func TestAServiceIsDescribedWhenItsNameIsSoundAndItsDatasourceReadable(t *testing.T) {
	t.Parallel()
	prom := listedDS{&fakeDS{kind: "prometheus"}}
	runner := &fakeRunner{lists: map[string]queryproxy.Services{
		"prom/metrics":  {Datasource: "prom", Signal: "metrics", Services: []string{"cart", strings.Repeat("x", 200)}},
		"audit/metrics": {Datasource: "audit", Signal: "metrics", Services: []string{"cart"}},
	}}
	svc := New(Deps{Datasources: audiences{{UID: "prom", Datasource: prom}, {UID: "audit", Audience: datasource.AudienceAdmins, Datasource: prom}}, Runner: runner})
	r := objects.New(svc.Objects()...)
	vic := auth.Principal{Kind: auth.KindUser, ID: "vic", Role: auth.RoleViewer}
	ada := auth.Principal{Kind: auth.KindUser, ID: "ada", Role: auth.RoleAdmin}

	card, err := r.Card(t.Context(), vic, objects.Ref{Kind: "service", ID: " cart ", Parent: "prom"}, 0)
	if err != nil || card.Ref != (objects.Ref{Kind: "service", ID: "cart", Parent: "prom"}) || card.Title != "cart" || card.Text != "Service cart, seen through datasource prom." || len(card.Links) != 1 {
		t.Errorf("card = %+v, %v", card, err)
	}
	if card, err := r.Card(t.Context(), vic, objects.Ref{Kind: "service", ID: "cart"}, 0); err != nil || card.Text != "Service cart." || len(card.Links) != 0 {
		t.Errorf("a service with no datasource = %+v, %v", card, err)
	}
	if view, err := r.State(t.Context(), vic, objects.Ref{Kind: "service", ID: "cart"}); err != nil || view.State != "observed" {
		t.Errorf("state = %+v, %v", view, err)
	}
	for name, ref := range map[string]objects.Ref{
		"hidden datasource":  {Kind: "service", ID: "cart", Parent: "audit"},
		"unknown datasource": {Kind: "service", ID: "cart", Parent: "nothing"},
		"empty name":         {Kind: "service", ID: "  "},
		"long name":          {Kind: "service", ID: strings.Repeat("x", 201)},
	} {
		if _, err := r.Card(t.Context(), vic, ref, 0); !errors.Is(err, objects.ErrNotFound) {
			t.Errorf("%s card = %v", name, err)
		}
		if _, err := r.State(t.Context(), vic, ref); !errors.Is(err, objects.ErrNotFound) {
			t.Errorf("%s state = %v", name, err)
		}
	}
	restricted := objects.Ref{Kind: "service", ID: "cart", Parent: "audit"}
	if card, err := r.Card(t.Context(), ada, restricted, 0); err != nil || card.Title != "cart" {
		t.Errorf("an admin reads a service of an admins-only datasource: %+v, %v", card, err)
	}
	leaveOut := objects.WithTitles(t.Context(), objects.Titles{Rule: objects.LeaveOutRestrictedTitles})
	if card, err := r.Card(leaveOut, ada, restricted, 0); err != nil || card.Title != "cart" {
		t.Errorf("a service name is never a restricted title: %+v, %v", card, err)
	}
	long := strings.Repeat("x", 200)
	if card, err := r.Card(t.Context(), vic, objects.Ref{Kind: "service", ID: long, Parent: "prom"}, objects.MinBudget); err != nil || card.Size() > objects.MinBudget {
		t.Errorf("a card within its budget = %d bytes, %v", card.Size(), err)
	}
}

func TestAServiceOnADatasourceMustBeOneItLists(t *testing.T) {
	t.Parallel()
	s, _ := servicesScenario()
	r := objects.New(s.Objects()...)
	ada := auth.Principal{Kind: auth.KindUser, ID: "ada", Role: auth.RoleAdmin}
	for _, ref := range []objects.Ref{{Kind: "service", ID: "cart", Parent: "ch"}, {Kind: "service", ID: "frontend", Parent: "prom"}, {Kind: "service", ID: "anything"}} {
		if card, err := r.Card(t.Context(), ada, ref, 0); err != nil || card.Ref != ref {
			t.Errorf("%+v card = %+v, %v", ref, card, err)
		}
	}
	for name, ref := range map[string]objects.Ref{
		"a name the datasource does not list": {Kind: "service", ID: "frontend", Parent: "ch"},
		"an unknown name":                     {Kind: "service", ID: "nope", Parent: "prom"},
		"a datasource that fails its listing": {Kind: "service", ID: "checkout", Parent: "loki"},
		"a datasource that lists no services": {Kind: "service", ID: "checkout", Parent: "es"},
	} {
		if _, err := r.Card(t.Context(), ada, ref, 0); !errors.Is(err, objects.ErrNotFound) {
			t.Errorf("%s card = %v", name, err)
		}
		if _, err := r.State(t.Context(), ada, ref); !errors.Is(err, objects.ErrNotFound) {
			t.Errorf("%s state = %v", name, err)
		}
	}
}

type fakeDirectory func(ctx context.Context, name string) (services.Service, services.Map, error)

func (f fakeDirectory) Named(ctx context.Context, name string) (services.Service, services.Map, error) {
	return f(ctx, name)
}

func TestAServiceInTheDirectoryIsDescribedWithItsOwnerLinksAndCalls(t *testing.T) {
	t.Parallel()
	seen := time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)
	around := services.Map{Services: []services.Service{{ID: "web", Name: "web"}}, Dependencies: []services.Dependency{{CallerID: "web", CalleeID: "cart", LastSeenAt: seen}}}
	for i := range maxCardNeighbours + 1 {
		id := "db-" + strconv.Itoa(i)
		around.Services = append(around.Services, services.Service{ID: id, Name: id})
		around.Dependencies = append(around.Dependencies, services.Dependency{CallerID: "cart", CalleeID: id, LastSeenAt: seen})
	}
	broken := errors.New("broken")
	directory := fakeDirectory(func(ctx context.Context, name string) (services.Service, services.Map, error) {
		access, _ := datasource.AccessFrom(ctx)
		switch {
		case access.Reads(datasource.AudienceAdmins):
			t.Errorf("the card of %s reads Admin-only data for %s", name, access.By.ID)
		case access.By.ID == "ada":
			return services.Service{}, services.Map{}, broken
		case name != "cart":
			return services.Service{}, services.Map{}, services.ErrNotFound
		}
		return services.Service{ID: "cart", Owner: &services.Owner{Kind: services.OwnerUserGroup, Name: "Payments"}, Links: []services.Link{{Title: "Runbook", URL: "https://e.com"}}}, around, nil
	})
	r := objects.New(New(Deps{Datasources: audiences{}, Directory: directory}).Objects()...)
	vic := auth.Principal{Kind: auth.KindUser, ID: "vic", Role: auth.RoleViewer}
	card, err := r.Card(t.Context(), vic, objects.Ref{Kind: "service", ID: "cart"}, 0)
	if err != nil {
		t.Fatal(err)
	}
	for _, part := range []string{"Service cart.\nOwner: Payments (user group).\nLink: Runbook, https://e.com\nCalls: db-0 (last seen 2026-01-02T03:04:05Z), db-1", " and 1 more.\nCalled by: web (last seen 2026-01-02T03:04:05Z)."} {
		if !strings.Contains(card.Text, part) {
			t.Errorf("%q is not in %q", part, card.Text)
		}
	}
	if card, err := r.Card(t.Context(), vic, objects.Ref{Kind: "service", ID: "bank"}, 0); err != nil || card.Text != "Service bank." {
		t.Errorf("a service outside the directory = %+v, %v", card, err)
	}
	if _, err := r.Card(t.Context(), auth.Principal{Kind: auth.KindUser, ID: "ada", Role: auth.RoleAdmin}, objects.Ref{Kind: "service", ID: "cart"}, 0); !errors.Is(err, broken) {
		t.Errorf("a broken directory = %v", err)
	}
}
