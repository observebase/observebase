package cli

import (
	"bytes"
	"encoding/json"
	"net"
	"runtime"
	"strings"
	"testing"

	"github.com/observebase/observebase/internal/agent/prompts/skill"
	observespec "github.com/observebase/observebase/pkg/spec"
	"github.com/observebase/observebase/spec/examples"
)

func TestRootCommands(t *testing.T) {
	t.Parallel()
	var bash, zsh, fish bytes.Buffer
	root := Commands()
	_ = root.GenBashCompletionV2(&bash, true)
	_ = root.GenZshCompletion(&zsh)
	_ = root.GenFishCompletion(&fish, true)
	var sample bytes.Buffer
	_ = json.Indent(&sample, examples.CheckoutServiceHealth, "", "  ")
	usageRoot := Commands()
	usageRoot.Version = "test"
	usageRoot.InitDefaultHelpCmd()
	usageRoot.InitDefaultHelpFlag()
	usageRoot.InitDefaultVersionFlag()
	usage := usageRoot.UsageString()
	runCases(t, []cliCase{
		{name: "version prints the version", args: []string{"version"}, out: "test\n"},
		{name: "--version prints the version", args: []string{"--version"}, out: "test\n"},
		{name: "version takes no argument", args: []string{"version", "x"}, code: 2, err: "unexpected argument \"x\" for observebase version\n"},
		{name: "no prompt prints the usage", args: []string{}, code: 2, err: "a prompt is required\n\n" + usage},
		{name: "an unknown flag is a usage error", args: []string{"dashboards", "list", "--nope"}, code: 2, err: "unknown flag: --nope\n"},
		{name: "an unknown flag is a usage error in JSON", args: []string{"--json", "dashboards", "list", "--nope"}, code: 2, err: `{"error":"unknown flag: --nope","code":"usage"}` + "\n"},
		{name: "one word reads as a typo", args: []string{"hello"}, code: 2, err: "\"hello\" is one word, so it reads as a mistyped command and not a prompt; run observebase --help for the commands, or write the prompt as a sentence, or quote it with a second word to send it\n"},
		{name: "a near command name reads as a typo", args: []string{"dashbaords", "list"}, code: 2, err: "unknown command \"dashbaords\", did you mean \"dashboards\"? To send these words to the agent as a prompt, quote them as one argument\n"},
		{name: "a short near word reads as a typo", args: []string{"Opem", "it"}, code: 2, err: "unknown command \"Opem\", did you mean \"open\"? To send these words to the agent as a prompt, quote them as one argument\n"},
		{name: "a blank prompt is refused", args: []string{" ", ""}, code: 2, err: "the prompt is empty\n"},
		{name: "completion prints bash", args: []string{"completion", "bash"}, out: bash.String()},
		{name: "completion prints zsh", args: []string{"completion", "zsh"}, out: zsh.String()},
		{name: "completion prints fish", args: []string{"completion", "fish"}, out: fish.String()},
		{name: "schema prints the Spec schema", args: []string{"dashboards", "schema"}, out: strings.TrimSuffix(string(observespec.Schema()), "\n") + "\n"},
		{name: "sample prints the example Spec", args: []string{"dashboards", "sample"}, out: strings.TrimSuffix(sample.String(), "\n") + "\n"},
		{name: "skill install writes the embedded skill", args: []string{"skill", "install", "--dir", "{dir}/s"}, out: "Installed {dir}/s/observebase/SKILL.md\n", want: map[string]string{"s/observebase/SKILL.md": string(skill.File())}},
		{name: "skill install reports a folder it cannot create", args: []string{"skill", "install", "--dir", "{dir}/f"}, files: map[string]string{"f/observebase": ""}, code: 1, err: "cannot create {dir}/f/observebase: mkdir {dir}/f/observebase: not a directory\n"},
		{name: "skill install reports a file it cannot write", args: []string{"skill", "install", "--dir", "{dir}/f"}, files: map[string]string{"f/observebase/SKILL.md/x": ""}, code: 1, err: "cannot write {dir}/f/observebase/SKILL.md: open {dir}/f/observebase/SKILL.md: is a directory\n"},
		{name: "a token with spaces is refused", args: []string{"--server", "{server}", "--token", "a b", "dashboards", "tags"}, bare: true, code: 1, err: "the key contains characters a key never has; check it, or run observebase login\n"},
		{name: "plain http to a remote host is refused", args: []string{"--server", "http://example.com", "--token", "k", "dashboards", "tags"}, bare: true, code: 1, err: "refusing plain http to example.com: use https, or a loopback address for local stacks\n"},
		{name: "a server with credentials is refused", args: []string{"--server", "https://u:p@example.com", "--token", "k", "dashboards", "tags"}, bare: true, code: 1, err: "the server URL must not contain credentials\n"},
		{name: "a server with a query is refused", args: []string{"--server", "https://example.com/?a=1", "--token", "k", "dashboards", "tags"}, bare: true, code: 1, err: "the server URL must not contain a query or fragment\n"},
		{name: "a server that is not a URL is refused", args: []string{"--server", "example.com", "--token", "k", "dashboards", "tags"}, bare: true, code: 1, err: "the server must be an absolute http or https URL such as https://observebase.example.com\n"},
		{name: "no server has its own code", args: []string{"--json", "--token", "k", "dashboards", "tags"}, bare: true, code: 1, err: `{"error":"` + errNoServer.Error() + `","code":"no_server"}` + "\n"},
		{name: "no server is refused", args: []string{"--token", "k", "dashboards", "tags"}, bare: true, code: 1, err: errNoServer.Error() + "\n"},
		{name: "no key asks to sign in", args: []string{"--server", "{server}", "dashboards", "tags"}, bare: true, code: 1, err: msgSignIn + "\n"},
		{name: "a 401 asks to sign in", args: []string{"--json", "dashboards", "tags"}, calls: []call{{req: "GET dashboards/tags", status: 401, reply: `{"error":"unauthorized","code":"unauthorized"}`}}, code: 1, err: `{"error":"` + msgSignIn + `","code":"unauthenticated"}` + "\n"},
		{name: "a redirect is not followed", args: []string{"dashboards", "tags"}, calls: []call{{req: "GET dashboards/tags", status: 302, header: map[string]string{"Location": "https://other.example/x"}, loose: true}}, code: 1, err: "the server answered with a redirect to other.example; observebase does not follow redirects, check the server URL\n"},
		{name: "a redirect without a location is not followed", args: []string{"dashboards", "tags"}, calls: []call{{req: "GET dashboards/tags", status: 307, loose: true}}, code: 1, err: "the server answered with a redirect; observebase does not follow redirects, check the server URL\n"},
		{name: "an error without a JSON body names the status", args: []string{"--json", "dashboards", "tags"}, calls: []call{{req: "GET dashboards/tags", status: 502, reply: "bad gateway", loose: true}}, code: 1, err: `{"error":"the server answered HTTP 502","code":"http_502"}` + "\n"},
		{name: "an error without a code prints its message", args: []string{"dashboards", "tags"}, calls: []call{{req: "GET dashboards/tags", status: 500, reply: `{"error":"boom"}`, loose: true}}, code: 1, err: "boom\n"},
		{
			name:  "an error lists at most ten issues",
			args:  []string{"dashboards", "tags"},
			calls: []call{{req: "GET dashboards/tags", status: 422, reply: `{"error":"invalid","code":"invalid_spec","issues":[` + strings.Repeat(`{"path":"/p","message":"m"},`, 11) + `{"message":"last"}]}`, loose: true}},
			code:  1,
			err:   "invalid (invalid_spec)\n" + strings.Repeat("  /p: m\n", 10) + "  and 2 more\n",
		},
		{name: "an issue without a path prints its message alone", args: []string{"dashboards", "tags"}, calls: []call{{req: "GET dashboards/tags", status: 422, reply: `{"error":"invalid","code":"invalid_spec","issues":[{"message":"no title"}]}`, loose: true}}, code: 1, err: "invalid (invalid_spec)\n  no title\n"},
		{name: "a reply over the size cap is refused", args: []string{"dashboards", "tags"}, calls: []call{{req: "GET dashboards/tags", reply: `"` + strings.Repeat("x", 32<<20) + `"`, loose: true}}, code: 1, err: "the server's response is too large\n"},
		{name: "an error carries its span in JSON", args: []string{"--json", "dashboards", "tags"}, calls: []call{{req: "GET dashboards/tags", status: 400, reply: `{"error":"bad query","code":"invalid_query","start":2,"end":5}`, loose: true}}, code: 1, err: `{"error":"bad query (invalid_query)","code":"invalid_query","start":2,"end":5}` + "\n"},
		{name: "an outbound domain error explains the allowlist", args: []string{"dashboards", "tags"}, calls: []call{{req: "GET dashboards/tags", status: 403, reply: `{"error":"blocked","code":"outbound_domain_not_allowed"}`, loose: true}}, code: 1, err: "blocked (outbound_domain_not_allowed)\n" + outboundDomainHint + "\n"},
		{name: "a hidden dashboard error explains keys", args: []string{"dashboards", "tags"}, calls: []call{{req: "GET dashboards/tags", status: 403, reply: `{"error":"you do not have access to this dashboard","code":"forbidden_role"}`, loose: true}}, code: 1, err: "you do not have access to this dashboard (forbidden_role)\n" + forbiddenAccessHint + "\n"},
		{name: "a thread exists error names the thread", args: []string{"dashboards", "tags"}, calls: []call{{req: "GET dashboards/tags", status: 409, reply: `{"error":"exists","code":"observation_thread_exists","thread_id":"` + id2 + `"}`, loose: true}}, code: 1, err: "exists (observation_thread_exists)\nAn observation has one discussion: reply to it with observebase threads reply " + id2 + " <text>.\n"},
		{name: "a thread exists error without an id says how to reply", args: []string{"dashboards", "tags"}, calls: []call{{req: "GET dashboards/tags", status: 409, reply: `{"error":"exists","code":"observation_thread_exists"}`, loose: true}}, code: 1, err: "exists (observation_thread_exists)\nAn observation has one discussion: reply to it with observebase threads reply <thread-id> <text>.\n"},
		{
			name:  "a restricted content error lists the items",
			args:  []string{"dashboards", "tags"},
			calls: []call{{req: "GET dashboards/tags", status: 409, reply: `{"error":"restricted","code":"restricted_content","items":[{"kind":"saved_search","id":"` + id2 + `","title":"S","folder_title":"F"}],"hidden":2,"unlisted":3}`, loose: true}},
			code:  1,
			err:   "restricted (restricted_content)\n  saved search " + id2 + " \"S\" in folder \"F\"\n  and 3 more not listed\n  and 2 in users' My Dashboards\n",
		},
		{name: "a restricted content error with no items adds nothing", args: []string{"dashboards", "tags"}, calls: []call{{req: "GET dashboards/tags", status: 409, reply: `{"error":"restricted","code":"restricted_content"}`, loose: true}}, code: 1, err: "restricted (restricted_content)\n"},
		{name: "a reply that is not JSON is not a server", args: []string{"dashboards", "tags"}, calls: []call{{req: "GET dashboards/tags", reply: "<html>", loose: true}}, code: 1, err: "the address answered with something that is not JSON, so it is probably not an Observebase server: check --server or OBSERVEBASE_SERVER, which is the address you open in the browser, with no extra path\n"},
		{name: "a reply of the wrong shape names a version mismatch", args: []string{"dashboards", "tags"}, calls: []call{{req: "GET dashboards/tags", reply: `{"tags":5}`, loose: true}}, code: 1, err: "the server sent a response the CLI cannot read; check that the CLI and the server versions match\n"},
	})
}

