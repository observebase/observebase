package tools_test

import (
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgtype"

	"github.com/observebase/observebase/internal/agent/tools"
)

func TestWhatsChangedSummarizesWhatTheCallerMayReadAndPages(t *testing.T) {
	t.Parallel()
	w := newWorld(t, nil)
	w.dashboard(w.editor, w.general, "Shop")
	w.dashboard(w.editor, w.privateFolder(w.editor), "Shop secret")
	ops := w.folder(w.editor, "Ops")
	w.dashboard(w.editor, ops, "Nodes")

	var all out
	eventually(t, "both dashboards in the summary", func() bool {
		all = w.ok(w.viewer, "whats_changed", nil)
		return strings.Contains(all.raw, "Shop: ") && strings.Contains(all.raw, "Nodes: ")
	})
	if strings.Contains(all.raw, "Shop secret") || !strings.Contains(all.raw, `"next_cursor":null`) {
		t.Errorf("whats_changed = %s", all.raw)
	}

	scoped := tools.Run{Mode: tools.ModeInvestigate, RequestID: "r1", CustomAgent: "a1", Folders: []pgtype.UUID{ops}}
	if got := w.okIn(w.viewer, scoped, "whats_changed", nil).raw; strings.Contains(got, "Shop") || !strings.Contains(got, "Nodes: ") {
		t.Errorf("a custom agent scoped to Ops got %s", got)
	}

	later := map[string]any{"since": time.Now().Add(time.Hour).Format(time.RFC3339)}
	wantIn(t, w.ok(w.viewer, "whats_changed", later), `"changes":[]`)
	wantCode(t, w.call(w.viewer, "whats_changed", map[string]any{"since": "yesterday"}), "invalid_request")
	wantCode(t, w.call(w.viewer, "whats_changed", map[string]any{"cursor": "nope"}), "invalid_request")
}
