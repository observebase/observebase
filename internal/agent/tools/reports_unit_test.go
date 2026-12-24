package tools

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgtype"

	"github.com/observebase/observebase/internal/answers"
	"github.com/observebase/observebase/internal/dashboards"
	"github.com/observebase/observebase/internal/health"
	"github.com/observebase/observebase/internal/health/healthrule"
	"github.com/observebase/observebase/internal/search"
	"github.com/observebase/observebase/pkg/spec"
)

func TestAHealthListingChecksItsFiltersAndFitsItsBudget(t *testing.T) {
	t.Parallel()
	n := func(v int) *int { return &v }
	for _, tc := range []struct {
		in   listHealthInput
		want string
	}{
		{listHealthInput{}, "limit 20"},
		{listHealthInput{Limit: n(0)}, "limit must be"},
		{listHealthInput{Cursor: strings.Repeat("c", maxNameBytes+1)}, "cursor"},
		{listHealthInput{FolderID: "f"}, "folder_id must be a UUID from list_folders"},
		{listHealthInput{DashboardID: "d"}, "dashboard_id must be a UUID from list_dashboards"},
		{listHealthInput{Kind: "pretty"}, "kind must be one of " + healthKindList()},
		{listHealthInput{FolderID: sweepID, DashboardID: sweepID, Kind: string(healthrule.Kinds[0]), Limit: n(5)}, "limit 5 folder true dashboards 1 kind " + string(healthrule.Kinds[0])},
	} {
		p, res, ok := healthParams(tc.in)
		got := messageOf(res)
		if ok {
			got = fmt.Sprintf("limit %d", p.Limit)
			if p.FolderID.Valid {
				got += fmt.Sprintf(" folder true dashboards %d kind %s", len(p.DashboardIDs), p.Kind)
			}
		}
		if !strings.HasPrefix(got, tc.want) {
			t.Errorf("healthParams(%+v) = %q, want %q", tc.in, got, tc.want)
		}
	}
	one := health.ListParams{DashboardIDs: []pgtype.UUID{uuidOf(t, sweepID)}}
	if listedHealth(1, one) != "1 dashboard" || listedHealth(2, health.ListParams{}) != "2 unhealthy dashboards" {
		t.Errorf("listedHealth = %q %q", listedHealth(1, one), listedHealth(2, health.ListParams{}))
	}

	at := time.Date(2026, 5, 1, 12, 0, 0, 0, time.UTC)
	item := func(problems int) health.Item {
		it := health.Item{ID: "d", Title: "Checkout", State: health.StateOutdated, CheckedAt: &at}
		for i := range problems {
			it.Problems = append(it.Problems, health.Problem{Kind: "no_data", PanelID: fmt.Sprint(i), PanelTitle: strings.Repeat("t", 2*maxProblemTextBytes), Message: strings.Repeat("m", 2*maxProblemTextBytes)})
		}
		return it
	}
	small, retry, cut := healthPage(health.Page{Items: []health.Item{item(1)}, NextCursor: "next", Summary: &health.Summary{}})
	if cut || retry != 0 || *small.NextCursor != "next" || small.Summary == nil || small.Dashboards[0].Note != outdatedNote ||
		small.Dashboards[0].CheckedAt != "2026-05-01T12:00:00Z" || len(small.Dashboards[0].Problems[0].Message) > maxProblemTextBytes+4 {
		t.Errorf("a small page = %+v", small)
	}
	if _, retry, cut := healthPage(health.Page{Items: []health.Item{item(10), item(10), item(10), item(10)}}); !cut || retry < 1 || retry > 3 {
		t.Errorf("a page over budget retries with %d (%v)", retry, cut)
	}
	trimmed, retry, cut := healthPage(health.Page{Items: []health.Item{item(40)}})
	if cut || retry != 0 || !trimmed.Dashboards[0].ProblemsTruncated || len(trimmed.Dashboards[0].Problems) == 0 || len(trimmed.Dashboards[0].Problems) >= 40 || jsonSize(trimmed) > listBudget {
		t.Errorf("one item over budget keeps %d problems in %d bytes", len(trimmed.Dashboards[0].Problems), jsonSize(trimmed))
	}
}