func TestAnUnreachableServerIsReported(t *testing.T) {
	t.Parallel()
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	address := listener.Addr().String()
	_ = listener.Close()
	var stdout, stderr bytes.Buffer
	code := Main([]string{"--json", "--server", "http://" + address, "--token", "k", "dashboards", "tags"}, IO{In: strings.NewReader(""), Out: &stdout, Err: &stderr}, "test")
	want := `{"error":"cannot reach the server at ` + address + `: dial tcp ` + address + `: connect: connection refused","code":"unreachable"}` + "\n"
	if code != 1 || stdout.String() != "" || stderr.String() != want {
		t.Errorf("code %d, stdout %q, stderr %q", code, stdout.String(), stderr.String())
	}
}

func TestConfigAndSignIn(t *testing.T) {
	config := "cfg/observebase/cli.json"
	xdg := map[string]string{"XDG_CONFIG_HOME": "{dir}/cfg"}
	withEnv := func(pairs ...string) map[string]string {
		env := map[string]string{"XDG_CONFIG_HOME": "{dir}/cfg"}
		for i := 0; i+1 < len(pairs); i += 2 {
			env[pairs[i]] = pairs[i+1]
		}
		return env
	}
	tags := call{req: "GET dashboards/tags", reply: `{"tags":[]}`}
	runCases(t, []cliCase{
		{name: "the environment gives the server and key", bare: true, env: withEnv("OBSERVEBASE_SERVER", "{server}", "OBSERVEBASE_TOKEN", " "+testKey+" "), args: []string{"dashboards", "tags"}, calls: []call{tags}, out: "TAG  DASHBOARDS\n"},
		{name: "the saved key is used on its own server", bare: true, env: xdg, files: map[string]string{config: `{"Server":"{server}/","TOKEN":"` + testKey + `"}`}, args: []string{"dashboards", "tags"}, calls: []call{tags}, out: "TAG  DASHBOARDS\n"},
		{name: "the saved key is not sent to another server", bare: true, env: withEnv("OBSERVEBASE_SERVER", "https://other.example:443"), files: map[string]string{config: `{"server":"{server}","token":"` + testKey + `"}`}, args: []string{"dashboards", "tags"}, code: 1, err: "the saved key belongs to {server}; pass --token or run observebase login --server https://other.example\n"},
		{name: "a saved key with an unreadable server belongs to another server", bare: true, env: withEnv("OBSERVEBASE_SERVER", "{server}"), files: map[string]string{config: `{"server":"ftp://x","token":"` + testKey + `"}`}, args: []string{"dashboards", "tags"}, code: 1, err: "the saved key belongs to another server; pass --token or run observebase login --server {server}\n"},
		{name: "a saved key with no server configured asks for one", bare: true, env: xdg, files: map[string]string{config: `{"token":"` + testKey + `"}`}, args: []string{"dashboards", "tags"}, code: 1, err: errNoServer.Error() + "\n"},
		{name: "a config that is not an object is refused", bare: true, env: xdg, files: map[string]string{config: `[1]`}, args: []string{"dashboards", "tags"}, code: 1, err: "{dir}/" + config + " is not a valid CLI config (fix or delete it): the top level must be an object\n"},
		{name: "a config with a field of the wrong type is refused", bare: true, env: xdg, files: map[string]string{config: `{"server":1}`}, args: []string{"dashboards", "tags"}, code: 1, err: "{dir}/" + config + " is not a valid CLI config (fix or delete it): field \"server\": json: cannot unmarshal number into Go value of type string\n"},
		{name: "a config with trailing data is refused", bare: true, env: xdg, files: map[string]string{config: `{} {}`}, args: []string{"dashboards", "tags"}, code: 1, err: "{dir}/" + config + " is not a valid CLI config (fix or delete it): unexpected data after the config object\n"},
		{name: "a config that is null is empty", bare: true, env: xdg, files: map[string]string{config: `null`}, args: []string{"dashboards", "tags"}, code: 1, err: errNoServer.Error() + "\n"},
		{name: "a config that is not JSON is refused", bare: true, env: xdg, files: map[string]string{config: `{"a"`}, args: []string{"dashboards", "tags"}, code: 1, err: "{dir}/" + config + " is not a valid CLI config (fix or delete it): unexpected EOF\n"},
		{name: "a config that is a directory is refused", bare: true, env: xdg, files: map[string]string{config + "/x": ""}, args: []string{"dashboards", "tags"}, code: 1, err: "read {dir}/" + config + ": read {dir}/" + config + ": is a directory\n"},
		{name: "a relative XDG_CONFIG_HOME falls back to HOME", bare: true, env: map[string]string{"XDG_CONFIG_HOME": "rel", "HOME": "{dir}"}, files: map[string]string{".config/observebase/cli.json": `{"server":"{server}","token":"` + testKey + `"}`}, args: []string{"dashboards", "tags"}, calls: []call{tags}, out: "TAG  DASHBOARDS\n"},
		{
			name:  "login checks the key and saves it with the other fields",
			bare:  true,
			env:   xdg,
			files: map[string]string{config: `{"theme":"dark","token":"old"}`},
			args:  []string{"login", "--server", "{server}/", "--with-token"},
			stdin: testKey + "\n",
			calls: []call{{req: "GET me", reply: `{"name":"Deploy bot","kind":"service_account"}`}, {req: "GET instance", reply: `{"workspace_mode":"single"}`}},
			out:   "Signed in to {server} as Deploy bot\n",
			want:  map[string]string{config: "{\n  \"server\": \"{server}\",\n  \"theme\": \"dark\",\n  \"token\": \"" + testKey + "\"\n}\n"},
		},
		{name: "login --json prints the caller", bare: true, env: withEnv("OBSERVEBASE_SERVER", "{server}"), args: []string{"login", "--with-token", "--json"}, stdin: testKey, calls: []call{{req: "GET me", reply: `{"name":"Bot"}`}, {req: "GET instance", reply: `{"workspace_mode":"single"}`}}, out: "{reply:0}\n"},
		{name: "login uses the saved server", bare: true, env: xdg, files: map[string]string{config: `{"server":"{server}"}`}, args: []string{"login", "--with-token", "-q"}, stdin: testKey, calls: []call{{req: "GET me", reply: `{"name":"Bot"}`}, {req: "GET instance", reply: `{"version":"v1"}`}}},
		{name: "login refuses a key the server rejects", bare: true, env: xdg, args: []string{"login", "--server", "{server}", "--with-token"}, stdin: testKey, calls: []call{{req: "GET me", status: 401, reply: `{"error":"no","code":"unauthorized"}`}}, code: 1, err: "the server did not accept that key\n"},
		{name: "login needs a home for its config", bare: true, env: map[string]string{"XDG_CONFIG_HOME": "", "HOME": ""}, args: []string{"login", "--server", "{server}", "--with-token"}, stdin: testKey, code: 1, err: "find the config directory: $HOME is not defined\n"},
		{name: "logout needs a home for its config", bare: true, env: map[string]string{"XDG_CONFIG_HOME": "", "HOME": ""}, args: []string{"logout"}, code: 1, err: "find the config directory: $HOME is not defined\n"},
		{name: "a command without a server needs a home for the config", bare: true, env: map[string]string{"XDG_CONFIG_HOME": "", "HOME": ""}, args: []string{"dashboards", "tags"}, code: 1, err: "find the config directory: $HOME is not defined\n"},
		{name: "login reports an unreadable caller", bare: true, env: xdg, args: []string{"login", "--server", "{server}", "--with-token"}, stdin: testKey, calls: []call{{req: "GET me", reply: `[]`, loose: true}}, code: 1, err: unreadableErr},
		{name: "login reports a config key that is not a string", bare: true, env: xdg, files: map[string]string{config: `{1:2}`}, args: []string{"login"}, code: 1, err: "{dir}/" + config + " is not a valid CLI config (fix or delete it): object member name must be a string\n"},
		{name: "login reports a config object left open", bare: true, env: xdg, files: map[string]string{config: `{"server":"a"`}, args: []string{"login"}, code: 1, err: "{dir}/" + config + " is not a valid CLI config (fix or delete it): unexpected end of JSON input\n"},
		{name: "doctor reports a config it cannot read as a failed key check", bare: true, env: xdg, files: map[string]string{config: `{1:2}`}, args: []string{"--server", "{server}", "doctor"}, calls: []call{{req: "GET /readyz", reply: `{"status":"ok"}`, loose: true}}, out: tab("CHECK\tSTATUS\tDETAIL", "server\tok\t{server} is ready", "key\tfail\t{dir}/"+config+" is not a valid CLI config (fix or delete it): object member name must be a string", "role\tskip\t", "version\tskip\t", "datasource\tskip\t", "builtin_agent\tskip\t", "model\tskip\t"), code: 1, err: "1 check failed\n"},
		{name: "login reports a config object closed as an array", bare: true, env: xdg, files: map[string]string{config: `{"server":"a"]`}, args: []string{"login"}, code: 1, err: "{dir}/" + config + " is not a valid CLI config (fix or delete it): invalid character ']' after object key:value pair\n"},
		{name: "skill install needs a home directory or --dir", bare: true, env: map[string]string{"HOME": ""}, args: []string{"skill", "install"}, code: 1, err: "cannot find your home directory; pass --dir\n"},
		{name: "skill install reports a default folder it cannot create", bare: true, env: map[string]string{"HOME": "{dir}"}, files: map[string]string{".agents": ""}, args: []string{"skill", "install"}, code: 1, err: "cannot create {dir}/.agents/skills/observebase: mkdir {dir}/.agents: not a directory\n"},
		{name: "login passes on other errors", bare: true, env: xdg, args: []string{"login", "--server", "{server}", "--with-token"}, stdin: testKey, calls: []call{{req: "GET me", status: 500, reply: `{"error":"down","code":"internal"}`}}, code: 1, err: "down (internal)\n"},
		{name: "login refuses --token", bare: true, env: xdg, args: []string{"login", "--token", "k"}, code: 2, err: "observebase login does not take --token: pipe the key in with --with-token, or omit it to be prompted\n"},
		{name: "login needs a terminal or --with-token", bare: true, env: xdg, args: []string{"login", "--server", "{server}"}, code: 2, err: "standard input is not a terminal: pipe the key in and pass --with-token\n"},
		{name: "login refuses an empty key", bare: true, env: xdg, args: []string{"login", "--server", "{server}", "--with-token"}, stdin: " \n", code: 2, err: "no key given\n"},
		{name: "login refuses a key that is too long", bare: true, env: xdg, args: []string{"login", "--server", "{server}", "--with-token"}, stdin: strings.Repeat("k", 4097), code: 2, err: "the key is too long\n"},
		{name: "login refuses a key with spaces", bare: true, env: xdg, args: []string{"login", "--server", "{server}", "--with-token"}, stdin: "a b", code: 2, err: "the key contains characters a key never has\n"},
		{name: "login needs a server", bare: true, env: xdg, args: []string{"login", "--with-token"}, code: 1, err: errNoServer.Error() + "\n"},
		{name: "login reports a config it cannot read", bare: true, env: xdg, files: map[string]string{config: `1`}, args: []string{"login"}, code: 1, err: "{dir}/" + config + " is not a valid CLI config (fix or delete it): the top level must be an object\n"},
		{name: "logout removes the key and keeps the server", bare: true, env: withEnv("OBSERVEBASE_TOKEN", "x"), files: map[string]string{config: `{"server":"https://a.example","workspace":"acme","token":"k"}`}, args: []string{"logout"}, out: "Signed out; the key stays valid until it is revoked on the server\n", err: "OBSERVEBASE_TOKEN is still set in the environment\n", want: map[string]string{config: "{\n  \"server\": \"https://a.example\"\n}\n"}},
		{name: "logout without a key says so", bare: true, env: xdg, args: []string{"logout"}, out: "No saved key\n"},
		{name: "logout reports a bad config", bare: true, env: xdg, files: map[string]string{config: `x`}, args: []string{"logout"}, code: 1, err: "{dir}/" + config + " is not a valid CLI config (fix or delete it): invalid character 'x' looking for beginning of value\n"},
	})
}

