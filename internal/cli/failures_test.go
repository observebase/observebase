package cli

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
	"testing/iotest"

	"github.com/spf13/cobra"
)

const (
	badIDErr      = "\"x\" is not a valid id\n"
	badKeyErr     = "the key contains characters a key never has; check it, or run observebase login\n"
	notFoundErr   = "not found (not_found)\n"
	hangupErr     = "cannot reach the server at {host}: EOF\n"
	cutErr        = "cannot reach the server at {host}: unexpected EOF\n"
	unreadableErr = "the server sent a response the CLI cannot read; check that the CLI and the server versions match\n"
)

var (
	failing    = call{req: "*", status: 404, reply: notFound, loose: true}
	unreadable = call{req: "*", reply: `[]`, loose: true}
	hangup     = call{req: "*", hangup: true}
)

func answered(reply string) call { return call{req: "*", reply: reply, loose: true} }

func withBadKey(c cliCase) cliCase {
	c.bare = true
	c.args = append([]string{"--server", "http://127.0.0.1:1", "--token", "bad key"}, c.args...)
	c.code, c.err = 1, badKeyErr
	return c
}

func TestEveryCommandGroupPrintsItsHelpWhenRunAlone(t *testing.T) {
	t.Parallel()
	runsAlone := map[string]bool{"health": true, "models": true, "settings": true, "traces": true}
	var groups [][]string
	var walk func(*cobra.Command, []string)
	walk = func(c *cobra.Command, path []string) {
		for _, sub := range c.Commands() {
			if !sub.HasSubCommands() {
				continue
			}
			if !runsAlone[sub.Name()] {
				groups = append(groups, append(slices.Clone(path), sub.Name()))
			}
			walk(sub, append(slices.Clone(path), sub.Name()))
		}
	}
	walk(Commands(), nil)
	if len(groups) < 20 {
		t.Fatalf("found only %d command groups", len(groups))
	}
	for _, group := range groups {
		var out, errOut bytes.Buffer
		code := Main(group, IO{In: strings.NewReader(""), Out: &out, Err: &errOut}, "test")
		if code != 0 || !strings.Contains(out.String(), "Usage:\n  observebase "+strings.Join(group, " ")) || errOut.Len() != 0 {
			t.Errorf("%v = %d\n%s%s", group, code, out.String(), errOut.String())
		}
	}
}

func TestCommandsReadAHelpFlagAfterTheIDAsAskingForHelp(t *testing.T) {
	t.Parallel()
	for _, args := range [][]string{{"threads", "reply", id2, "-h"}, {"threads", "edit", id3, "--help"}, {"saved-searches", "rename", id1, "-h"}, {"chats", "post", id1, "--help"}} {
		var out, errOut bytes.Buffer
		code := Main(args, IO{In: strings.NewReader(""), Out: &out, Err: &errOut}, "test")
		if code != 0 || !strings.Contains(out.String(), "Usage:\n  observebase "+strings.Join(args[:2], " ")) || errOut.Len() != 0 {
			t.Errorf("%v = %d\n%s%s", args, code, out.String(), errOut.String())
		}
	}
}