func TestReportedUsageIsCheckedBeforeItIsNoted(t *testing.T) {
	t.Parallel()
	if got, _, ok := (*runUsage)(nil).reported(); !ok || got != nil {
		t.Error("no usage is no report")
	}
	for _, tc := range []struct {
		usage runUsage
		want  string
	}{
		{runUsage{Hypotheses: []hypothesisInput{{ID: "", Text: "x", Status: "open"}}}, "usage.hypotheses[0].id must be"},
		{runUsage{StageAtSave: "dream"}, "usage.stage_at_save must be one of orient, hypothesize, test, conclude"},
		{runUsage{Stage: "dream"}, "usage.stage must be one of orient, hypothesize, test, conclude"},
		{runUsage{Focus: strings.Repeat("f", maxHypothesisID+1)}, fmt.Sprintf("usage.focus must be at most %d characters", maxHypothesisID)},
		{runUsage{Model: "m", Effort: "low", Stage: "test", Focus: "h1", Hypotheses: []hypothesisInput{{ID: "h1", Text: "The cache is cold.", Status: "open"}}}, "ok"},
	} {
		got, res, ok := tc.usage.reported()
		msg := messageOf(res)
		if ok {
			msg = "ok"
			if got.Model != tc.usage.Model || got.Effort != tc.usage.Effort {
				t.Errorf("reported model and effort = %q %q", got.Model, got.Effort)
			}
		}
		if !strings.HasPrefix(msg, tc.want) {
			t.Errorf("reported(%+v) = %q, want %q", tc.usage, msg, tc.want)
		}
	}
}

func TestACommentListingNamesExactlyOneTarget(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		input string
		want  string
	}{
		{`[`, "invalid"},
		{`{}`, "give exactly one of target, dashboard_id and chat_id"},
		{`{"target":"x","dashboard_id":"y"}`, "give exactly one of target, dashboard_id and chat_id"},
		{`{"target":"chart:` + sweepID + `"}`, "target kind must be dashboard, annotation, observation or proposal"},
		{`{"dashboard_id":"d"}`, "dashboard_id must be"},
		{`{"chat_id":"d"}`, "chat_id must be a UUID"},
		{`{"chat_id":"` + sweepID + `","dashboard_id":"` + sweepID + `"}`, "give exactly one of target, dashboard_id and chat_id"},
		{`{"dashboard_id":"` + sweepID + `","limit":0}`, "limit must be"},
		{`{"dashboard_id":"` + sweepID + `","panel_id":""}`, "panel_id must be at least 1 character"},
		{`{"dashboard_id":"` + sweepID + `","panel_id":"` + strings.Repeat("p", maxPanelFilterBytes+1) + `"}`, "panel_id"},
		{`{"dashboard_id":"` + sweepID + `","cursor":"` + strings.Repeat("c", maxNameBytes+1) + `"}`, "cursor"},
		{`{"dashboard_id":"` + sweepID + `","panel_id":"a"}`, "dashboard open a 50 false"},
		{`{"target":"observation:` + sweepID + `","status":"resolved","limit":3}`, "observation resolved  3 true"},
	} {
		q, res, ok := parseCommentQuery(json.RawMessage(tc.input))
		got := messageOf(res)
		if ok {
			got = fmt.Sprintf("%s %s %s %d %v", q.target.Kind, q.status, q.panelID, q.limit, q.byTarget)
		}
		if !strings.HasPrefix(got, tc.want) && (tc.want != "invalid" || !res.IsError) {
			t.Errorf("parseCommentQuery(%s) = %q, want %q", tc.input, got, tc.want)
		}
	}
}

func TestASaveRunAndItsUnverifiedItemsAreDescribed(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		run  Run
		want string
	}{
		{Run{Mode: ModeCreate}, ""},
		{Run{Mode: ModeRevise, DashboardID: "d", ParentVersion: 1}, "invalid run scope: revise needs a dashboard UUID"},
		{Run{Mode: ModeRevise, DashboardID: sweepID}, "invalid run scope: revise needs a parent version of at least 1"},
		{Run{Mode: ModeRevise, DashboardID: sweepID, ParentVersion: 2}, ""},
		{Run{Mode: ModeInvestigate}, `invalid run scope: unknown mode "investigate"`},
	} {
		_, err := validateRun(tc.run)
		if got := fmt.Sprint(err); (err == nil) != (tc.want == "") || err != nil && (got != tc.want || !errors.Is(err, errInvalidRun)) {
			t.Errorf("validateRun(%+v) = %v", tc.run, err)
		}
	}
	if _, _, _, err := New(Deps{}).saveRun(context.Background()); err == nil {
		t.Error("a save with no principal fails")
	}
	if id, _, ok := parseFolderID(""); !ok || id.Valid {
		t.Error("no folder is the default folder")
	}
	if _, res, ok := parseFolderID("f"); ok || messageOf(res) != "folder_id must be a UUID from list_folders" {
		t.Errorf("a bad folder = %+v", res)
	}
	if nonNilStrings(nil) == nil || len(nonNilStrings([]string{"a"})) != 1 {
		t.Error("nonNilStrings")
	}
	d := dashboardOf(t, `{"panels":[{"id":"a","type":"text","title":"Notes","content":"x"}]}`)
	issues := []spec.Issue{{Code: "query_failed", Message: "m"}}
	if newUnverifiedOut(d, dashboards.Unverified{}) != nil {
		t.Error("nothing unverified is left out")
	}
	out := newUnverifiedOut(d, dashboards.Unverified{Panels: []dashboards.UnverifiedPanel{{PanelID: "a", Issues: issues}, {PanelID: "gone"}}, Variables: []dashboards.UnverifiedVariable{{Name: "env", Issues: issues}}})
	if fmt.Sprintf("%s %v %s", out.Panels[0].Title, out.Panels[1].Title == "", out.Variables[0].Name) != "Notes true env" {
		t.Errorf("unverified = %+v", out)
	}
}

