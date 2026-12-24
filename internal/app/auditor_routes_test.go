package app

import (
	"context"
	"net/http"
	"os"
	"slices"
	"strings"
	"testing"

	"github.com/observebase/observebase/internal/db/dbtest"
	"github.com/observebase/observebase/internal/workspace"
	"github.com/observebase/observebase/pkg/extension"
)

var auditorMayRead = []string{
	"/api/v1/audit/aggregate", "/api/v1/audit/events", "/api/v1/audit/events/{id}", "/api/v1/audit/export", "/api/v1/audit/facets",
	"/api/v1/audit/fields", "/api/v1/audit/histogram", "/api/v1/audit/stream", "/api/v1/outbound-domains", "/api/v1/workspace/settings",
}

func TestAnAuditorReadsTheAuditLogAndSettingsAndIsRefusedOnEveryWriteRoute(t *testing.T) {
	p := runPathServer(t, extension.Set{Name: "test-edition", Start: func(context.Context, extension.Env) (extension.Parts, error) {
		return extension.Parts{Auditor: true}, nil
	}}, func(*dbtest.Database) {})
	auditor := p.user("auditor@example.com", workspace.Default())
	p.d.Exec(t, `UPDATE workspace_members SET role = 'auditor', role_source = 'manual', manual_role = 'auditor'`)

	raw, err := os.ReadFile(routeFloorsPath)
	if err != nil {
		t.Fatal(err)
	}
	floors := map[string]string{}
	for line := range strings.Lines(string(raw)) {
		columns := strings.Split(strings.TrimSpace(line), "\t")
		floors[columns[0]+" "+columns[1]] = columns[2]
	}
	writes := 0
	for _, op := range documentedOperations(t) {
		route := "/api/v1" + op.template
		floor, listed := floors[op.method+" "+route]
		if !listed || floor == noSignIn || op.multiOnly {
			continue
		}
		request := sent{method: op.method, path: "/api/v1" + op.path, cookie: auditor}
		if op.method != http.MethodGet && op.method != http.MethodDelete {
			request.body = "{}"
		}
		allowed := op.method == http.MethodGet && (floor == "signed_in" || slices.Contains(auditorMayRead, route))
		if op.method != http.MethodGet {
			writes++
		}
		if status := p.statusOf(request); (status == http.StatusForbidden) == allowed {
			t.Errorf("%s %s with floor %s = %d for an auditor, allowed %v", op.method, route, floor, status, allowed)
		}
	}
	if writes < 150 {
		t.Errorf("only %d write routes were tried", writes)
	}
}

func (p pathServer) statusOf(s sent) int {
	p.t.Helper()
	ctx, cancel := context.WithCancel(p.t.Context())
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, s.method, p.base+s.path, strings.NewReader(s.body))
	if err != nil {
		p.t.Fatal(err)
	}
	req.Header.Set("Cookie", "observebase_session="+s.cookie)
	req.Header.Set("Sec-Fetch-Site", "same-origin")
	req.Header.Set("Content-Type", "application/json")
	resp, err := p.client.Do(req)
	if err != nil {
		p.t.Fatal(err)
	}
	_ = resp.Body.Close()
	return resp.StatusCode
}
