package cli

import (
	"runtime"
	"testing"
)

func TestParseServerSplitsTheWorkspaceOff(t *testing.T) {
	t.Parallel()
	for _, c := range []struct {
		raw, root, workspace, err string
	}{
		{raw: "https://observebase.example", root: "https://observebase.example"},
		{raw: "https://observebase.example/w/acme", root: "https://observebase.example", workspace: "acme"},
		{raw: "https://observebase.example:443/w/acme/", root: "https://observebase.example", workspace: "acme"},
		{raw: "https://observebase.example/proxy/w/acme-2", root: "https://observebase.example/proxy", workspace: "acme-2"},
		{raw: "https://observebase.example/w/acme/d", root: "https://observebase.example/w/acme/d"},
		{raw: "https://observebase.example/w/Acme", err: `"Acme" in the server address is not a workspace slug`},
		{raw: "", err: errNoServer.Error()},
	} {
		got, err := parseServer(c.raw)
		if c.err != "" {
			if err == nil || err.Error() != c.err {
				t.Errorf("%q: error %v, want %q", c.raw, err, c.err)
			}
			continue
		}
		if err != nil || got.root.String() != c.root || got.workspace != c.workspace {
			t.Errorf("%q = %v %q %v, want %q %q", c.raw, got.root, got.workspace, err, c.root, c.workspace)
		}
	}
}

func TestTheAddressCombinesTheServerTheWorkspaceAndTheSavedKey(t *testing.T) {
	t.Parallel()
	for _, c := range []struct {
		name string
		in   settings
		base string
		err  string
	}{
		{name: "no workspace stays at the root", in: settings{server: "https://h"}, base: "https://h"},
		{name: "a workspace from the flag", in: settings{server: "https://h", workspace: "acme"}, base: "https://h/w/acme"},
		{name: "a workspace in the server address", in: settings{server: "https://h/w/acme"}, base: "https://h/w/acme"},
		{name: "the same workspace twice", in: settings{server: "https://h/w/acme", workspace: "acme"}, base: "https://h/w/acme"},
		{name: "two different workspaces", in: settings{server: "https://h/w/acme", workspace: "beta"}, err: "the server address names workspace acme and --workspace or OBSERVEBASE_WORKSPACE names beta; give one"},
		{name: "a workspace that is not a slug", in: settings{server: "https://h", workspace: "Not a slug"}, err: `"Not a slug" is not a workspace slug: lowercase letters, digits and single hyphens`},
		{name: "the saved key's workspace", in: settings{server: "https://h", keyWorkspace: "acme"}, base: "https://h/w/acme"},
		{name: "the saved key's workspace named again", in: settings{server: "https://h", workspace: "acme", keyWorkspace: "acme"}, base: "https://h/w/acme"},
		{name: "another workspace than the saved key's", in: settings{server: "https://h", workspace: "beta", keyWorkspace: "acme"}, err: "the saved key belongs to workspace acme; pass --token, or run observebase login --workspace beta"},
	} {
		got, err := c.in.address()
		switch {
		case c.err != "" && (err == nil || err.Error() != c.err):
			t.Errorf("%s: error %v, want %q", c.name, err, c.err)
		case c.err == "" && (err != nil || got.base().String() != c.base):
			t.Errorf("%s: base %v %v, want %s", c.name, got.base(), err, c.base)
		}
	}
}

