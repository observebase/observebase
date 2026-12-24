package dashboards

import (
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/observebase/observebase/internal/auth"
	"github.com/observebase/observebase/internal/folders/foldertest"
	"github.com/observebase/observebase/internal/objects"
)

func TestADashboardAndItsPanelsAreDescribedOnlyToTheirReaders(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	ada, ed := e.user("Ada", auth.RoleAdmin), e.user("Ed", auth.RoleEditor)
	audit := foldertest.AdminsOnly(t, e.d, "Audit")
	open, _ := e.create(ada, e.general, board("Checkout", "rate(http_requests_total[5m])", "up"))
	payroll, _ := e.create(ada, audit, board("Payroll", "up"))
	r := objects.New(e.svc.Objects()...)
	dashboard := objects.Ref{Kind: "dashboard", ID: open.String()}
	panel := objects.Ref{Kind: "panel", ID: "p1", Parent: open.String()}

	card, err := r.Card(e.ctx(ed), ed, dashboard, 0)
	if err != nil || card.Title != "Checkout" || !strings.Contains(card.Text, "folder General, version 1, 2 panels") || !strings.Contains(card.Text, "- panel p1: Panel 1 (stat, datasource prom)") {
		t.Fatalf("dashboard card = %+v, %v", card, err)
	}
	if fmt.Sprint(card.Links) != fmt.Sprint([]objects.Ref{{Kind: "panel", ID: "p1", Parent: open.String()}, {Kind: "panel", ID: "p2", Parent: open.String()}}) {
		t.Errorf("the dashboard links its panels: %v", card.Links)
	}
	card, err = r.Card(e.ctx(ed), ed, panel, 0)
	if err != nil || card.Title != "Panel 1" || card.Ref != panel || !strings.Contains(card.Text, "Query: rate(http_requests_total[5m])") || card.Links[0] != dashboard {
		t.Errorf("panel card = %+v, %v", card, err)
	}
	for _, ref := range []objects.Ref{dashboard, panel} {
		if view, err := r.State(e.ctx(ed), ed, ref); err != nil || view.State != "saved" || len(view.Actions) != 0 {
			t.Errorf("%s state = %+v, %v", ref.Kind, view, err)
		}
	}

	for name, ref := range map[string]objects.Ref{
		"hidden dashboard": {Kind: "dashboard", ID: payroll.String()},
		"unknown":          {Kind: "dashboard", ID: "0190a0b0-0000-7000-8000-000000000001"},
		"not a uuid":       {Kind: "dashboard", ID: "checkout"},
		"hidden panel":     {Kind: "panel", ID: "p1", Parent: payroll.String()},
		"stale panel":      {Kind: "panel", ID: "gone", Parent: open.String()},
		"no parent":        {Kind: "panel", ID: "p1"},
	} {
		if _, err := r.Card(e.ctx(ed), ed, ref, 0); !errors.Is(err, objects.ErrNotFound) {
			t.Errorf("%s card = %v", name, err)
		}
		if _, err := r.State(e.ctx(ed), ed, ref); !errors.Is(err, objects.ErrNotFound) {
			t.Errorf("%s state = %v", name, err)
		}
	}

	leaveOut := objects.WithTitles(e.ctx(ada), objects.Titles{Rule: objects.LeaveOutRestrictedTitles})
	for _, ref := range []objects.Ref{{Kind: "dashboard", ID: payroll.String()}, {Kind: "panel", ID: "p1", Parent: payroll.String()}} {
		if card, err := r.Card(e.ctx(ada), ada, ref, 0); err != nil || !card.AdminsOnly || card.Folder != audit.String() {
			t.Errorf("an admin reads the %s in an admins-only folder: %+v, %v", ref.Kind, card, err)
		}
		if card, err := r.Card(leaveOut, ada, ref, 0); err != nil || card.Title != "" || strings.Contains(card.Text, "Payroll") {
			t.Errorf("a run leaving restricted titles out reads the %s as %+v, %v", ref.Kind, card, err)
		}
	}
}

func TestADashboardCardIsCutToItsBudget(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	ada := e.user("Ada", auth.RoleAdmin)
	queries := make([]string, 30)
	for i := range queries {
		queries[i] = "sum(rate(http_requests_total{service=\"checkout\"}[5m])) by (route, status_code, " + strings.Repeat("label", i+1) + ")"
	}
	id, _ := e.create(ada, e.general, board("Checkout", queries...))
	r := objects.New(e.svc.Objects()...)
	full, _ := r.Card(e.ctx(ada), ada, objects.Ref{Kind: "dashboard", ID: id.String()}, objects.MaxBudget)
	cut, err := r.Card(e.ctx(ada), ada, objects.Ref{Kind: "dashboard", ID: id.String()}, objects.MinBudget)
	if err != nil || cut.Size() > objects.MinBudget || cut.Title != "Checkout" || len(cut.Links) >= len(full.Links) {
		t.Errorf("cut card = %d bytes with %d links, full %d links: %v", cut.Size(), len(cut.Links), len(full.Links), err)
	}
	panel, err := r.Card(e.ctx(ada), ada, objects.Ref{Kind: "panel", ID: "p30", Parent: id.String()}, objects.MinBudget)
	if err != nil || panel.Size() > objects.MinBudget || panel.Title != "Panel 30" {
		t.Errorf("cut panel = %d bytes %+v, %v", panel.Size(), panel, err)
	}
}