func TestAFindingsExtrasAreCheckedForTheRunTheyCameFrom(t *testing.T) {
	t.Parallel()
	home := Run{Mode: ModeCreate}
	question := Run{Mode: ModeInvestigate, DashboardID: sweepID}
	investigation := Run{Mode: ModeInvestigate, Investigation: true}
	for _, tc := range []struct {
		name string
		in   findingInput
		run  Run
		want string
	}{
		{"nothing extra", findingInput{}, question, "ok"},
		{"ask on outside Home", findingInput{AskOn: sweepID}, question, "ask_on_dashboard_id applies only to a request on Home that names no dashboard"},
		{"ask on a bad id", findingInput{AskOn: "d"}, home, "ask_on_dashboard_id must be the id of a dashboard from list_dashboards"},
		{"ask on from Home", findingInput{AskOn: sweepID}, home, "ok ask on"},
		{"a suggestion on Home", findingInput{SuggestedChange: "Add a unit."}, home, "suggested_change applies only to a question about a dashboard; leave it out here"},
		{"a suggestion on a dashboard", findingInput{SuggestedChange: " Add a unit. "}, question, "ok Add a unit."},
		{"structured fields outside an investigation", findingInput{StructuredInput: answers.StructuredInput{Impact: "Checkout failed."}}, question, "ok dropped"},
		{"a bad confidence", findingInput{StructuredInput: answers.StructuredInput{Confidence: "sure"}}, investigation, "confidence must be one of"},
		{"structured fields in an investigation", findingInput{StructuredInput: answers.StructuredInput{Impact: "Checkout failed."}}, investigation, "ok Checkout failed."},
	} {
		out, res, ok := checkedExtras(tc.in, tc.run)
		got := messageOf(res)
		if ok {
			got = strings.TrimSpace(strings.Join([]string{"ok", map[bool]string{true: "ask on"}[out.askOn.Valid], out.suggested, map[bool]string{true: "dropped"}[out.droppedStructured], out.structured.Impact}, " "))
			got = strings.Join(strings.Fields(got), " ")
		}
		if !strings.HasPrefix(got, tc.want) {
			t.Errorf("%s: %q, want %q", tc.name, got, tc.want)
		}
	}
}

func TestAFindingCitesOnlyWhatTheRunsCheckListed(t *testing.T) {
	t.Parallel()
	why := []search.Why{{Signal: "title", Words: []string{"node"}}}
	home := Run{Mode: ModeCreate, ExistingChecked: true, Existing: []ExistingMatch{{Kind: "dashboard", ID: "d1", Grade: "same", Why: why}, {Kind: "observation", ID: "o1", Grade: "related"}}}
	for _, tc := range []struct {
		name string
		refs []existingRef
		run  Run
		want string
	}{
		{"nothing cited", nil, home, "ok"},
		{"outside Home", []existingRef{{"dashboard", "d1"}}, Run{Mode: ModeInvestigate, Existing: home.Existing}, "existing applies only to a request on Home"},
		{"too many", make([]existingRef, 6), home, "existing takes at most 5 items"},
		{"an id the check did not list", []existingRef{{"dashboard", "d2"}}, home, "existing names dashboard d2, which find_existing did not list"},
		{"a kind the check did not list", []existingRef{{"observation", "d1"}}, home, "existing names observation d1"},
		{"no check at all", []existingRef{{"dashboard", "d1"}}, Run{Mode: ModeCreate}, "existing names dashboard d1"},
		{"what it listed", []existingRef{{"observation", "o1"}, {"dashboard", "d1"}, {"observation", "o1"}}, home, "ok observation:o1:related dashboard:d1:same"},
	} {
		items, res, ok := existingCited(tc.refs, tc.run)
		got := messageOf(res)
		if ok {
			parts := []string{"ok"}
			for _, i := range items {
				parts = append(parts, fmt.Sprintf("%s:%s:%s", i.Kind, i.ID, i.Grade))
			}
			got = strings.Join(parts, " ")
			if len(items) == 2 && !reflect.DeepEqual(items[1].Why, why) {
				t.Errorf("%s: the stored signals are %+v, want those the check computed", tc.name, items[1].Why)
			}
		}
		if !strings.HasPrefix(got, tc.want) {
			t.Errorf("%s: %q, want %q", tc.name, got, tc.want)
		}
	}
}
