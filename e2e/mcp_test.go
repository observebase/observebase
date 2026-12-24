//go:build e2e

package e2e

import (
	"net/http"
	"strings"
	"testing"
)

func (c caller) mcp(t *testing.T, method string, params map[string]any) answer {
	t.Helper()
	return c.with("Accept", "application/json, text/event-stream").with("MCP-Protocol-Version", "2025-11-25").
		post(t, "/mcp", map[string]any{"jsonrpc": "2.0", "id": 1, "method": method, "params": params})
}

func TestAnMCPClientListsItsToolsAndReadsADashboard(t *testing.T) {
	t.Parallel()
	key, title := adminKey(t), unique("E2E over MCP")
	hello := key.mcp(t, "initialize", map[string]any{
		"protocolVersion": "2025-11-25", "capabilities": map[string]any{}, "clientInfo": map[string]any{"name": "e2e", "version": "1"},
	}).want(t, http.StatusOK)
	hello.must(t, read[struct {
		Result struct{ ServerInfo struct{ Name string } }
	}](t, hello).Result.ServerInfo.Name == "observebase", "the server's name")

	listed := key.mcp(t, "tools/list", map[string]any{}).want(t, http.StatusOK)
	onlyReads := map[string]bool{}
	for _, tool := range read[struct {
		Result struct {
			Tools []struct {
				Name        string
				Annotations struct{ ReadOnlyHint bool }
			}
		}
	}](t, listed).Result.Tools {
		onlyReads[tool.Name] = tool.Annotations.ReadOnlyHint
		if strings.HasPrefix(tool.Name, "delete_") {
			t.Errorf("the tool %s deletes", tool.Name)
		}
	}
	for name, want := range map[string]bool{
		"get_dashboard": true, "get_run": true, "list_public_links": true,
		"create_dashboard": false, "update_panels": false, "start_run": false, "create_public_link": false,
	} {
		if got, offered := onlyReads[name]; !offered || got != want {
			t.Errorf("the tool %s is offered: %v, only reads: %v; want it offered and only reading: %v", name, offered, got, want)
		}
	}

	board := create(t, key, draftOf(t, "dashboard-valid", title))
	called := key.mcp(t, "tools/call", map[string]any{"name": "get_dashboard", "arguments": map[string]any{"dashboard_id": board.Dashboard.ID}}).want(t, http.StatusOK)
	result := read[struct {
		Result struct {
			IsError bool
			Content []struct{ Text string }
		}
	}](t, called).Result
	called.must(t, !result.IsError && len(result.Content) > 0 && strings.Contains(result.Content[0].Text, title), "the dashboard "+title)
}

func TestMCPRefusesAnotherOriginAndASessionCookie(t *testing.T) {
	t.Parallel()
	adminKey(t).with("Origin", "http://evil.example").mcp(t, "tools/list", map[string]any{}).refused(t, http.StatusForbidden, "forbidden_origin")

	session := admin(t)
	session.get(t, "/api/v1/me").want(t, http.StatusOK)
	refused := session.mcp(t, "tools/list", map[string]any{}).want(t, http.StatusUnauthorized)
	if challenge := refused.header.Get("WWW-Authenticate"); !strings.Contains(challenge, "resource_metadata=") {
		t.Errorf("WWW-Authenticate = %q, want the address of the resource metadata", challenge)
	}
}
