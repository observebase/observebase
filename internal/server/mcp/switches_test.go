package mcp

import (
	"context"
	"net/http"
	"sync/atomic"
	"testing"

	"github.com/observebase/observebase/internal/auth"
)

const pingCall = `{"jsonrpc":"2.0","id":1,"method":"ping"}`

func (w *world) status(token string) (int, any) {
	w.t.Helper()
	header := ""
	if token != "" {
		header = "Bearer " + token
	}
	res := w.raw(raw{header: header, body: pingCall, remote: "127.0.0.1:4000"})
	if res.StatusCode == http.StatusOK {
		return res.StatusCode, nil
	}
	return res.StatusCode, readAll(w.t, res)["code"]
}

func TestTheMCPServerOffAnswersEveryCallerButTheBuiltInAgentLikeAnUnknownRoute(t *testing.T) {
	t.Parallel()
	var here, elsewhere atomic.Bool
	w := newWorld(t, options{
		on:       func(context.Context) bool { return here.Load() },
		anywhere: func(context.Context) bool { return here.Load() || elsewhere.Load() },
	})
	ed := w.user("ed", auth.RoleEditor)
	_, key := w.key("bot", auth.RoleEditor, true)
	_, oauth := w.oauthGrant(ed, "Cursor", "direct")
	w.start(ed, "Checkout latency")
	builtInRun := w.claimToken()

	const unauthorized, notFound, ok = http.StatusUnauthorized, http.StatusNotFound, http.StatusOK
	for _, state := range []struct {
		name            string
		here, elsewhere bool
		valid, invalid  int
	}{
		{"on", true, true, ok, unauthorized},
		{"off in this workspace only", false, true, notFound, unauthorized},
		{"off in every workspace", false, false, notFound, notFound},
		{"on again", true, true, ok, unauthorized},
	} {
		here.Store(state.here)
		elsewhere.Store(state.elsewhere)
		for _, tc := range []struct {
			caller, token string
			want          int
		}{
			{"a service account key", key, state.valid},
			{"a connected agent", oauth, state.valid},
			{"no credential", "", state.invalid},
			{"an unknown credential", "obk_unknown", state.invalid},
			{"the built-in agent", harnessToken, ok},
			{"a run of the built-in agent", builtInRun, ok},
		} {
			status, code := w.status(tc.token)
			if status != tc.want || (status == notFound && code != "not_found") {
				t.Errorf("%s: %s = %d %v, want %d", state.name, tc.caller, status, code, tc.want)
			}
		}
	}

	here.Store(false)
	elsewhere.Store(false)
	res := w.raw(raw{body: pingCall, origin: "https://elsewhere.example"})
	if res.StatusCode != notFound || res.Header.Get("WWW-Authenticate") != "" {
		t.Errorf("a foreign origin while off = %d %v, want a plain 404", res.StatusCode, res.Header)
	}
}

func TestARunOfAConnectedAgentCannotUseItsToolsWhileTheMCPServerIsOff(t *testing.T) {
	t.Parallel()
	var on atomic.Bool
	on.Store(true)
	w := newWorld(t, options{on: func(context.Context) bool { return on.Load() }})
	ed := w.user("ed", auth.RoleEditor)
	grantID, oauth := w.oauthGrant(ed, "Cursor", "direct")
	run := w.start(ed, "Errors by service")
	w.d.Exec(t, `INSERT INTO agents (workspace_id, name, owner_kind, cost_cap_usd, grant_id, kind) SELECT workspace_id, 'Connected', 'user', 1, $2::uuid, 'mcp' FROM runs WHERE id = $1
		AND NOT EXISTS (SELECT 1 FROM agents WHERE grant_id = $2::uuid)`, run, grantID)
	w.d.Exec(t, `UPDATE runs SET agent_id = (SELECT id FROM agents WHERE grant_id = $2::uuid) WHERE id = $1`, run, grantID)
	token := claimedSession(t, w.connect(oauth, nil), run)

	if status, _ := w.status(token); status != http.StatusOK {
		t.Errorf("on: the run's token = %d", status)
	}
	on.Store(false)
	if status, code := w.status(token); status != http.StatusNotFound || code != "not_found" {
		t.Errorf("off: the run's token = %d %v, want 404 not_found", status, code)
	}
}

func TestTheToolsOfASwitchedOffFeatureLeaveTheUsersListAndTheRunsList(t *testing.T) {
	t.Parallel()
	var public, sources atomic.Bool
	w := newWorld(t, options{
		public:  func(context.Context) bool { return public.Load() },
		sources: func(context.Context) bool { return sources.Load() },
	})
	ed := w.user("ed", auth.RoleEditor)
	_, oauth := w.oauthGrant(ed, "Cursor", "direct")
	w.start(ed, "Checkout latency")
	run := w.claimToken()

	publicTools := []string{"create_public_link", "list_public_links"}
	sourceTools := []string{"list_mcp_sources", "find_mcp_tools", "call_mcp_tool", "propose_action", "get_action_request"}
	for _, state := range []struct{ public, sources bool }{{true, true}, {false, true}, {true, false}, {true, true}} {
		public.Store(state.public)
		sources.Store(state.sources)
		user, inRun := w.connect(oauth, nil).names(), w.connect(run, nil).names()
		for _, tool := range publicTools {
			if _, listed := user[tool]; listed != state.public {
				t.Errorf("public links %v: a user's list holds %s = %v", state.public, tool, listed)
			}
		}
		for _, tool := range sourceTools {
			if _, listed := user[tool]; listed != state.sources {
				t.Errorf("MCP sources %v: a user's list holds %s = %v", state.sources, tool, listed)
			}
			if _, listed := inRun[tool]; listed != state.sources {
				t.Errorf("MCP sources %v: a run's list holds %s = %v", state.sources, tool, listed)
			}
		}
		if _, listed := inRun["list_folders"]; !listed {
			t.Error("a run's list lost list_folders")
		}
	}

	public.Store(false)
	sources.Store(false)
	for tool, token := range map[string]string{"list_public_links": oauth, "list_mcp_sources": run} {
		if res := w.connect(token, nil).call(tool, map[string]any{}, nil); !res.IsError || body(t, res)["code"] != "unknown_tool" {
			t.Errorf("%s while its feature is off = %s, want unknown_tool", tool, text(res))
		}
	}
}