func TestCommandsStopAtABadIDAKeyTheyCannotSendOrAFailedRequest(t *testing.T) {
	t.Parallel()
	dashboard := `{"dashboard":{"id":"` + id1 + `","title":"T"},"version":{"version":3}}`
	_, viewErr := withViewCount([]byte(`[]`), dashboardViews{})
	cases := []cliCase{
		{name: "revisions refuses a bad dashboard id", args: []string{"dashboards", "revisions", "x"}, code: 2, err: badIDErr},
		{name: "revisions reports a failed list", args: []string{"dashboards", "revisions", id1}, calls: []call{failing}, code: 1, err: notFoundErr},
		{name: "revisions reports an unreadable revision", args: []string{"dashboards", "revisions", id1, id2}, calls: []call{unreadable}, code: 1, err: unreadableErr},
		{name: "viewers refuses a bad dashboard id", args: []string{"dashboards", "viewers", "x"}, code: 2, err: badIDErr},
		{name: "viewers reports a failed request", args: []string{"dashboards", "viewers", id1}, calls: []call{failing}, code: 1, err: notFoundErr},
		{name: "move refuses a bad dashboard id", args: []string{"dashboards", "move", "x", "--folder", id2}, code: 2, err: badIDErr},
		{name: "duplicate refuses a bad dashboard id", args: []string{"dashboards", "duplicate", "x", "--title", "T"}, code: 2, err: badIDErr},
		{name: "restore refuses a bad dashboard id", args: []string{"dashboards", "restore", "x", "--version", "1"}, code: 2, err: badIDErr},
		{name: "restore reports a failed read of the latest version", args: []string{"dashboards", "restore", id1, "--version", "1"}, calls: []call{failing}, code: 1, err: notFoundErr},
		{name: "restore reports an unreadable latest version", args: []string{"dashboards", "restore", id1, "--version", "1"}, calls: []call{unreadable}, code: 1, err: unreadableErr},
		{name: "diff refuses a bad dashboard id", args: []string{"dashboards", "diff", "x"}, code: 2, err: badIDErr},
		{name: "panels refuses a bad dashboard id", args: []string{"dashboards", "panels", "x", "--summary", "s", "--remove", "p1"}, code: 2, err: badIDErr},
		{name: "panels reports a failed read of the latest version", args: []string{"dashboards", "panels", id1, "--summary", "s", "--remove", "p1"}, calls: []call{failing}, code: 1, err: notFoundErr},
		{name: "list reports a failed page", args: []string{"dashboards", "list"}, calls: []call{failing}, code: 1, err: notFoundErr},
		{name: "show reports a failed read", args: []string{"dashboards", "show", id1}, calls: []call{failing}, code: 1, err: notFoundErr},
		{name: "show reports failed views", args: []string{"dashboards", "show", id1}, calls: []call{answered(dashboard), failing}, code: 1, err: notFoundErr},
		{name: "show reports unreadable views", args: []string{"dashboards", "show", id1}, calls: []call{answered(dashboard), unreadable}, code: 1, err: unreadableErr},
		{name: "show reports an unreadable dashboard", args: []string{"dashboards", "show", id1}, calls: []call{unreadable, answered(`{"view_count":1,"window_days":30}`)}, code: 1, err: unreadableErr},
		{name: "show --json reports an unreadable dashboard", args: []string{"dashboards", "show", id1, "--json"}, calls: []call{unreadable, answered(`{"view_count":1,"window_days":30}`)}, code: 1, err: errorJSON(viewErr, viewErr.Error()) + "\n"},
		{name: "show leaves out a datasource it cannot read and an unset manager", args: []string{"dashboards", "show", id1}, calls: []call{answered(`{"dashboard":{"id":"` + id1 + `","title":"T"},"version":{"version":1,"spec":{"panels":[{"id":"p","type":"stat","title":"S","datasource":5}]}}}`), answered(`{"view_count":0,"window_days":30}`)}, out: "Title    T\nID       " + id1 + "\nFolder   \nURL      {server}/d/" + id1 + "/t\nVersion  1\nViews    0 in the last 30 days\nAuthor   \nSummary  \n\n" + tab("PANEL\tTYPE\tDATASOURCE\tTITLE", "p\tstat\t\tS")},
		{name: "show --version reports the first failure when the latest cannot be read", args: []string{"dashboards", "show", id1, "--version", "9"}, calls: []call{failing, unreadable}, code: 1, err: notFoundErr},
		{name: "diff reports a failure other than a missing version as it is", args: []string{"dashboards", "diff", id1, "--to", "2"}, calls: []call{{req: "*", status: 409, reply: `{"error":"busy","code":"conflict"}`, loose: true}}, code: 1, err: "busy (conflict)\n"},
		{name: "panels refuses a patch file over its cap", args: []string{"dashboards", "panels", id1, "--summary", "s", "--file", "{dir}/big.json"}, files: map[string]string{"big.json": strings.Repeat(" ", maxPatchFileBytes+1)}, code: 2, err: "{dir}/big.json is larger than 4 MiB\n"},
		{name: "versions refuses a bad dashboard id", args: []string{"dashboards", "versions", "x"}, code: 2, err: badIDErr},
		{name: "versions reports a failed page", args: []string{"dashboards", "versions", id1}, calls: []call{failing}, code: 1, err: notFoundErr},
		{name: "delete refuses a bad dashboard id", args: []string{"dashboards", "delete", "x", "--yes"}, code: 2, err: badIDErr},
		withBadKey(cliCase{name: "list needs a key it can send", args: []string{"dashboards", "list"}}),
		withBadKey(cliCase{name: "show needs a key it can send", args: []string{"dashboards", "show", id1}}),
		withBadKey(cliCase{name: "versions needs a key it can send", args: []string{"dashboards", "versions", id1}}),
		withBadKey(cliCase{name: "delete needs a key it can send", args: []string{"dashboards", "delete", id1, "--yes"}}),
		withBadKey(cliCase{name: "revisions needs a key it can send", args: []string{"dashboards", "revisions", id1}}),
		withBadKey(cliCase{name: "diff needs a key it can send", args: []string{"dashboards", "diff", id1}}),
		withBadKey(cliCase{name: "restore needs a key it can send", args: []string{"dashboards", "restore", id1, "--version", "1"}}),
		withBadKey(cliCase{name: "chats list needs a key it can send", args: []string{"chats", "list"}}),
		withBadKey(cliCase{name: "chats scope needs a key it can send", args: []string{"chats", "scope", id1, "--clear"}}),
		withBadKey(cliCase{name: "chats pin needs a key it can send", args: []string{"chats", "pin", id1}}),
		withBadKey(cliCase{name: "chats archive needs a key it can send", args: []string{"chats", "archive", id1, "--yes"}}),
		withBadKey(cliCase{name: "rerun needs a key it can send", args: []string{"rerun", id1, "--live"}}),
		withBadKey(cliCase{name: "conclude needs a key it can send", args: []string{"conclude", id1}}),
		withBadKey(cliCase{name: "resume needs a key it can send", args: []string{"resume", id1}}),
		withBadKey(cliCase{name: "cancel needs a key it can send", args: []string{"cancel", id1}}),
		withBadKey(cliCase{name: "save-answer needs a key it can send", args: []string{"save-answer", id1}}),
		withBadKey(cliCase{name: "continue needs a key it can send", args: []string{"continue", id1}}),
		withBadKey(cliCase{name: "retry needs a key it can send", args: []string{"retry", id1}}),
		withBadKey(cliCase{name: "status needs a key it can send", args: []string{"status", id1}}),
		withBadKey(cliCase{name: "runs archive needs a key it can send", args: []string{"runs", "archive", id1}}),
		withBadKey(cliCase{name: "runs unarchive needs a key it can send", args: []string{"runs", "unarchive", id1}}),
		withBadKey(cliCase{name: "health needs a key it can send", args: []string{"health"}}),
		withBadKey(cliCase{name: "health repair needs a key it can send", args: []string{"health", "repair", id1}}),
		withBadKey(cliCase{name: "health run needs a key it can send", args: []string{"health", "run"}}),
		withBadKey(cliCase{name: "permissions grant needs a key it can send", args: []string{"folders", "permissions", "grant", id1, "--group", "g", "--level", "view"}}),
		withBadKey(cliCase{name: "permissions revoke needs a key it can send", args: []string{"folders", "permissions", "revoke", id1, "--group", "g", "--yes"}}),
		withBadKey(cliCase{name: "permissions open needs a key it can send", args: []string{"folders", "permissions", "open", id1, "--yes"}}),
		withBadKey(cliCase{name: "permissions admins-only needs a key it can send", args: []string{"folders", "permissions", "admins-only", id1, "--yes"}}),
		withBadKey(cliCase{name: "viewers needs a key it can send", args: []string{"dashboards", "viewers", id1}}),
		{name: "activity reports a failed page", args: []string{"activity"}, calls: []call{failing}, code: 1, err: notFoundErr},
		{name: "threads list reports a failed page", args: []string{"threads", "list", id1}, calls: []call{failing}, code: 1, err: notFoundErr},
		{name: "label-values reports a failed request", args: []string{"datasources", "label-values", "loki", "job"}, calls: []call{failing}, code: 1, err: notFoundErr},
		{name: "chats list reports a failed page", args: []string{"chats", "list"}, calls: []call{failing}, code: 1, err: notFoundErr},
		{name: "runs list reports a failed page", args: []string{"runs", "list"}, calls: []call{failing}, code: 1, err: notFoundErr},
		{name: "saved-searches move reports a failed request", args: []string{"saved-searches", "move", id1, "--folder", id2}, calls: []call{failing}, code: 1, err: notFoundErr},
		{name: "permissions show reports an unreadable answer", args: []string{"folders", "permissions", "show", id1}, calls: []call{unreadable}, code: 1, err: unreadableErr},
		{name: "public-links list reports an unreadable answer", args: []string{"dashboards", "public-links", "list", id1}, calls: []call{unreadable}, code: 1, err: unreadableErr},
		{name: "rca-links list reports an unreadable answer", args: []string{"observations", "rca-links", "list", id1, "1"}, calls: []call{unreadable}, code: 1, err: unreadableErr},
		{name: "cancel reports an unreadable answer", args: []string{"cancel", id1}, calls: []call{unreadable}, code: 1, err: unreadableErr},
		{name: "health repair reports an unreadable answer", args: []string{"health", "repair", id1}, calls: []call{unreadable}, code: 1, err: unreadableErr},
		{name: "conclude reports a server that hung up", args: []string{"conclude", id1}, calls: []call{hangup}, code: 1, err: hangupErr},
		{name: "save-answer reports a server that hung up", args: []string{"save-answer", id1}, calls: []call{hangup}, code: 1, err: hangupErr},
		{name: "cancel reports a server that hung up", args: []string{"cancel", id1}, calls: []call{hangup}, code: 1, err: hangupErr},
		{name: "retry reports a server that hung up", args: []string{"retry", id1}, calls: []call{hangup}, code: 1, err: hangupErr},
		{name: "import reports a server that hung up", args: []string{"import", "{dir}/d.json"}, files: map[string]string{"d.json": `{"title":"T","panels":[]}`}, calls: []call{hangup}, code: 1, err: hangupErr},
		{name: "activity --follow reports a server that hung up", args: []string{"activity", "--follow"}, calls: []call{hangup}, code: 1, err: hangupErr},
		{name: "dashboards show reports a reply cut short", args: []string{"dashboards", "show", id1}, calls: []call{{req: "*", cut: true}}, code: 1, err: cutErr},
		{name: "audit export reports an error reply cut short", args: []string{"audit", "export", "--file", "{dir}/a.jsonl"}, calls: []call{{req: "*", cut: true, status: 404}}, code: 1, err: cutErr},
		{name: "doctor reports a server that hung up", args: []string{"doctor"}, calls: []call{hangup}, out: doctorFails("EOF"), code: 1, err: "1 check failed\n"},
		{name: "doctor reports a readiness reply cut short", args: []string{"doctor"}, calls: []call{{req: "*", cut: true}}, out: doctorFails("unexpected EOF"), code: 1, err: "1 check failed\n"},
		{name: "activity reports an event whose data is not an object", args: []string{"activity"}, calls: []call{{req: "GET activity?limit=20", reply: `{"activity":[` + activityEventJSON(1, "run.queued", `1`) + `],"next_cursor":null}`, loose: true}}, code: 1, err: unreadableErr},
		{name: "audit export reports a file it cannot move into place", args: []string{"audit", "export", "--file", "{dir}/out"}, files: map[string]string{"out/keep": "x"}, calls: []call{{req: "GET audit/export?format=ndjson", header: map[string]string{"Content-Type": "application/x-ndjson"}, reply: "{\"a\":1}\n", loose: true}}, code: 1, err: "move {dir}/out.partial to {dir}/out: rename {dir}/out.partial {dir}/out: file exists\n"},
		{name: "conclude of a run in no state says only why not", args: []string{"conclude", id1}, calls: []call{{req: "POST runs/" + id1 + "/conclude", status: 409, reply: `{"error":"no","code":"not_concludable"}`, loose: true}}, code: 1, err: "run " + id1 + " is not a running investigation or one stopped at its call budget, so it cannot be asked to conclude\n"},
		{name: "threads add refuses a bad anchor", args: []string{"threads", "open", "--on", "dashboard:" + id1, "--at", "nope", "x"}, code: 2, err: "--at: " + anchorError("nope") + "\n"},
		{name: "threads reply refuses a bad block", args: []string{"threads", "reply", "--block", "b", id2, "a"}, code: 2, err: "\"b\" is not a valid id\n"},
		{
			name:  "doctor passes when every check passes",
			args:  []string{"doctor"},
			calls: []call{{req: "GET /readyz", reply: `{"status":"ok"}`, loose: true}, {req: "GET me", reply: `{"name":"Bot","kind":"service_account","role":"admin","builtin_agent":true,"studio":true}`}, {req: "GET instance", reply: `{"version":"1.2.3"}`}, {req: "GET datasources?limit=250", reply: `{"datasources":[{"uid":"prom","type":"prometheus","healthy":true}]}`}, {req: "GET agent", reply: `{"available":true,"provider":"anthropic","model":"m1","models":["m1"]}`}},
			out:   tab("CHECK\tSTATUS\tDETAIL", "server\tok\t{server} is ready", "key\tok\tBot (service_account)", "role\tok\tadmin", "version\tok\tCLI test, server 1.2.3", "datasource\tok\tprom (prometheus)", "builtin_agent\tok\ton", "model\tok\tanthropic m1"),
		},
		{
			name:  "doctor fails the checks whose replies it cannot read",
			args:  []string{"doctor"},
			calls: []call{{req: "GET /readyz", reply: `{"status":"ok"}`, loose: true}, {req: "GET me", reply: `{"name":"Bot","kind":"service_account","role":"admin","builtin_agent":true,"studio":true}`}, {req: "GET instance", reply: `[]`, loose: true}, {req: "GET datasources?limit=250", reply: `[]`, loose: true}, {req: "GET agent", status: 500, reply: `{"error":"down","code":"internal"}`}},
			out:   tab("CHECK\tSTATUS\tDETAIL", "server\tok\t{server} is ready", "key\tok\tBot (service_account)", "role\tok\tadmin", "version\tfail\t"+strings.TrimSuffix(unreadableErr, "\n"), "datasource\tfail\t"+strings.TrimSuffix(unreadableErr, "\n"), "builtin_agent\tok\ton", "model\tfail\tdown (internal)"),
			code:  1,
			err:   "3 checks failed\n",
		},
		{
			name: "datasources services lists a few services in full",
			args: []string{"datasources", "services", "--window", "1h"},
			calls: []call{
				{req: "GET datasources?limit=250", reply: `{"datasources":[{"uid":"loki","type":"loki"}]}`},
				{req: "GET datasources/loki/services?signal=logs&window=1h", reply: `{"datasource":"loki","signal":"logs","field":"service_name","window_seconds":3600,"services":["a","b"]}`},
			},
			out: tab("DATASOURCE\tTYPE\tSIGNAL\tFIELD\tSERVICES", "loki\tloki\tlogs\tservice_name\ta, b"),
		},
		{
			name:  "datasources services --json prints an empty list when no source holds the service",
			args:  []string{"--json", "datasources", "services", "--service", "pay"},
			calls: []call{{req: "GET datasources?limit=250", reply: `{"datasources":[{"uid":"tempo","type":"tempo"}]}`}, {req: "GET datasources/tempo/services?signal=traces", reply: `{"datasource":"tempo","signal":"traces","field":"f","window_seconds":3600,"services":["cart"]}`}},
			out:   `{"sources":[]}` + "\n",
		},
		{name: "grafana import reports a state it does not know", args: []string{"grafana", "import", id1, "--all"}, calls: []call{{req: "POST grafana/" + id1 + "/imports", body: `{"folders":"all"}`, status: 202, reply: grafanaSync("paused"), loose: true}}, out: "3 done, 1 skipped, 0 failed of 5\n", code: 1, err: "the import stopped in a state this CLI does not know: paused\n"},
		{
			name:  "health lists a dashboard never repaired without the recheck note",
			args:  []string{"health"},
			calls: []call{{req: "GET dashboard-health?limit=50", reply: `{"dashboards":[{"id":"` + id1 + `","title":"A","folder":{"title":"F"},"state":"failing","problems":[]}],"next_cursor":null,"job":{}}`}},
			out:   tab("ID\tDASHBOARD\tFOLDER\tSTATE\tKIND\tPANEL OR VARIABLE\tCHECKED\tREPAIR", id1+"\tA\tF\tfailing\t-\t-\t-\t-") + "No health check has run yet.\n",
		},
		{
			name:  "an answer names a cause by its namespace",
			args:  []string{"why slow"},
			calls: []call{{req: "POST runs", body: `{"prompt":"why slow"}`, status: 202, reply: request(`,"state":"queued"`)}, {req: "GET runs/" + id1, reply: request(`,"state":"succeeded","prompt":"why slow","finding":{"title":"Answer","markdown":"ok","url":"","causes":[{"component":{"name":"cache","namespace":"prod"},"mechanism":"evictions","stated":false}]}`)}},
			out:   "Answer\n\nUnconfirmed cause: prod/cache - evictions\n\nok\n\nThis answer is kept in the chat only. Save it as an observation: observebase save-answer " + id1 + "\n",
		},
		{
			name:  "import shows a short reason in full",
			args:  []string{"import", "{dir}/g.json"},
			files: map[string]string{"g.json": `{"title":"G"}`},
			calls: []call{{req: "POST imports", body: `{"json":"{\"title\":\"G\"}","refuse_existing":true}`, status: 201, reply: `{"dashboard":{"id":"` + id1 + `","title":"Checkout","folder":{"title":"Shop"}},"import":{"title":"G","report":{"counts":{"total":1,"partial":1},"panels":[{"title":"B","source_type":"table","status":"partial","reasons":["no unit"]}]}},"folder_note":null}`}},
			out:   "{server}/d/" + id1 + "/checkout\n",
			err:   "Imported \"G\": 1 panels, 0 imported, 1 partial, 0 placeholders, 0 unverified\nFolder: Shop\n" + tab("STATUS\tPANEL\tTYPE\tREASON", "partial\tB\ttable\tno unit"),
		},
		{
			name:  "observations show marks a block whose body it cannot read",
			args:  []string{"o", "show", id1},
			calls: []call{{req: "GET observations/" + id1, reply: `{"observation":{"id":"` + id1 + `","title":"Disk","state":"open","url":"u","blocks":[{"id":"` + id2 + `","kind":"text","state":"live","position":0,"width":"full","version":1,"body":"x"}]}}`, loose: true}},
			out:   tab("Title\tDisk", "State\topen", "Summary\t-", "URL\tu") + "\n" + tab("POS\tID\tKIND\tSTATE\tVERSION\tWIDTH\tHEIGHT\tRANGE\tCONTENT", "0\t"+id2+"\ttext\tlive\t1\tfull\tauto\t-\t-"),
		},
		{
			name:  "runs list marks a run without an anchor",
			args:  []string{"runs", "list"},
			calls: []call{{req: "GET runs?limit=50", reply: `{"requests":[{"id":"` + id1 + `","state":"failed","intent":"ask","title":"T"}],"next_cursor":null}`, loose: true}},
			out:   tab("ID\tSTATE\tINTENT\tDASHBOARD\tAT\tTITLE", id1+"\tFailed\task\t-\t-\tT"),
		},
		{
			name:  "logs keeps an Elasticsearch page whose frames have no fields or values",
			args:  []string{"logs", "x", "--datasource", "es"},
			calls: []call{listDatasourcesCall, {req: "POST datasources/es/query", body: `{"query":"x","kind":"instant","from":"now-1h","to":"now","page_size":100,"page":1}`, reply: `{"frames":[{},{"fields":[{"name":"message"}]}]}`, loose: true}},
			err:   "No log lines between now-1h and now\n",
		},
		{
			name: "a run that restarts prints only the steps of its latest attempt",
			args: []string{"a b"},
			calls: []call{
				{req: "POST runs", body: `{"prompt":"a b"}`, status: 202, reply: request(`,"state":"queued"`)},
				{req: "GET runs/" + id1, reply: request(`,"state":"running","steps":[{"at":"2026-01-02T03:04:06Z","attempt":1,"phase":"lint","message":"one"}]`)},
				{req: "GET runs/" + id1, reply: request(`,"state":"failed","error":"x","steps":[{"at":"2026-01-02T03:04:06Z","attempt":1,"phase":"lint","message":"one"},{"at":"2026-01-02T03:04:07Z","attempt":2,"phase":"write","message":"two"}]`)},
			},
			code: 1,
			err:  "  lint  one\n  write  two\nobservebase failed: x\n",
		},
		{
			name:  "--timeout gives up while waiting for the next poll",
			args:  []string{"a b", "--timeout", "500ms"},
			calls: []call{{req: "POST runs", body: `{"prompt":"a b"}`, status: 202, reply: request(`,"state":"queued"`)}, {req: "GET runs/" + id1, reply: request(`,"state":"running"`), maybe: true}},
			code:  1,
			err:   "gave up after 500ms; the run continues on the server: observebase status " + id1 + "\n",
		},
		{
			name: "logs --tail skips older lines and reconnects from the newest after a busy stream",
			args: []string{"logs", "x", "--datasource", "loki", "--tail"},
			calls: []call{
				listDatasourcesCall,
				{req: "POST datasources/loki/query", body: `{"query":"x","kind":"range","from":"now-1h","to":"now","limit":100}`, reply: framesJSON(frameJSON("", `{}`, fld("Time", "time", `[1000]`), fld("body", "string", `["one"]`)))},
				{req: "GET datasources/loki/tail?from=1970-01-01T00%3A00%3A01Z&query=x", reply: "retry: 1\n\nevent: lines\ndata: " + framesJSON(frameJSON("", `{}`, fld("Time", "time", `[500,2000]`), fld("body", "string", `["old","two"]`))) + "\n\n"},
				{req: "GET datasources/loki/tail?from=1970-01-01T00%3A00%3A02Z&query=x", status: 500, reply: `{"error":"busy","code":"internal"}`},
				{req: "GET datasources/loki/tail?from=1970-01-01T00%3A00%3A02Z&query=x", status: 400, reply: `{"error":"bad","code":"invalid_request"}`},
			},
			code: 1,
			out:  "1970-01-01T00:00:01.000Z  one\n1970-01-01T00:00:02.000Z  two\n",
			err:  "bad (invalid_request)\n",
		},
		{
			name:  "activity --follow gives up on a stream that keeps breaking",
			args:  []string{"activity", "--follow"},
			calls: []call{{req: "GET activity?limit=20", reply: `{"activity":[],"next_cursor":null}`}, {req: "GET activity/stream", cut: true, reply: "retry: 1\n\n"}, {req: "GET activity/stream", cut: true}, {req: "GET activity/stream", cut: true}},
			code:  1,
			err:   cutErr,
		},
		{name: "a short unknown word is not matched to a command", args: []string{"abc"}, code: 2, err: "\"abc\" is one word, so it reads as a mistyped command and not a prompt; run observebase --help for the commands, or write the prompt as a sentence, or quote it with a second word to send it\n"},
		{
			name: "traces starts the tree at its earliest span and shows a repeated span once",
			args: []string{"traces", "0123456789abcdef", "--datasource", "jaeger"},
			calls: []call{listDatasourcesCall, {req: "POST datasources/jaeger/query", body: `{"query":"0123456789abcdef","kind":"range","from":"now-24h","to":"now","limit":1000}`, reply: framesJSON(frameJSON("", `{}`,
				fld("TraceId", "string", `["0123456789abcdef","0123456789abcdef","0123456789abcdef"]`),
				fld("SpanId", "string", `["a","b","a"]`),
				fld("ParentSpanId", "string", `["","a",""]`),
				fld("SpanName", "string", `["GET /","sql","again"]`),
				fld("ServiceName", "string", `["checkout","db","checkout"]`),
				fld("StartTime", "time", `[1000,900,1100]`),
				fld("Duration", "number", `[1000000000,100000000,1000000]`),
				fld("StatusCode", "string", `["Ok","Ok","Ok"]`),
			))}},
			out: "Trace 0123456789abcdef  2 spans  1.10s  checkout GET /\n" + tab("SERVICE\tSPAN\tSTART\tDURATION\tSTATUS", "checkout\tGET /\t+100.0ms\t1.00s\tok", "db\t  sql\t+0µs\t100.0ms\tok"),
		},
		withBadKey(cliCase{name: "dashboards export", args: []string{"dashboards", "export", "F"}}),
		{name: "dashboards export reports an unreadable folder list", args: []string{"dashboards", "export", "F"}, calls: []call{unreadable}, code: 1, err: unreadableErr},
		{name: "dashboards export reports an unreadable dashboard page", args: []string{"dashboards", "export", id2}, calls: []call{exportFolder(""), unreadable}, code: 1, err: unreadableErr},
		{name: "dashboards export reports unreadable applied files", args: []string{"dashboards", "export", id2}, calls: []call{exportFolder(""), {req: "GET dashboards?folder=" + id2 + "&limit=200", reply: `{"dashboards":[]}`}, unreadable}, code: 1, err: unreadableErr},
		{name: "dashboards export reports an unreadable dashboard", args: []string{"dashboards", "export", id2, "--dir", "{dir}"}, calls: []call{exportFolder("F"), {req: "GET dashboards?folder=" + id2 + "&limit=200", reply: `{"dashboards":[{"id":"` + id1 + `","title":"A"}]}`}, {req: "GET provision/applied?folder_id=" + id2, reply: `{"applied":[]}`}, unreadable}, code: 1, err: unreadableErr},
		{name: "dashboards export refuses a folder title that is no directory name", args: []string{"dashboards", "export", id2}, calls: []call{exportFolder(""), {req: "GET dashboards?folder=" + id2 + "&limit=200", reply: `{"dashboards":[]}`}, {req: "GET provision/applied?folder_id=" + id2, reply: `{"applied":[]}`}}, code: 1, err: "the folder title \"\" cannot be used as a directory name\n"},
		{name: "paging through every page reports a first page it cannot read", args: []string{"runs", "list", "--all"}, calls: []call{{req: "GET runs?limit=50", reply: `[]`, loose: true}}, code: 1, err: unreadableErr},
		{name: "a short first word is sent as a prompt", args: []string{"ab", "cd", "--no-wait"}, calls: []call{{req: "POST runs", body: `{"prompt":"ab cd"}`, status: 202, reply: request(`,"state":"queued"`)}}, out: id1 + "\n"},
		{name: "audit export reports a server that hung up", args: []string{"audit", "export", "--file", "{dir}/a.jsonl"}, calls: []call{hangup}, code: 1, err: hangupErr},
	}
	runCases(t, cases)
}

