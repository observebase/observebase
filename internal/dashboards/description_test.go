package dashboards

import (
	"net/http"
	"net/url"
	"reflect"
	"strings"
	"testing"

	"github.com/observebase/observebase/internal/auth"
)

func withDescription(raw, description string) string {
	return strings.Replace(raw, `"time"`, `"description":"`+description+`","time"`, 1)
}

func TestADashboardKeepsTheDescriptionOfItsLatestVersionAndTheListFiltersOnIt(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	ed := e.user("Ed", auth.RoleEditor)
	id, _ := e.create(ed, e.general, withDescription(board("Alpha", "up"), "Checkout latency by region"))
	e.create(ed, e.general, board("Beta", "up"))

	stored := func() string {
		t.Helper()
		return e.scalar(`SELECT description FROM dashboards WHERE id = $1`, id)
	}
	if got := stored(); got != "Checkout latency by region" {
		t.Errorf("stored description after create = %q", got)
	}
	titles := func(q string) []string {
		t.Helper()
		page := decode[dashboardListJSON](t, e.do("Ed", http.MethodGet, "?q="+url.QueryEscape(q), ""), http.StatusOK)
		out := []string{}
		for _, d := range page.Dashboards {
			out = append(out, d.Title)
		}
		return out
	}
	if got := titles("LATENCY"); !reflect.DeepEqual(got, []string{"Alpha"}) {
		t.Errorf("q matching a description lists %v, want [Alpha]", got)
	}
	count := decode[dashboardListJSON](t, e.do("Ed", http.MethodGet, "?q=latency", ""), http.StatusOK).TotalCount
	if count != 1 {
		t.Errorf("total for a description match = %d, want 1", count)
	}
	if got := e.scalar(`SELECT description FROM dashboards WHERE title = 'Beta'`); got != "" {
		t.Errorf("a dashboard with no description stores %q", got)
	}

	if _, err := e.svc.Save(e.ctx(ed), ed, SaveInput{DashboardID: id, Parent: 1, Spec: []byte(withDescription(board("Alpha", "up"), "Error budget")), Summary: "reword"}); err != nil {
		t.Fatal(err)
	}
	if got := stored(); got != "Error budget" {
		t.Errorf("stored description after save = %q", got)
	}
	if got := titles("latency"); len(got) != 0 {
		t.Errorf("the old description still matches: %v", got)
	}
	if got := titles("budget"); !reflect.DeepEqual(got, []string{"Alpha"}) {
		t.Errorf("q matching the new description lists %v", got)
	}
	if _, err := e.svc.Save(e.ctx(ed), ed, SaveInput{DashboardID: id, Parent: 2, Spec: []byte(board("Alpha", "up")), Summary: "drop"}); err != nil {
		t.Fatal(err)
	}
	if got := stored(); got != "" {
		t.Errorf("a save without a description leaves %q", got)
	}
}
