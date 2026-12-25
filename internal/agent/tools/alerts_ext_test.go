package tools_test

import (
	"strings"
	"testing"

	"github.com/observebase/observebase/internal/alerts"
)

func TestListAlertsNarrowsAndPages(t *testing.T) {
	t.Parallel()
	w := newWorld(t, nil)
	fired := func(name, severity, startsAt string) alerts.Incoming {
		return alerts.Incoming{
			Labels:      map[string]string{"alertname": name, "severity": severity, "service": "checkout"},
			Annotations: map[string]string{"summary": name + " is firing"},
			StartsAt:    startsAt,
		}
	}
	if _, err := alerts.New(w.db.DB).Receive(t.Context(), w.editor, []alerts.Incoming{
		fired("DiskFull", "Critical", "2026-12-01T10:00:00Z"),
		fired("SlowCarts", "warning", "2026-12-01T11:00:00Z"),
	}); err != nil {
		t.Fatal(err)
	}

	first := w.ok(w.viewer, "list_alerts", map[string]any{"limit": 1})
	wantIn(t, first, `"title":"SlowCarts"`, `"state":"firing"`, `"summary":"SlowCarts is firing"`)
	if strings.Contains(first.raw, "DiskFull") {
		t.Errorf("the first page holds the second alert: %s", first.raw)
	}
	second := w.ok(w.viewer, "list_alerts", map[string]any{"limit": 1, "cursor": first.str("next_cursor")})
	wantIn(t, second, `"title":"DiskFull"`, `"next_cursor":null`)

	critical := w.ok(w.viewer, "list_alerts", map[string]any{"severity": "CRITICAL", "service": "checkout"})
	wantIn(t, critical, "DiskFull")
	if strings.Contains(critical.raw, "SlowCarts") {
		t.Errorf("a warning came back for critical: %s", critical.raw)
	}
	wantIn(t, w.ok(w.viewer, "list_alerts", map[string]any{"state": "resolved"}), `"alerts":[]`)

	for _, input := range []map[string]any{{"cursor": "nope"}, {"limit": 201}, {"state": "open"}} {
		wantCode(t, w.call(w.viewer, "list_alerts", input), "invalid_request")
	}
}