func TestAViewCountIsAddedOnlyToADashboardObject(t *testing.T) {
	t.Parallel()
	for _, body := range []string{`[]`, `null`} {
		if _, err := withViewCount([]byte(body), dashboardViews{}); err == nil || !strings.HasPrefix(err.Error(), "read the dashboard: ") {
			t.Errorf("withViewCount(%s) = %v", body, err)
		}
	}
}

func doctorFails(reason string) string {
	return tab("CHECK\tSTATUS\tDETAIL", "server\tfail\tcannot reach the server at {host}: "+reason, "key\tskip\t", "role\tskip\t", "version\tskip\t", "datasource\tskip\t", "builtin_agent\tskip\t", "model\tskip\t")
}

func TestStandardInputThatCannotBeReadIsReported(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	for _, c := range []struct {
		args []string
		err  string
	}{
		{[]string{"login", "--server", "http://127.0.0.1:1", "--with-token"}, "read the key from standard input: broken pipe\n"},
		{[]string{"--server", "http://127.0.0.1:1", "--token", testKey, "import", "-"}, "read standard input: broken pipe\n"},
	} {
		var out, errOut bytes.Buffer
		code := Main(c.args, IO{In: iotest.ErrReader(errors.New("broken pipe")), Out: &out, Err: &errOut}, "test")
		if code != 1 || out.Len() != 0 || errOut.String() != c.err {
			t.Errorf("%v = %d\n%s%s", c.args, code, out.String(), errOut.String())
		}
	}
}