func TestWorkspaceAddressesInTheCLI(t *testing.T) {
	config := "cfg/observebase/cli.json"
	xdg := map[string]string{"XDG_CONFIG_HOME": "{dir}/cfg"}
	withEnv := func(pairs ...string) map[string]string {
		env := map[string]string{"XDG_CONFIG_HOME": "{dir}/cfg"}
		for i := 0; i+1 < len(pairs); i += 2 {
			env[pairs[i]] = pairs[i+1]
		}
		return env
	}
	mine := `{"workspaces":[{"slug":"acme","name":"Acme","role":"editor","state":"active","url":"{server}/w/acme"}]}`
	underAcme := func(path string) string { return "GET /w/acme/api/v1/" + path }
	tags := `{"tags":[]}`
	opener, _ := opener(runtime.GOOS, "")
	savedAcme := map[string]string{config: `{"server":"{server}","workspace":"acme","token":"` + testKey + `"}`}
	noBrowser := "could not open the browser: " + opener + " was not found\n"
	runCases(t, []cliCase{
		{
			name:  "a saved key goes to its workspace",
			bare:  true,
			env:   xdg,
			files: savedAcme,
			args:  []string{"dashboards", "tags"},
			calls: []call{{req: underAcme("dashboards/tags"), reply: tags}},
			out:   "TAG  DASHBOARDS\n",
		},
		{
			name:  "--server at the root keeps a saved key in its workspace",
			bare:  true,
			env:   xdg,
			files: savedAcme,
			args:  []string{"--server", "{server}", "dashboards", "tags"},
			calls: []call{{req: underAcme("dashboards/tags"), reply: tags}},
			out:   "TAG  DASHBOARDS\n",
		},
		{
			name:  "OBSERVEBASE_SERVER at the root keeps a saved key in its workspace",
			bare:  true,
			env:   withEnv("OBSERVEBASE_SERVER", "{server}"),
			files: savedAcme,
			args:  []string{"dashboards", "tags"},
			calls: []call{{req: underAcme("dashboards/tags"), reply: tags}},
			out:   "TAG  DASHBOARDS\n",
		},
		{
			name:  "a saved key is not sent to another workspace",
			bare:  true,
			env:   xdg,
			files: savedAcme,
			args:  []string{"--server", "{server}/w/beta", "dashboards", "tags"},
			code:  1,
			err:   "the saved key belongs to workspace acme; pass --token, or run observebase login --workspace beta\n",
		},
		{
			name:  "open with --server goes to the saved key's workspace",
			bare:  true,
			env:   map[string]string{"XDG_CONFIG_HOME": "{dir}/cfg", "PATH": "{dir}"},
			files: savedAcme,
			args:  []string{"--server", "{server}", "open", id1},
			code:  1,
			out:   "{server}/w/acme/d/" + id1 + "\n",
			err:   noBrowser,
		},
		{
			name:  "open with OBSERVEBASE_SERVER goes to the saved key's workspace",
			bare:  true,
			env:   map[string]string{"XDG_CONFIG_HOME": "{dir}/cfg", "PATH": "{dir}", "OBSERVEBASE_SERVER": "{server}"},
			files: savedAcme,
			args:  []string{"open"},
			code:  1,
			out:   "{server}/w/acme\n",
			err:   noBrowser,
		},
		{
			name:  "doctor with --server checks the saved key's workspace",
			bare:  true,
			env:   xdg,
			files: savedAcme,
			args:  []string{"--server", "{server}", "doctor"},
			calls: []call{{req: "GET /readyz", reply: `{"status":"ok"}`, loose: true}, {req: underAcme("me"), status: 500, reply: `{"error":"down","code":"internal"}`}},
			out:   tab("CHECK\tSTATUS\tDETAIL", "server\tok\t{server}/w/acme is ready", "key\tfail\tdown (internal)", "role\tskip\t", "version\tskip\t", "datasource\tskip\t", "builtin_agent\tskip\t", "model\tskip\t"),
			code:  1,
			err:   "1 check failed\n",
		},
		{
			name:  "workspaces mine without a key uses the user sign-in at the root",
			bare:  true,
			env:   xdg,
			files: map[string]string{config: `{"server":"{server}","user":{"server":"{server}","token":"` + testKey + `","id":"` + id1 + `","expires_at":"` + at1 + `","name":"Ada"}}`},
			args:  []string{"workspaces", "mine"},
			calls: []call{{req: "GET me/workspaces", reply: mine}},
			out:   tab("SLUG\tNAME\tROLE\tSTATE\tURL", "acme\tAcme\teditor\tactive\t{server}/w/acme"),
		},
		{
			name:  "workspaces mine with neither a key nor a user sign-in says to sign in",
			bare:  true,
			env:   xdg,
			files: map[string]string{config: `{"server":"{server}"}`},
			args:  []string{"workspaces", "mine"},
			code:  1,
			err:   msgSignIn + "\n",
		},
		{
			name:  "login on a server of several workspaces saves the key's workspace",
			bare:  true,
			env:   xdg,
			args:  []string{"login", "--server", "{server}", "--with-token"},
			stdin: testKey,
			calls: []call{{req: "GET me", reply: `{"name":"Bot"}`}, {req: "GET instance", reply: `{"workspace_mode":"multi"}`}, {req: "GET me/workspaces", reply: mine}},
			out:   "Signed in to {server}/w/acme as Bot\n",
			want:  map[string]string{config: "{\n  \"server\": \"{server}\",\n  \"token\": \"" + testKey + "\",\n  \"workspace\": \"acme\"\n}\n"},
		},
		{
			name:  "login with --workspace checks the key under that workspace",
			bare:  true,
			env:   xdg,
			args:  []string{"login", "--server", "{server}", "--workspace", "acme", "--with-token"},
			stdin: testKey,
			calls: []call{{req: underAcme("me"), reply: `{"name":"Bot"}`}},
			out:   "Signed in to {server}/w/acme as Bot\n",
			want:  map[string]string{config: "{\n  \"server\": \"{server}\",\n  \"token\": \"" + testKey + "\",\n  \"workspace\": \"acme\"\n}\n"},
		},
		{
			name:  "login splits a workspace address into the server and the workspace",
			bare:  true,
			env:   xdg,
			args:  []string{"login", "--server", "{server}/w/acme/", "--with-token", "-q"},
			stdin: testKey,
			calls: []call{{req: underAcme("me"), reply: `{"name":"Bot"}`}},
			want:  map[string]string{config: "{\n  \"server\": \"{server}\",\n  \"token\": \"" + testKey + "\",\n  \"workspace\": \"acme\"\n}\n"},
		},
		{
			name:  "login with a key of another workspace says so",
			bare:  true,
			env:   xdg,
			args:  []string{"login", "--server", "{server}", "--workspace", "acme", "--with-token"},
			stdin: testKey,
			calls: []call{{req: underAcme("me"), status: 401, reply: `{"error":"no","code":"unauthorized"}`}, {req: "GET me", reply: `{"name":"Bot"}`}},
			code:  1,
			err:   "that key belongs to another workspace than acme; run observebase login without --workspace to sign in to the key's own workspace\n",
		},
		{
			name:  "login with a key valid nowhere says the key is refused",
			bare:  true,
			env:   xdg,
			args:  []string{"login", "--server", "{server}", "--workspace", "acme", "--with-token"},
			stdin: testKey,
			calls: []call{{req: underAcme("me"), status: 401, reply: `{"error":"no","code":"unauthorized"}`}, {req: "GET me", status: 401, reply: `{"error":"no","code":"unauthorized"}`}},
			code:  1,
			err:   "the server did not accept that key\n",
		},
		{
			name:  "login passes on another error from the root check",
			bare:  true,
			env:   xdg,
			args:  []string{"login", "--server", "{server}", "--workspace", "acme", "--with-token"},
			stdin: testKey,
			calls: []call{{req: underAcme("me"), status: 401, reply: `{"error":"no","code":"unauthorized"}`}, {req: "GET me", status: 500, reply: `{"error":"down","code":"internal"}`}},
			code:  1,
			err:   "down (internal)\n",
		},
		{
			name:  "login under a workspace the server does not serve",
			bare:  true,
			env:   xdg,
			args:  []string{"login", "--server", "{server}", "--workspace", "acme", "--with-token"},
			stdin: testKey,
			calls: []call{{req: underAcme("me"), status: 404, reply: `{"error":"not found","code":"not_found"}`}},
			code:  1,
			err:   "the server serves no workspace acme; check the slug\n",
		},
		{
			name:  "login refuses a server whose workspace list is not the key's one",
			bare:  true,
			env:   xdg,
			args:  []string{"login", "--server", "{server}", "--with-token"},
			stdin: testKey,
			calls: []call{{req: "GET me", reply: `{"name":"Bot"}`}, {req: "GET instance", reply: `{"workspace_mode":"multi"}`}, {req: "GET me/workspaces", reply: `{"workspaces":[]}`}},
			code:  1,
			err:   "the server did not say which workspace the key belongs to\n",
		},
		{
			name:  "login passes on a failed instance read",
			bare:  true,
			env:   xdg,
			args:  []string{"login", "--server", "{server}", "--with-token"},
			stdin: testKey,
			calls: []call{{req: "GET me", reply: `{"name":"Bot"}`}, {req: "GET instance", status: 500, reply: `{"error":"down","code":"internal"}`}},
			code:  1,
			err:   "down (internal)\n",
		},
		{
			name:  "login passes on a failed workspace list",
			bare:  true,
			env:   xdg,
			args:  []string{"login", "--server", "{server}", "--with-token"},
			stdin: testKey,
			calls: []call{{req: "GET me", reply: `{"name":"Bot"}`}, {req: "GET instance", reply: `{"workspace_mode":"multi"}`}, {req: "GET me/workspaces", status: 500, reply: `{"error":"down","code":"internal"}`}},
			code:  1,
			err:   "down (internal)\n",
		},
		{
			name:  "login refuses two different workspaces",
			bare:  true,
			env:   xdg,
			args:  []string{"login", "--server", "{server}/w/acme", "--workspace", "beta", "--with-token"},
			stdin: testKey,
			code:  2,
			err:   "the server address names workspace acme and --workspace or OBSERVEBASE_WORKSPACE names beta; give one\n",
		},
		{
			name:  "the saved workspace goes with the saved key",
			bare:  true,
			env:   xdg,
			files: map[string]string{config: `{"server":"{server}","workspace":"acme","token":"` + testKey + `"}`},
			args:  []string{"dashboards", "tags"},
			calls: []call{{req: underAcme("dashboards/tags"), reply: tags}},
			out:   "TAG  DASHBOARDS\n",
		},
		{
			name:  "the environment names the workspace of its key",
			bare:  true,
			env:   withEnv("OBSERVEBASE_SERVER", "{server}", "OBSERVEBASE_WORKSPACE", "acme", "OBSERVEBASE_TOKEN", testKey),
			files: map[string]string{config: `{"server":"{server}","workspace":"beta","token":"other"}`},
			args:  []string{"dashboards", "tags"},
			calls: []call{{req: underAcme("dashboards/tags"), reply: tags}},
			out:   "TAG  DASHBOARDS\n",
		},
		{
			name:  "a key from the environment does not take the saved workspace",
			bare:  true,
			env:   withEnv("OBSERVEBASE_TOKEN", testKey),
			files: map[string]string{config: `{"server":"{server}","workspace":"beta"}`},
			args:  []string{"dashboards", "tags"},
			calls: []call{{req: "GET dashboards/tags", reply: tags}},
			out:   "TAG  DASHBOARDS\n",
		},
		{
			name:  "the saved key is not sent to another workspace",
			bare:  true,
			env:   xdg,
			files: map[string]string{config: `{"server":"{server}","workspace":"acme","token":"` + testKey + `"}`},
			args:  []string{"--workspace", "beta", "dashboards", "tags"},
			code:  1,
			err:   "the saved key belongs to workspace acme; pass --token, or run observebase login --workspace beta\n",
		},
		{
			name:  "workspaces mine reads the list at the root",
			bare:  true,
			env:   xdg,
			files: map[string]string{config: `{"server":"{server}","workspace":"acme","token":"` + testKey + `"}`},
			args:  []string{"workspaces", "mine"},
			calls: []call{{req: "GET me/workspaces", reply: mine}},
			out:   tab("SLUG\tNAME\tROLE\tSTATE\tURL", "acme\tAcme\teditor\tactive\t{server}/w/acme"),
		},
		{name: "workspaces mine with no workspace says so", args: []string{"workspaces", "mine"}, calls: []call{{req: "GET me/workspaces", reply: `{"workspaces":[]}`}}, err: "You belong to no workspace\n"},
		{name: "workspaces mine passes on errors", args: []string{"workspaces", "mine"}, calls: []call{{req: "GET me/workspaces", status: 500, reply: `{"error":"down","code":"internal"}`}}, code: 1, err: "down (internal)\n"},
		{name: "workspaces mine --json prints the body", args: []string{"workspaces", "mine", "--json"}, calls: []call{{req: "GET me/workspaces", reply: mine}}, out: "{reply:0}\n"},
		{name: "workspaces mine needs a server", bare: true, env: xdg, args: []string{"workspaces", "mine"}, code: 1, err: errNoServer.Error() + "\n"},
		{
			name:  "login reports an unreadable workspace list",
			bare:  true,
			env:   xdg,
			args:  []string{"login", "--server", "{server}", "--with-token"},
			stdin: testKey,
			calls: []call{{req: "GET me", reply: `{"name":"Bot"}`}, {req: "GET instance", reply: `{"workspace_mode":"multi"}`}, {req: "GET me/workspaces", reply: `[]`, loose: true}},
			code:  1,
			err:   unreadableErr,
		},
		{
			name:  "doctor reports the saved key's workspace as a failed key check",
			bare:  true,
			env:   xdg,
			files: map[string]string{config: `{"server":"{server}","workspace":"acme","token":"` + testKey + `"}`},
			args:  []string{"--server", "{server}", "--workspace", "beta", "doctor"},
			calls: []call{{req: "GET /readyz", reply: `{"status":"ok"}`, loose: true}},
			out:   tab("CHECK\tSTATUS\tDETAIL", "server\tok\t{server}/w/beta is ready", "key\tfail\tthe saved key belongs to workspace acme; pass --token, or run observebase login --workspace beta", "role\tskip\t", "version\tskip\t", "datasource\tskip\t", "builtin_agent\tskip\t", "model\tskip\t"),
			code:  1,
			err:   "1 check failed\n",
		},
		{name: "workspaces needs a subcommand", args: []string{"workspaces", "nope"}, code: 2, err: "unknown command \"nope\" for observebase workspaces\n"},
		{
			name: "open links into the workspace",
			bare: true,
			env:  map[string]string{"PATH": "{dir}"},
			args: []string{"--server", "{server}/w/acme", "open", id1},
			code: 1,
			out:  "{server}/w/acme/d/" + id1 + "\n",
			err:  "could not open the browser: " + opener + " was not found\n",
		},
	})
}
