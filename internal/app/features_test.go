package app

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"

	"github.com/google/uuid"

	"github.com/observebase/observebase/internal/config"
	"github.com/observebase/observebase/internal/db/dbtest"
	"github.com/observebase/observebase/internal/logtest"
	"github.com/observebase/observebase/internal/server"
	"github.com/observebase/observebase/internal/workspace"
	"github.com/observebase/observebase/internal/workspacesettings"
)

const unknownID = "00000000-0000-0000-0000-000000000009"

type probe struct{ method, path, body string }

type area struct {
	setting, env string
	signedIn     []probe
	anyone       []probe
	tools        []string
}

func areas() []area {
	return []area{
		{
			setting: config.KeyPublicLinks, env: "OBSERVEBASE_PUBLIC_LINKS",
			signedIn: []probe{
				{http.MethodGet, "/api/v1/dashboards/" + unknownID + "/public-links", ""},
				{http.MethodGet, "/api/v1/observations/" + unknownID + "/rcas/1/public-links", ""},
			},
			anyone: []probe{{http.MethodGet, "/api/v1/public/abc", ""}, {http.MethodGet, "/api/v1/public/abc/rca", ""}, {http.MethodGet, "/api/v1/public/abc/panels/p1/data", ""}},
			tools:  []string{"create_public_link", "list_public_links"},
		},
		{
			setting: config.KeyWebhooks, env: "OBSERVEBASE_WEBHOOKS",
			signedIn: []probe{{http.MethodGet, "/api/v1/webhooks", ""}, {http.MethodPost, "/api/v1/webhooks", `{}`}, {http.MethodGet, "/api/v1/webhooks/" + unknownID + "/deliveries", ""}},
		},
		{
			setting: config.KeyMCPSources, env: "OBSERVEBASE_MCP_SOURCES",
			signedIn: []probe{{http.MethodGet, "/api/v1/mcp-sources", ""}, {http.MethodPost, "/api/v1/mcp-sources", `{}`}, {http.MethodGet, "/api/v1/mcp-sources/none/tools", ""}},
			tools:    []string{"list_mcp_sources", "find_mcp_tools", "call_mcp_tool", "propose_action", "get_action_request"},
		},
		{
			setting: config.KeyMCPServer, env: "OBSERVEBASE_MCP_SERVER",
			signedIn: []probe{{http.MethodGet, "/api/v1/grants", ""}, {http.MethodGet, "/api/v1/oauth/requests/" + unknownID, ""}, {http.MethodPost, "/mcp", `{"jsonrpc":"2.0","id":1,"method":"ping"}`}},
			anyone: []probe{
				{http.MethodPost, "/mcp", `{"jsonrpc":"2.0","id":1,"method":"ping"}`}, {http.MethodPost, "/oauth/register", `{}`}, {http.MethodPost, "/oauth/token", ""},
				{http.MethodGet, "/oauth/authorize", ""}, {http.MethodPost, "/oauth/revoke", ""},
				{http.MethodGet, "/.well-known/oauth-authorization-server", ""}, {http.MethodGet, "/.well-known/oauth-protected-resource/mcp", ""},
			},
		},
	}
}

func (b booted) answersLikeAnUnknownRoute(p probe, bearer string) (bool, string) {
	b.t.Helper()
	status, body := b.do(p.method, p.path, bearer, p.body)
	unknown := status == http.StatusNotFound && len(body) == 2 && body["code"] == "not_found" && body["error"] == "not found"
	return unknown, fmt.Sprintf("%s %s = %d %v", p.method, p.path, status, body)
}

func (b booted) checkArea(a area, key, state string, on bool) {
	b.t.Helper()
	for bearer, probes := range map[string][]probe{key: a.signedIn, "": a.anyone} {
		for _, p := range probes {
			if unknown, got := b.answersLikeAnUnknownRoute(p, bearer); unknown == on {
				b.t.Errorf("%s %s: %s", a.setting, state, got)
			}
		}
	}
	if _, me := b.do(http.MethodGet, "/api/v1/me", key, ""); me[a.setting] != on {
		b.t.Errorf("%s %s: /me says %v", a.setting, state, me[a.setting])
	}
	if len(a.tools) == 0 {
		return
	}
	listed := toolNamesOf(b.t, b, key)
	for _, tool := range a.tools {
		if slices.Contains(listed, tool) != on {
			b.t.Errorf("%s %s: tools/list holds %s = %v", a.setting, state, tool, !on)
		}
	}
}

func TestAnAdminTurnsEachFeatureOffAndOnForTheWorkspace(t *testing.T) {
	b, key, stop := bootAdmin(t, nil)
	turn := func(setting, value string) {
		t.Helper()
		if status, body := b.do(http.MethodPatch, "/api/v1/workspace/settings", key, fmt.Sprintf(`{"settings":{%q:%q}}`, setting, value)); status != http.StatusOK {
			t.Fatalf("turn %s %s = %d %v", setting, value, status, body)
		}
	}
	for _, a := range areas() {
		b.checkArea(a, key, "on", true)
		turn(a.setting, "off")
		b.checkArea(a, key, "off", false)
		for _, other := range areas() {
			if other.setting != a.setting && a.setting != config.KeyMCPServer {
				b.checkArea(other, key, "on while "+a.setting+" is off", true)
			}
		}
		if status, _ := b.do(http.MethodGet, "/api/v1/dashboards", key, ""); status != http.StatusOK {
			t.Errorf("%s off: the core answers %d", a.setting, status)
		}
		turn(a.setting, "on")
		b.checkArea(a, key, "on again", true)
	}
	stop()
}