func TestOpenWarnsWhenTheBrowserOpenerIsMissing(t *testing.T) {
	opener, _ := opener(runtime.GOOS, "")
	warning := "could not open the browser: " + opener + " was not found\n"
	finished := []call{
		{req: "POST runs", body: `{"prompt":"a b"}`, status: 202, reply: request(`,"state":"queued"`)},
		{req: "GET runs/" + id1, reply: request(`,"state":"succeeded","dashboard_id":"` + id2 + `","result_version":1`)},
		{req: "GET dashboards/" + id2, reply: `{"dashboard":{"id":"` + id2 + `","title":"Checkout"},"version":{"version":1,"spec":{"panels":[]}}}`},
	}
	for _, c := range []cliCase{
		{name: "a saved dashboard", args: []string{"a b", "--open"}, env: map[string]string{"PATH": "{dir}"}, calls: finished, out: "{server}/d/" + id2 + "/checkout\n", err: "Saved version 1\n" + warning},
		{name: "the server at an IPv6 address on the default port", bare: true, args: []string{"--server", "http://[::1]:80", "open"}, env: map[string]string{"PATH": "{dir}"}, code: 1, out: "http://[::1]\n", err: warning},
		{name: "a saved dashboard as JSON", args: []string{"--json", "a b", "--open"}, env: map[string]string{"PATH": "{dir}"}, calls: finished[:2], out: "{reply:1}\n", err: warning},
	} {
		t.Run(c.name, func(t *testing.T) { runCLI(t, c) })
	}
}

func exportFolder(title string) call {
	return call{req: "GET folders", reply: `{"folders":[{"id":"` + id2 + `","title":"` + title + `","level":"edit"}]}`, loose: true}
}

func TestApplyReportsAFileItCannotRead(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	if err := os.Mkdir(filepath.Join(dir, "F"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(dir, "missing"), filepath.Join(dir, "F", "x.json")); err != nil {
		t.Fatal(err)
	}
	runCLI(t, cliCase{args: []string{"dashboards", "apply", "--dir", dir}, code: 1, out: tab("FILE\tOUTCOME\tDASHBOARD\tVERSION\tMESSAGE", "F/x.json\tfailed\t\t\tthe file cannot be read (file_unreadable)"), err: "1 of 1 files failed\n"})
}
