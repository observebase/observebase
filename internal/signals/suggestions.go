package signals

import (
	"context"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/observebase/observebase/internal/auth"
	"github.com/observebase/observebase/internal/dashboards"
	"github.com/observebase/observebase/internal/queryproxy"
	"github.com/observebase/observebase/pkg/spec"
)

const (
	maxZoneBytes        = 64
	zoneRunes           = "ABCDEFGHIJKLMNOPQRSTUVWXYZabcdefghijklmnopqrstuvwxyz0123456789/_+-"
	maxDashboardLookups = 3
	dashboardMatches    = 20
)

type Dashboards interface {
	Covering(ctx context.Context, by auth.Principal, service string) (DashboardRef, bool, error)
}

type DashboardLister interface {
	List(ctx context.Context, by auth.Principal, p dashboards.ListParams) (dashboards.ListPage, error)
}

type ListedDashboards struct{ Lister DashboardLister }

func (l ListedDashboards) Covering(ctx context.Context, by auth.Principal, service string) (DashboardRef, bool, error) {
	page, err := l.Lister.List(ctx, by, dashboards.ListParams{Query: service, Limit: dashboardMatches, SkipTotal: true, ExcludeAudit: true, ByName: true})
	if err != nil {
		return DashboardRef{}, false, err
	}
	var commentable *dashboards.ListItem
	for i, item := range page.Items {
		if !item.Abilities.Comment || !strings.Contains(strings.ToLower(item.Title), strings.ToLower(service)) {
			continue
		}
		if item.Abilities.Edit {
			return DashboardRef{ID: item.ID, Title: item.Title}, true, nil
		}
		if commentable == nil {
			commentable = &page.Items[i]
		}
	}
	if commentable == nil {
		return DashboardRef{}, false, nil
	}
	return DashboardRef{ID: commentable.ID, Title: commentable.Title}, true, nil
}

type SuggestRequest struct {
	Window      string
	Services    []string
	Datasources []string
	Limit       int
	TimeZone    string
}

type SuggestAnswer struct {
	Window      time.Duration
	Suggestions []Suggestion
}

func (s *Service) Suggestions(ctx context.Context, by auth.Principal, req SuggestRequest) (SuggestAnswer, error) {
	window, err := parseWindow(req.Window, DefaultChangedWindow, MinChangedWindow, MaxChangedWindow)
	if err != nil {
		return SuggestAnswer{}, err
	}
	limit := req.Limit
	switch {
	case limit == 0:
		limit = DefaultSuggestions
	case limit < 1 || limit > MaxSuggestions:
		return SuggestAnswer{}, invalidf("limit must be between 1 and " + strconv.Itoa(MaxSuggestions))
	}
	loc, err := zone(req.TimeZone)
	if err != nil {
		return SuggestAnswer{}, err
	}
	var (
		wg       sync.WaitGroup
		changed  ChangedAnswer
		services ServicesAnswer
	)
	wg.Go(func() {
		changed, _ = s.Changed(ctx, ChangedRequest{Window: req.Window, Limit: MaxMoves, Services: req.Services, Datasources: req.Datasources})
	})
	wg.Go(func() {
		services, _ = s.Services(ctx, ServicesRequest{Window: min(window, queryproxy.MaxServicesWindow).String()})
	})
	wg.Wait()
	names := scopeServices(req.Services, services.Services, req.Datasources)
	in := SuggestInput{
		Window:     window,
		Now:        s.now(ctx),
		Location:   loc,
		Moves:      changed.Moves,
		Rollouts:   changed.Rollouts,
		Services:   names,
		Dashboards: s.covering(ctx, by, changed.Moves, names),
		Readable:   len(s.deps.Datasources.Visible(ctx)) > 0,
		Limit:      limit,
	}
	return SuggestAnswer{Window: window, Suggestions: Suggest(in)}, nil
}

func scopeServices(scoped []string, found []ServiceEntry, datasources []string) []string {
	if len(scoped) > 0 {
		return scoped
	}
	var names []string
	for _, entry := range found {
		if len(datasources) == 0 || slices.ContainsFunc(entry.Sources, func(src ServiceSource) bool { return slices.Contains(datasources, src.Datasource) }) {
			names = append(names, entry.Name)
		}
	}
	return names
}

func (s *Service) covering(ctx context.Context, by auth.Principal, moves []Move, services []string) map[string]DashboardRef {
	out := map[string]DashboardRef{}
	if s.deps.Dashboards == nil {
		return out
	}
	var asked []string
	for _, name := range slices.Concat(moveServices(moves), services) {
		if len(asked) == maxDashboardLookups {
			break
		}
		if name == "" || slices.Contains(asked, name) {
			continue
		}
		asked = append(asked, name)
		if d, ok, err := s.deps.Dashboards.Covering(ctx, by, name); err == nil && ok {
			out[name] = d
		}
	}
	return out
}

func moveServices(moves []Move) []string {
	names := make([]string, len(moves))
	for i, m := range moves {
		names[i] = m.Service
	}
	return names
}

func zone(name string) (*time.Location, error) {
	if name == "" || name == "UTC" {
		return time.UTC, nil
	}
	if len(name) > maxZoneBytes || strings.ContainsFunc(name, func(r rune) bool { return !strings.ContainsRune(zoneRunes, r) }) {
		return nil, invalidf("tz must be an IANA time zone such as Asia/Kolkata")
	}
	loc, err := spec.LoadZone(name)
	if err != nil {
		return nil, invalidf("tz must be an IANA time zone such as Asia/Kolkata")
	}
	return loc, nil
}