func TestDoctor(t *testing.T) {
	t.Parallel()
	ready := call{req: "GET /readyz", reply: `{"status":"ok"}`, loose: true}
	me := func(role string) call {
		return call{req: "GET me", reply: `{"name":"Bot","kind":"service_account","role":"` + role + `","builtin_agent":true,"studio":true}`}
	}
	instance := func(version string) call {
		return call{req: "GET instance", reply: `{"version":"` + version + `"}`}
	}
	datasources := call{req: "GET datasources?limit=250", reply: `{"datasources":[{"uid":"prom","type":"prometheus","healthy":true},{"uid":"loki","type":"loki","healthy":false,"message":"down","detail":"dial"}]}`}
	agent := call{req: "GET agent", reply: `{"available":true,"provider":"anthropic","model":"m1","models":["m1","m2"],"effort":"high"}`}
	skipped := []string{"key\tskip\t", "role\tskip\t", "version\tskip\t", "datasource\tskip\t", "builtin_agent\tskip\t", "model\tskip\t"}
	runCases(t, []cliCase{
		{
			name:  "doctor runs every check",
			args:  []string{"doctor"},
			calls: []call{ready, me("viewer"), instance("1.2.3"), datasources, agent},
			out: tab("CHECK\tSTATUS\tDETAIL", "server\tok\t{server} is ready", "key\tok\tBot (service_account)", "role\twarn\tviewer: this role cannot create dashboards or annotations",
				"version\tok\tCLI test, server 1.2.3", "datasource\tok\tprom (prometheus)", "datasource\tfail\tloki (loki): down (dial)", "builtin_agent\tok\ton", "model\tok\tanthropic m1, effort high; --model also takes m2"),
			code: 1,
			err:  "1 check failed\n",
		},
		{
			name:  "doctor --json prints the report",
			args:  []string{"doctor", "--json"},
			calls: []call{ready, me("admin"), {req: "GET instance", status: 500, reply: `{"error":"x","code":"internal"}`}, {req: "GET datasources?limit=250", reply: `{"datasources":[]}`}, {req: "GET agent", reply: `{"available":false}`}},
			out:   `{"ok":false,"checks":[{"check":"server","status":"ok","detail":"{server} is ready"},{"check":"key","status":"ok","detail":"Bot (service_account)"},{"check":"role","status":"ok","detail":"admin"},{"check":"version","status":"fail","detail":"x (internal)"},{"check":"datasource","status":"warn","detail":"no datasources are configured"},{"check":"builtin_agent","status":"ok","detail":"on"},{"check":"model","status":"fail","detail":"no model is connected; prompts cannot run until an Admin adds a provider in Settings, under Agents and models"}]}` + "\n",
			code:  1,
			err:   `{"error":"2 checks failed","code":"failed"}` + "\n",
		},
		{
			name:  "doctor warns when the versions differ and passes on failing reads",
			args:  []string{"doctor"},
			calls: []call{ready, me("editor"), instance(""), {req: "GET datasources?limit=250", reply: `{"x":1}`, loose: true}, {req: "GET agent", reply: `[]`, loose: true}},
			out: tab("CHECK\tSTATUS\tDETAIL", "server\tok\t{server} is ready", "key\tok\tBot (service_account)", "role\tok\teditor", "version\tok\tCLI test, server unknown",
				"datasource\twarn\tno datasources are configured", "builtin_agent\tok\ton", "model\tfail\tthe server sent a response the CLI cannot read; check that the CLI and the server versions match"),
			code: 1,
			err:  "1 check failed\n",
		},
		{name: "doctor names a stopping server", args: []string{"doctor"}, calls: []call{{req: "GET /readyz", status: 503, reply: `{"status":"x","phase":"stopping"}`, loose: true}}, out: tab(append([]string{"CHECK\tSTATUS\tDETAIL", "server\tfail\t{server} is not ready: this instance is stopping; try again once it has restarted or another instance answers"}, skipped...)...), code: 1, err: "1 check failed\n"},
		{name: "doctor names a stopping server by status", args: []string{"doctor"}, calls: []call{{req: "GET /readyz", status: 503, reply: `{"status":"stopping"}`, loose: true}}, out: tab(append([]string{"CHECK\tSTATUS\tDETAIL", "server\tfail\t{server} is not ready: this instance is stopping; try again once it has restarted or another instance answers"}, skipped...)...), code: 1, err: "1 check failed\n"},
		{name: "doctor names the failing readiness checks", args: []string{"doctor"}, calls: []call{{req: "GET /readyz", status: 503, reply: `{"status":"degraded","checks":{"redis":"error","db":"error","x":"ok"}}`, loose: true}}, out: tab(append([]string{"CHECK\tSTATUS\tDETAIL", "server\tfail\t{server} is not ready: db, redis failing"}, skipped...)...), code: 1, err: "1 check failed\n"},
		{name: "doctor says not ready without failing checks", args: []string{"doctor"}, calls: []call{{req: "GET /readyz", status: 503, reply: `{}`, loose: true}}, out: tab(append([]string{"CHECK\tSTATUS\tDETAIL", "server\tfail\t{server} is not ready"}, skipped...)...), code: 1, err: "1 check failed\n"},
		{name: "doctor names an unexpected readiness status", args: []string{"doctor"}, calls: []call{{req: "GET /readyz", status: 404, reply: `{}`, loose: true}}, out: tab(append([]string{"CHECK\tSTATUS\tDETAIL", "server\tfail\t{server} answered HTTP 404 on /readyz"}, skipped...)...), code: 1, err: "1 check failed\n"},
		{name: "doctor reports a refused key", args: []string{"doctor"}, calls: []call{ready, {req: "GET me", status: 401, reply: `{"error":"no","code":"unauthorized"}`}}, out: tab("CHECK\tSTATUS\tDETAIL", "server\tok\t{server} is ready", "key\tfail\tthe server refused the key; run observebase login", "role\tskip\t", "version\tskip\t", "datasource\tskip\t", "builtin_agent\tskip\t", "model\tskip\t"), code: 1, err: "1 check failed\n"},
		{name: "doctor reports a failing key check", args: []string{"doctor"}, calls: []call{ready, {req: "GET me", status: 500, reply: `{"error":"down","code":"internal"}`}}, out: tab("CHECK\tSTATUS\tDETAIL", "server\tok\t{server} is ready", "key\tfail\tdown (internal)", "role\tskip\t", "version\tskip\t", "datasource\tskip\t", "builtin_agent\tskip\t", "model\tskip\t"), code: 1, err: "1 check failed\n"},
		{name: "doctor reports an unreadable caller", args: []string{"doctor"}, calls: []call{ready, {req: "GET me", reply: `<`, loose: true}}, out: tab("CHECK\tSTATUS\tDETAIL", "server\tok\t{server} is ready", "key\tfail\t"+"the address answered with something that is not JSON, so it is probably not an Observebase server: check --server or OBSERVEBASE_SERVER, which is the address you open in the browser, with no extra path", "role\tskip\t", "version\tskip\t", "datasource\tskip\t", "builtin_agent\tskip\t", "model\tskip\t"), code: 1, err: "1 check failed\n"},
		{name: "doctor without a key says to log in", bare: true, args: []string{"doctor", "--server", "{server}"}, calls: []call{ready}, out: tab("CHECK\tSTATUS\tDETAIL", "server\tok\t{server} is ready", "key\tfail\tno key; run observebase login", "role\tskip\t", "version\tskip\t", "datasource\tskip\t", "builtin_agent\tskip\t", "model\tskip\t"), code: 1, err: "1 check failed\n"},
		{name: "doctor reports a malformed key", bare: true, args: []string{"doctor", "--server", "{server}", "--token", "a\tb"}, calls: []call{ready}, out: tab("CHECK\tSTATUS\tDETAIL", "server\tok\t{server} is ready", "key\tfail\tthe key contains characters a key never has; check it, or run observebase login", "role\tskip\t", "version\tskip\t", "datasource\tskip\t", "builtin_agent\tskip\t", "model\tskip\t"), code: 1, err: "1 check failed\n"},
		{name: "doctor needs a server", bare: true, args: []string{"doctor"}, code: 1, err: errNoServer.Error() + "\n"},
	})
}

