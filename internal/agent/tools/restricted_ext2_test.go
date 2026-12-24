package tools_test

import (
	"strings"
	"testing"

	"github.com/jackc/pgx/v5/pgtype"

	"github.com/observebase/observebase/internal/agent/tools"
	"github.com/observebase/observebase/internal/auth"
	"github.com/observebase/observebase/internal/datasource"
)

func TestAnAdminsRunLeavesOutTitlesOnlyAdminsCanReadUnlessAskedAndAllowed(t *testing.T) {
	t.Parallel()
	w := newWorld(t, nil)
	secret := w.folder(w.admin, "Secret")
	w.exec(`UPDATE folders SET admins_only = true WHERE id = $1`, secret)
	w.dashboard(w.admin, secret, "Payroll")
	w.dashboard(w.admin, w.general, "Shop")
	run := tools.Run{Mode: tools.ModeInvestigate, RequestID: w.request(w.admin, "ask", nil)}

	for _, tc := range []struct{ tool, title, one string }{
		{"list_dashboards", "Payroll", "dashboard"},
		{"list_folders", "Secret", "folder"},
	} {
		t.Run(tc.tool, func(t *testing.T) {
			left := w.okIn(w.admin, run, tc.tool, nil)
			if strings.Contains(left.raw, tc.title) {
				t.Errorf("an Admin's run listed %s: %s", tc.title, left.raw)
			}
			wantIn(t, left, `"left_out":1`, "Left out 1 "+tc.one+" in folders only Admins can read")
			wantIn(t, w.okIn(w.admin, run, tc.tool, map[string]any{"include_restricted": true}), tc.title)
			if o := w.ok(w.admin, tc.tool, nil); !strings.Contains(o.raw, tc.title) || strings.Contains(o.raw, "left_out") {
				t.Errorf("outside a run %s = %s", tc.tool, o.raw)
			}
			if o := w.okIn(w.viewer, tools.Run{Mode: tools.ModeInvestigate, RequestID: w.request(w.viewer, "ask", nil)}, tc.tool, map[string]any{"include_restricted": true}); strings.Contains(o.raw, tc.title) || strings.Contains(o.raw, "left_out") {
				t.Errorf("a viewer's run %s = %s", tc.tool, o.raw)
			}
			shared := tools.WithRun(auth.WithPrincipal(t.Context(), w.admin), tools.Run{Mode: tools.ModeInvestigate, RequestID: run.RequestID, Access: datasource.Access{By: w.admin, Audience: datasource.AudienceEveryone}})
			refused := w.callCtx(shared, tc.tool, map[string]any{"include_restricted": true})
			wantCode(t, refused, "invalid_request")
			wantIn(t, refused, "include_restricted is refused here.")
		})
	}
	writing := tools.Run{Mode: tools.ModeInvestigate, RequestID: run.RequestID, WriteFolders: []pgtype.UUID{secret}}
	wantIn(t, w.okIn(w.admin, writing, "list_dashboards", nil), "Payroll")
	found := w.okIn(w.admin, run, "search_workspace", map[string]any{"q": "Payroll"})
	wantIn(t, found, `"left_out":1`, "Left out 1 result in folders only Admins can read")
	if strings.Contains(found.raw, `"title":"Payroll"`) {
		t.Errorf("search in an Admin's run listed a restricted title: %s", found.raw)
	}
}
