package tools_test

import (
	"fmt"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5/pgtype"

	"github.com/observebase/observebase/internal/agent/tools"
	"github.com/observebase/observebase/internal/auth"
)

func (w *world) promDashboard(by auth.Principal, folder pgtype.UUID, title string) string {
	w.t.Helper()
	d, _, err := w.dash.Create(as(w.t.Context(), by), by, folder, []byte(promSpec(title)), "")
	if err != nil {
		w.t.Fatal(err)
	}
	return d.ID
}

func TestFindExistingListsWhatCoversTheAsk(t *testing.T) {
	t.Parallel()
	w := newWorld(t, nil)
	id := w.promDashboard(w.editor, w.general, "Checkout latency overview")
	w.promDashboard(w.editor, w.general, "Payroll batches")

	found := w.ok(w.viewer, "find_existing", map[string]any{"ask": "build a checkout latency dashboard"})
	wantIn(t, found, id, `"title":"Checkout latency overview"`, `"signal":"title"`, `"checked":{"dashboards":2`)
	if strings.Contains(found.raw, "Payroll") {
		t.Errorf("an unrelated dashboard matched: %s", found.raw)
	}
	if found.Existing == nil || len(found.Existing.Matches) != 1 || found.Existing.Matches[0].ID != id || found.Existing.Matches[0].Kind != "dashboard" {
		t.Errorf("Result.Existing = %+v", found.Existing)
	}
	if want := fmt.Sprintf(`"verdict":%q`, found.Existing.Matches[0].Grade); !strings.Contains(found.raw, want) {
		t.Errorf("verdict does not follow the best match %s: %s", want, found.raw)
	}

	scoped := w.okIn(w.viewer, tools.Run{Mode: tools.ModeInvestigate, RequestID: w.request(w.viewer, "ask", nil), Datasources: []string{"prom"}}, "find_existing", map[string]any{"ask": "checkout latency dashboard"})
	wantIn(t, scoped, id, `"signal":"datasource"`, `"uids":["prom"]`)

	none := w.ok(w.viewer, "find_existing", map[string]any{"ask": "zebra migration tracker", "kinds": []string{"dashboard"}})
	wantIn(t, none, `"verdict":"none"`, `"matches":[]`)
	if none.Existing == nil || len(none.Existing.Matches) != 0 {
		t.Errorf("an empty check must still be recorded: %+v", none.Existing)
	}
}

func TestFindExistingRefusesBadInput(t *testing.T) {
	t.Parallel()
	w := newWorld(t, nil)
	tooMany := make([]string, 21)
	for i := range tooMany {
		tooMany[i] = "m"
	}
	for name, input := range map[string]any{
		"no ask":         map[string]any{},
		"blank ask":      map[string]any{"ask": "  "},
		"long ask":       map[string]any{"ask": strings.Repeat("a", 2001)},
		"many items":     map[string]any{"ask": "x", "services": tooMany},
		"long item":      map[string]any{"ask": "x", "selectors": []string{strings.Repeat("s", 513)}},
		"unknown kind":   map[string]any{"ask": "x", "kinds": []string{"annotation"}},
		"unknown fields": map[string]any{"ask": "x", "limit": 3},
	} {
		t.Run(name, func(t *testing.T) { wantCode(t, w.call(w.viewer, "find_existing", input), "invalid_request") })
	}
}

func TestFindExistingLeavesOutTitlesOnlyAdminsCanReadInARun(t *testing.T) {
	t.Parallel()
	w := newWorld(t, nil)
	secret := w.folder(w.admin, "Secret")
	w.exec(`UPDATE folders SET admins_only = true WHERE id = $1`, secret)
	w.promDashboard(w.admin, secret, "Payroll latency")
	run := tools.Run{Mode: tools.ModeInvestigate, RequestID: w.request(w.admin, "ask", nil)}

	left := w.okIn(w.admin, run, "find_existing", map[string]any{"ask": "payroll latency dashboard"})
	if strings.Contains(left.raw, `"title":"Payroll latency"`) {
		t.Errorf("an Admin's run listed a restricted title: %s", left.raw)
	}
	wantIn(t, left, `"left_out":1`, `"verdict":"none"`)
	if len(left.Existing.Matches) != 0 {
		t.Errorf("a left-out match counted as found: %+v", left.Existing)
	}
	wantIn(t, w.ok(w.admin, "find_existing", map[string]any{"ask": "payroll latency dashboard"}), `"title":"Payroll latency"`)
}

func TestFindExistingFillsItsFiveFromWhatTheRunMayListEvenWhenLeftOutOnesRankHigher(t *testing.T) {
	t.Parallel()
	w := newWorld(t, nil)
	secret := w.folder(w.admin, "Secret")
	w.exec(`UPDATE folders SET admins_only = true WHERE id = $1`, secret)
	w.promDashboard(w.admin, w.general, "Payroll latency")
	for _, title := range []string{"Payroll latency A", "Payroll latency B", "Payroll latency C", "Payroll latency D", "Payroll latency E", "Payroll latency F"} {
		w.promDashboard(w.admin, secret, title)
	}
	run := tools.Run{Mode: tools.ModeInvestigate, RequestID: w.request(w.admin, "ask", nil)}

	got := w.okIn(w.admin, run, "find_existing", map[string]any{"ask": "payroll latency"})
	wantIn(t, got, `"title":"Payroll latency"`, `"left_out":6`)
	if len(got.Existing.Matches) != 1 {
		t.Errorf("matches = %+v", got.Existing.Matches)
	}
}

func TestACreateRunMustCheckWhatExistsBeforeItCreates(t *testing.T) {
	t.Parallel()
	w := newWorld(t, nil)
	req := w.request(w.editor, "ask", nil)
	spec := map[string]any{"spec": rawJSON(promSpec("Built")), "planned_panels": 1}
	observation := map[string]any{"title": "Notes", "blocks": []any{map[string]any{"kind": "text", "markdown": "hi"}}}

	unchecked := tools.Run{Mode: tools.ModeCreate, Build: true, RequestID: req}
	refusedDashboard := w.callIn(w.editor, unchecked, "create_dashboard", spec)
	wantCode(t, refusedDashboard, "check_existing_first")
	wantIn(t, refusedDashboard, "call find_existing with the request first")
	wantCode(t, w.callIn(w.editor, unchecked, "create_observation", observation), "check_existing_first")

	checked := unchecked
	checked.ExistingChecked = true
	w.okIn(w.editor, checked, "create_dashboard", spec)

	skipped := tools.Run{Mode: tools.ModeCreate, Build: true, BuildNew: true, RequestID: w.request(w.editor, "ask", nil)}
	w.okIn(w.editor, skipped, "create_observation", observation)

	investigating := tools.Run{Mode: tools.ModeInvestigate, RequestID: w.request(w.editor, "ask", nil)}
	if o := w.callIn(w.editor, investigating, "create_observation", observation); o.IsError && o.code() == "check_existing_first" {
		t.Errorf("an investigation was gated: %s", o.raw)
	}
	w.ok(w.editor, "create_observation", observation)
}