func TestDoctorComparesReleaseVersions(t *testing.T) {
	t.Parallel()
	f := newFake(t, t.TempDir(), []call{
		{req: "GET /readyz", reply: `{}`, loose: true},
		{req: "GET me", reply: `{"name":"Bot","kind":"service_account","role":"admin","builtin_agent":true,"studio":true}`},
		{req: "GET instance", reply: `{"version":"v1.3.0"}`},
		{req: "GET datasources?limit=250", status: 500, reply: `{"error":"down","code":"internal"}`},
		{req: "GET agent", reply: `{"available":true,"model":"m1"}`},
	})
	var stdout, stderr bytes.Buffer
	a := &app{std: IO{In: strings.NewReader(""), Out: &stdout, Err: &stderr}, version: "v1.2.0", server: f.srv.URL, token: testKey}
	base, err := normalizeServer(f.srv.URL)
	if err != nil {
		t.Fatal(err)
	}
	a.version = "1.2.0"
	got := a.diagnose(t.Context(), base.String(), a.keylessClient(address{root: base}))
	want := doctorReport{OK: false, Checks: []checkResult{
		{"server", checkOK, base.String() + " is ready"},
		{"key", checkOK, "Bot (service_account)"},
		{"role", checkOK, "admin"},
		{"version", checkWarn, "the CLI is 1.2.0 and the server v1.3.0"},
		{"datasource", checkFail, "down (internal)"},
		{"builtin_agent", checkOK, "on"},
		{"model", checkOK, "m1"},
	}}
	if !equalJSON(t, got, want) {
		t.Errorf("report %+v, want %+v", got, want)
	}
}

