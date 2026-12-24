package cli

import (
	"strings"
	"testing"

	"github.com/observebase/observebase/internal/forbidden"
)

const personalConfig = "cfg/observebase/cli.json"

func savedLogin(extra string) map[string]string {
	return map[string]string{personalConfig: `{"server":"{server}",` + extra + `"user":{"server":"{server}","token":"` + userTestToken + `","id":"` + id1 + `","expires_at":"` + at1 + `","name":"Ada"}}`}
}

func unserved(state string) []call {
	missing := `{"error":"not found","code":"not_found"}`
	mine := `{"workspaces":[]}`
	if state != "" {
		mine = `{"workspaces":[{"slug":"acme","name":"Acme","role":"editor","state":"` + state + `","url":"https://a.example/w/acme"}]}`
	}
	return []call{
		{req: "GET /w/acme/api/v1/dashboards/tags", asUser: true, status: 404, reply: missing, loose: true},
		{req: "GET /w/acme/api/v1/me", asUser: true, status: 404, reply: missing, loose: true},
		{req: "GET me/workspaces", asUser: true, reply: mine, loose: true},
	}
}

func TestAGivenSignInTokenIsNeverSentToAGuessedWorkspace(t *testing.T) {
	env := map[string]string{"OBSERVEBASE_SERVER": "{server}", "OBSERVEBASE_TOKEN": userTestToken}
	tags := []string{"dashboards", "tags"}
	noTags := "TAG  DASHBOARDS\n"
	instance := func(mode string) call {
		return call{req: "GET instance", asUser: true, reply: `{"workspace_mode":"` + mode + `"}`, loose: true}
	}
	mine := func(slugs ...string) call {
		rows := make([]string, len(slugs))
		for i, slug := range slugs {
			rows[i] = `{"slug":"` + slug + `","name":"A","role":"editor","state":"active","url":"https://a.example/w/` + slug + `"}`
		}
		return call{req: "GET me/workspaces", asUser: true, reply: `{"workspaces":[` + strings.Join(rows, ",") + `]}`, loose: true}
	}
	runCases(t, []cliCase{
		{
			name: "a server of one workspace takes the command as it is", bare: true, env: env, args: tags, out: noTags,
			calls: []call{instance("single"), {req: "GET dashboards/tags", asUser: true, reply: `{"tags":[]}`}},
		},
		{
			name: "the only workspace is used", bare: true, env: env, args: tags, out: noTags,
			calls: []call{instance("multi"), mine("acme"), {req: "GET /w/acme/api/v1/dashboards/tags", asUser: true, reply: `{"tags":[]}`, loose: true}},
		},
		{
			name: "of several none is picked", bare: true, env: env, args: tags, code: 2, err: errNoWorkspace.Error() + "\n",
			calls: []call{instance("multi"), mine("acme", "beta")},
		},
		{
			name: "a change is not sent either", bare: true, env: env, args: []string{"folders", "delete", id1}, code: 2, err: errNoWorkspace.Error() + "\n",
			calls: []call{instance("multi"), mine("acme", "beta")},
		},
		{
			name: "a server that does not answer stops the command", bare: true, env: env, args: tags, code: 1, err: "boom\n",
			calls: []call{{req: "GET instance", asUser: true, status: 500, reply: `{"error":"boom"}`, loose: true}},
		},
		{
			name: "--workspace needs no question", bare: true, env: env, args: append([]string{"--workspace", "beta"}, tags...), out: noTags,
			calls: []call{{req: "GET /w/beta/api/v1/dashboards/tags", asUser: true, reply: `{"tags":[]}`, loose: true}},
		},
		{
			name: "commands for the whole server ask nothing", bare: true, env: env, args: []string{"workspaces", "mine"}, err: "You belong to no workspace\n",
			calls: []call{mine()},
		},
	})
}

