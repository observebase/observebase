package signals

import (
	"context"
	"errors"
	"reflect"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/observebase/observebase/internal/auth"
	"github.com/observebase/observebase/internal/dashboards"
	"github.com/observebase/observebase/internal/folders"
	"github.com/observebase/observebase/internal/queryproxy"
)

type fakeDashboards struct {
	mu    sync.Mutex
	asked []string
}

func (f *fakeDashboards) Covering(_ context.Context, by auth.Principal, service string) (DashboardRef, bool, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.asked = append(f.asked, by.ID+":"+service)
	switch service {
	case "checkout":
		return DashboardRef{ID: "d1", Title: "Checkout overview"}, true, nil
	case "cart":
		return DashboardRef{ID: "d2"}, true, errors.New("list failed")
	}
	return DashboardRef{}, false, nil
}

func suggestionsScenario(dash Dashboards) *Service {
	runner := &fakeRunner{lists: map[string]queryproxy.Services{
		"prom/metrics": {Datasource: "prom", Signal: "metrics", Services: []string{"frontend", "checkout", "ads"}},
		"ch/logs":      {Datasource: "ch", Signal: "logs", Services: []string{"cart"}},
		"ch/traces":    {Datasource: "ch", Signal: "traces", Services: []string{"cart", "checkout"}},
	}}
	all := visible{
		instance("prom", listedDS{&fakeDS{kind: "prometheus", answer: promAnswer}}),
		instance("ch", listedDS{&fakeDS{kind: "clickhouse", answer: clickhouseAnswer}}),
	}
	return New(Deps{Datasources: all, Runner: runner, Dashboards: dash, Now: func() time.Time { return scenarioNow }})
}

func TestSuggestionsAskAboutWhatMovedOnDashboardsTheCallerCanRevise(t *testing.T) {
	t.Parallel()
	dash := &fakeDashboards{}
	s := suggestionsScenario(dash)
	by := auth.Principal{ID: "u1", Role: auth.RoleViewer}
	got, err := s.Suggestions(context.Background(), by, SuggestRequest{TimeZone: "Asia/Kolkata", Limit: MaxSuggestions})
	if err != nil {
		t.Fatal(err)
	}
	want := []string{
		"investigate/changed: Why did checkout errors rise at 17:20?",
		"ask/changed: What changed in checkout after version v2 rolled out at 17:08?",
		"ask/changed: Which checkout routes are slowest right now?",
		"revise/changed: Add an errors per minute panel to Checkout overview",
		"ask/changed: Why are checkout requests per second up 2x against the hour before?",
		"ask/services: What is going on with cart in the last hour?",
		"ask/services: Which services had the most errors in the last hour?",
		"ask/services: Which cart routes are slowest right now?",
	}
	if !reflect.DeepEqual(texts(got.Suggestions), want) || got.Window != time.Hour {
		t.Errorf("suggestions =\n%q", texts(got.Suggestions))
	}
	if want := []string{"u1:checkout", "u1:cart", "u1:ads"}; !reflect.DeepEqual(dash.asked, want) {
		t.Errorf("asked = %q", dash.asked)
	}

	scoped, err := s.Suggestions(context.Background(), by, SuggestRequest{Window: "1h", Datasources: []string{"ch"}})
	if err != nil || len(scoped.Suggestions) != DefaultSuggestions {
		t.Errorf("scoped = %q, %v", texts(scoped.Suggestions), err)
	}
	named, err := s.Suggestions(context.Background(), by, SuggestRequest{Services: []string{"frontend"}, Limit: 1})
	if err != nil || len(named.Suggestions) != 1 || !strings.Contains(named.Suggestions[0].Text, "frontend") {
		t.Errorf("named = %q, %v", texts(named.Suggestions), err)
	}
}

func TestWithNothingToReadNothingIsSuggestedOrRead(t *testing.T) {
	t.Parallel()
	s := New(Deps{Datasources: visible{}, Runner: &fakeRunner{}})
	got, err := s.Suggestions(context.Background(), auth.Principal{}, SuggestRequest{})
	if err != nil || len(got.Suggestions) != 0 {
		t.Errorf("suggestions = %q, %v", texts(got.Suggestions), err)
	}
	answer, err := s.Changed(context.Background(), ChangedRequest{Window: "5m"})
	if err != nil || answer.Window != 5*time.Minute || answer.Read == nil || len(answer.Read) != 0 || answer.Unavailable == nil || answer.Moves != nil {
		t.Errorf("an empty read = %+v, %v", answer, err)
	}
	if loc, err := zone("UTC"); err != nil || loc != time.UTC {
		t.Errorf("zone(UTC) = %v, %v", loc, err)
	}
}

type fakeLister struct {
	items []dashboards.ListItem
	err   error
	got   dashboards.ListParams
}

func (f *fakeLister) List(_ context.Context, _ auth.Principal, p dashboards.ListParams) (dashboards.ListPage, error) {
	f.got = p
	return dashboards.ListPage{Items: f.items}, f.err
}

func listItem(id, title string, comment, edit bool) dashboards.ListItem {
	return dashboards.ListItem{Dashboard: dashboards.Dashboard{ID: id, Title: title, Abilities: folders.Abilities{View: true, Comment: comment, Edit: edit}}}
}

func TestListedDashboardsPreferOneTheCallerCanEditAmongThoseNamedForTheService(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name  string
		items []dashboards.ListItem
		err   error
		want  DashboardRef
		ok    bool
	}{
		{"editable wins", []dashboards.ListItem{listItem("a", "Checkout errors", true, false), listItem("b", "Checkout", false, false), listItem("c", "CHECKOUT latency", true, true)}, nil, DashboardRef{"c", "CHECKOUT latency"}, true},
		{"first commentable", []dashboards.ListItem{listItem("x", "Payments", true, true), listItem("a", "Checkout errors", true, false), listItem("b", "checkout two", true, false)}, nil, DashboardRef{"a", "Checkout errors"}, true},
		{"view only", []dashboards.ListItem{listItem("b", "Checkout", false, false)}, nil, DashboardRef{}, false},
		{"list fails", nil, errors.New("down"), DashboardRef{}, false},
	}
	for _, c := range cases {
		lister := &fakeLister{items: c.items, err: c.err}
		got, ok, err := ListedDashboards{Lister: lister}.Covering(context.Background(), auth.Principal{}, "checkout")
		if got != c.want || ok != c.ok || (err != nil) != (c.err != nil) {
			t.Errorf("%s: Covering = %+v, %v, %v", c.name, got, ok, err)
		}
		if want := (dashboards.ListParams{Query: "checkout", Limit: 20, SkipTotal: true, ExcludeAudit: true, ByName: true}); !reflect.DeepEqual(lister.got, want) {
			t.Errorf("%s: list params = %+v", c.name, lister.got)
		}
	}
}