func equalJSON(t *testing.T, got, want any) bool {
	t.Helper()
	g, err := json.Marshal(got)
	if err != nil {
		t.Fatal(err)
	}
	w, err := json.Marshal(want)
	if err != nil {
		t.Fatal(err)
	}
	return string(g) == string(w)
}

func TestOpen(t *testing.T) {
	browserOpener, _ := opener(runtime.GOOS, "")
	bin := t.TempDir()
	writeScript(t, bin+"/"+browserOpener, "#!/bin/sh\necho \"$@\" >> \""+bin+"/opened\"\n")
	failing := t.TempDir()
	writeScript(t, failing+"/"+browserOpener, "#!/bin/sh\nexit 3\n")
	path := map[string]string{"PATH": bin}
	runCases(t, []cliCase{
		{name: "open opens the server", env: path, args: []string{"open"}, out: "{server}\n"},
		{name: "open opens a dashboard by id", env: path, args: []string{"open", id1}, out: "{server}/d/" + id1 + "\n"},
		{name: "open opens a Grafana uid", env: path, args: []string{"open", "--json", "checkout-overview"}, out: `{"url":"{server}/d/checkout-overview"}` + "\n"},
		{name: "open opens an address on the server", env: path, args: []string{"open", "{server}/o/x?y=1"}, out: "{server}/o/x?y=1\n"},
		{name: "open refuses an address on another server", env: path, args: []string{"open", "https://evil.example/x"}, code: 2, err: "https://evil.example/x is not on {server}\n"},
		{name: "open refuses what is not an address", env: path, args: []string{"open", "not an id"}, code: 2, err: "\"not an id\" is not a dashboard id, a Grafana uid or an http(s) address\n"},
		{name: "open takes one argument", env: path, args: []string{"open", "a", "b"}, code: 2, err: "observebase open takes at most one dashboard id, Grafana uid or address\n"},
		{name: "open reports a missing opener", env: map[string]string{"PATH": t.TempDir()}, args: []string{"open"}, out: "{server}\n", code: 1, err: "could not open the browser: " + browserOpener + " was not found\n"},
		{name: "open reports a failing opener", env: map[string]string{"PATH": failing}, args: []string{"open"}, out: "{server}\n", code: 1, err: "could not open the browser: " + browserOpener + " failed: exit status 3\n"},
		{name: "open reads the saved server", bare: true, env: map[string]string{"PATH": bin, "XDG_CONFIG_HOME": "{dir}"}, files: map[string]string{"observebase/cli.json": `{"server":"{server}"}`}, args: []string{"open"}, out: "{server}\n"},
		{name: "open needs a server", bare: true, env: map[string]string{"PATH": bin, "XDG_CONFIG_HOME": "{dir}"}, args: []string{"open"}, code: 1, err: errNoServer.Error() + "\n"},
		{name: "open reports a bad saved config", bare: true, env: map[string]string{"PATH": bin, "XDG_CONFIG_HOME": "{dir}"}, files: map[string]string{"observebase/cli.json": `1`}, args: []string{"open"}, code: 1, err: "{dir}/observebase/cli.json is not a valid CLI config (fix or delete it): the top level must be an object\n"},
	})
}

func TestOpenerPerPlatform(t *testing.T) {
	t.Parallel()
	for goos, want := range map[string][]string{
		"darwin":  {"open", "https://a.example/d/x"},
		"windows": {"rundll32", "url.dll,FileProtocolHandler", "https://a.example/d/x"},
		"linux":   {"xdg-open", "https://a.example/d/x"},
	} {
		name, args := opener(goos, "https://a.example/d/x")
		if got := append([]string{name}, args...); strings.Join(got, " ") != strings.Join(want, " ") {
			t.Errorf("%s: %v, want %v", goos, got, want)
		}
	}
	if err := openInBrowser("linux", "javascript:alert(1)"); err == nil || err.Error() != "the address is not an http(s) URL" {
		t.Errorf("a javascript address: %v", err)
	}
}