func TestOtherCommandsUseTheKeyAndFallBackToTheSignIn(t *testing.T) {
	xdg := map[string]string{"XDG_CONFIG_HOME": "{dir}/cfg"}
	tags := `{"tags":[]}`
	inAcme := map[string]string{personalConfig: strings.Replace(savedLogin("")[personalConfig], `"name":"Ada"`, `"name":"Ada","workspace":"acme"`, 1)}
	unplaced := map[string]string{personalConfig: strings.Replace(savedLogin("")[personalConfig], `"name":"Ada"`, `"name":"Ada","needs_workspace":true`, 1)}
	runCases(t, []cliCase{
		{
			name: "a saved key stays first", bare: true, env: xdg, files: savedLogin(`"token":"` + testKey + `",`),
			args: []string{"dashboards", "tags"}, calls: []call{{req: "GET dashboards/tags", reply: tags}}, out: "TAG  DASHBOARDS\n",
		},
		{
			name: "without a key the sign-in is used", bare: true, env: xdg, files: savedLogin(""),
			args: []string{"dashboards", "tags"}, calls: []call{{req: "GET dashboards/tags", asUser: true, reply: tags}}, out: "TAG  DASHBOARDS\n",
		},
		{
			name: "OBSERVEBASE_TOKEN comes before both", bare: true, files: savedLogin(`"token":"obk_other",`),
			env:  map[string]string{"XDG_CONFIG_HOME": "{dir}/cfg", "OBSERVEBASE_TOKEN": testKey},
			args: []string{"dashboards", "tags"}, calls: []call{{req: "GET dashboards/tags", reply: tags}}, out: "TAG  DASHBOARDS\n",
		},
		{
			name: "the sign-in works in its saved workspace", bare: true, env: xdg, files: inAcme,
			args: []string{"dashboards", "tags"}, calls: []call{{req: "GET /w/acme/api/v1/dashboards/tags", asUser: true, reply: tags, loose: true}}, out: "TAG  DASHBOARDS\n",
		},
		{
			name: "--workspace moves the sign-in to another workspace", bare: true, env: xdg, files: inAcme,
			args: []string{"--workspace", "beta", "dashboards", "tags"}, calls: []call{{req: "GET /w/beta/api/v1/dashboards/tags", asUser: true, reply: tags, loose: true}}, out: "TAG  DASHBOARDS\n",
		},
		{
			name: "a sign-in that names no workspace of several is never sent to a guessed one", bare: true, env: xdg, files: unplaced,
			args: []string{"dashboards", "tags"}, code: 2, err: errNoWorkspace.Error() + "\n",
		},
		{
			name: "--workspace places it", bare: true, env: xdg, files: unplaced,
			args: []string{"--workspace", "beta", "dashboards", "tags"}, calls: []call{{req: "GET /w/beta/api/v1/dashboards/tags", asUser: true, reply: tags, loose: true}}, out: "TAG  DASHBOARDS\n",
		},
		{
			name: "it lists the workspaces to choose from", bare: true, env: xdg, files: unplaced,
			args: []string{"workspaces", "mine"}, calls: []call{{req: "GET me/workspaces", asUser: true, reply: `{"workspaces":[]}`}}, err: "You belong to no workspace\n",
		},
		{
			name: "a suspended workspace is named as suspended", bare: true, env: xdg, files: inAcme,
			args: []string{"dashboards", "tags"}, calls: unserved("suspended"), code: 1,
			err: "workspace acme is suspended until a Superuser resumes it; --workspace <slug> names another\n",
		},
		{
			name: "an unknown workspace is named", bare: true, env: xdg, files: inAcme,
			args: []string{"dashboards", "tags"}, calls: unserved(""), code: 1,
			err: "you belong to no workspace acme on this server; observebase workspaces mine lists yours\n",
		},
		{
			name: "something missing in a served workspace stays a plain not found", bare: true, env: xdg, files: inAcme,
			args: []string{"dashboards", "tags"}, code: 1, err: "not found (not_found)\n",
			calls: []call{unserved("")[0], {req: "GET /w/acme/api/v1/me", asUser: true, reply: `{"name":"Ada"}`, loose: true}},
		},
		{
			name: "a sign-in for another server is not sent", bare: true, env: xdg,
			files: map[string]string{personalConfig: strings.Replace(savedLogin("")[personalConfig], `"user":{"server":"{server}"`, `"user":{"server":"https://other.example"`, 1)},
			args:  []string{"dashboards", "tags"}, code: 1, err: msgSignIn + "\n",
		},
		{
			name: "a role that is too low names the user's role, not a key's", bare: true, env: xdg, files: savedLogin(""),
			args:  []string{"dashboards", "tags"},
			calls: []call{{req: "GET dashboards/tags", asUser: true, status: 403, reply: `{"error":"your role does not allow this","code":"forbidden_role","needed_role":"admin"}`}},
			code:  1, err: "your role does not allow this (forbidden_role)\n" + userRoleHint + "\n",
		},
		{
			name: "a folder the user cannot see is not blamed on a key", bare: true, env: xdg, files: savedLogin(""),
			args:  []string{"dashboards", "tags"},
			calls: []call{{req: "GET dashboards/tags", asUser: true, status: 403, reply: `{"error":"` + forbidden.AccessMessage + `","code":"forbidden_role"}`}},
			code:  1, err: forbidden.AccessMessage + " (forbidden_role)\n" + userAccessHint + "\n",
		},
	})
}