func everyAreaOff() map[string]string {
	env := map[string]string{}
	for _, a := range areas() {
		env[a.env] = "off"
	}
	return env
}

func TestASwitchedOffFeatureAnswersWithinTheAPIDescription(t *testing.T) {
	env := everyAreaOff()
	env["OBSERVEBASE_API_CONTRACT_CHECK"] = "true"
	b, key, stop := bootAdmin(t, env)
	for _, a := range areas() {
		a.tools = nil
		b.checkArea(a, key, "off with the contract check on", false)
	}
	stop()
}

func TestEachFeatureSwitchedOffInTheEnvironmentIsLockedOff(t *testing.T) {
	b, key, stop := bootAdmin(t, everyAreaOff())
	for _, a := range areas() {
		if got := b.workspaceSetting(a.setting, key); got["value"] != "off" || got["source"] != "environment" || got["environment"] != a.env {
			t.Errorf("the setting reads %v", got)
		}
		status, refused := b.do(http.MethodPatch, "/api/v1/workspace/settings", key, fmt.Sprintf(`{"settings":{%q:"on"}}`, a.setting))
		if status != http.StatusConflict || refused["code"] != "set_by_environment" {
			t.Errorf("turning %s on = %d %v", a.setting, status, refused)
		}
	}
	stop()
}

func featureStore(t *testing.T) (*dbtest.Database, *workspacesettings.Store) {
	t.Helper()
	d := dbtest.New(t)
	logger, _ := logtest.New()
	return d, workspacesettings.New(d.DB, logger, nil)
}

func TestAFeatureIsOnAnywhereWhileOneServedWorkspaceHasItOnAndOffWhenTheSettingsCannotBeRead(t *testing.T) {
	d, store := featureStore(t)
	second := workspace.Workspace{ID: uuid.New()}
	d.Exec(t, `INSERT INTO workspaces (id, slug, name) VALUES ($1, 'second', 'Second')`, second.ID)
	turnOff := func(w workspace.Workspace) {
		d.Exec(t, `INSERT INTO workspace_settings (workspace_id, key, value) VALUES ($1, 'webhooks', 'off')`, w.ID)
	}
	webhooks := newFeatureSwitches(store).webhooks
	anywhere := webhooks.onAnywhere(workspace.NewServed(workspace.Default(), second))
	first := workspace.With(t.Context(), workspace.Default())

	turnOff(workspace.Default())
	if webhooks.on(first) || !webhooks.on(workspace.With(t.Context(), second)) || !anywhere(t.Context()) {
		t.Error("off in the first workspace only: want off there, on in the second and on somewhere")
	}
	turnOff(second)
	if anywhere(t.Context()) {
		t.Error("off in both workspaces, yet on somewhere")
	}

	unreadable, cancel := context.WithCancel(first)
	cancel()
	if newFeatureSwitches(store).publicLinks.on(unreadable) {
		t.Error("a feature is on when its setting cannot be read")
	}
}

func TestAJobRunsOnlyWhileItsFeatureIsOn(t *testing.T) {
	t.Parallel()
	failed := errors.New("pruning failed")
	on, runs := false, 0
	job := jobWhile(func(context.Context) bool { return on }, func(context.Context) error { runs++; return failed })
	if err := job(t.Context()); err != nil || runs != 0 {
		t.Errorf("off: %d runs, %v", runs, err)
	}
	on = true
	if err := job(t.Context()); !errors.Is(err, failed) || runs != 1 {
		t.Errorf("on: %d runs, %v", runs, err)
	}
}

func TestEveryMountOfASwitchedOffFeatureAnswersNotFound(t *testing.T) {
	t.Parallel()
	on := true
	named := func(name string) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { _, _ = w.Write([]byte(name)) })
	}
	mounts := mountsWhile(func(context.Context) bool { return on }, []server.Mount{{Path: "/a", Handler: named("a")}, {Path: "/b", Handler: named("b")}})
	for _, state := range []bool{true, false, true} {
		on = state
		for i, name := range []string{"a", "b"} {
			rec := httptest.NewRecorder()
			mounts[i].Handler.ServeHTTP(rec, httptest.NewRequestWithContext(t.Context(), http.MethodGet, mounts[i].Path, nil))
			if state && rec.Body.String() != name || !state && (rec.Code != http.StatusNotFound || !strings.Contains(rec.Body.String(), `"not_found"`)) {
				t.Errorf("on=%v: %s = %d %s", state, name, rec.Code, rec.Body)
			}
		}
	}
}
