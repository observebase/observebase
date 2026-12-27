package cli

import (
	"fmt"
	"strings"
	"testing"

	"github.com/observebase/observebase/internal/anchor"
)

func anchorError(at string) string {
	_, err := anchor.Parse(at)
	return err.Error()
}

func request(fields string) string {
	return `{"request":{"id":"` + id1 + `"` + fields + `}}`
}

const (
	notJSONError   = "the address answered with something that is not JSON, so it is probably not an Observebase server: check --server or OBSERVEBASE_SERVER, which is the address you open in the browser, with no extra path\n"
	unreadableJSON = "the server sent a response the CLI cannot read; check that the CLI and the server versions match\n"
)

func TestPrompt(t *testing.T) {
	t.Parallel()
	queued := request(`,"state":"queued"`)
	getRun := "GET runs/" + id1
	steps := `"steps":[{"at":"` + at1 + `","attempt":1,"phase":"query","message":"reading"}]`
	panels := `{"panels":[{"id":"r","type":"row","panels":[{"id":"p1","type":"stat","title":"Errors"}]},{"id":"p2","type":"timeseries"}]}`
	savedDash := `{"dashboard":{"id":"` + id2 + `","title":"Checkout"},"version":{"version":1,"spec":` + panels + `}}`
	scopeFlags := []string{"--datasource", "prom", "--service", " checkout "}
	tooMany := []string{}
	for range 21 {
		tooMany = append(tooMany, "--datasource", "d")
	}
	runCases(t, []cliCase{
		{name: "a prompt with --no-wait prints the run id", args: []string{"checkout", "p99", "--no-wait"}, calls: []call{{req: "POST runs", body: `{"prompt":"checkout p99"}`, status: 202, reply: queued}}, out: id1 + "\n"},
		{name: "a prompt with --no-wait --json prints the body", args: []string{"checkout p99", "--no-wait", "--json"}, calls: []call{{req: "POST runs", body: `{"prompt":"checkout p99"}`, status: 202, reply: queued}}, out: "{reply:0}\n"},
		{
			name:  "a revise sends the dashboard, anchor, scope and model",
			args:  append([]string{"x", "--revise", "--dashboard", id2, "--new-chat", "--at", "pos:0.4,0.3", "--model", " m1 ", "--no-wait"}, scopeFlags...),
			calls: []call{{req: "POST runs", body: `{"prompt":"x","kind":"revise","new_chat":true,"dashboard_id":"` + id2 + `","anchor":{"kind":"position","pos":{"x":0.4,"y":0.3}},"datasource_uids":["prom"],"services":["checkout"],"model":"m1"}`, status: 202, reply: queued}},
			out:   id1 + "\n",
		},
		{
			name:  "a question about no dashboard sends its window and chat",
			args:  []string{"why slow", "--from", "now-6h", "--to", "now", "--chat", id3, "--no-wait"},
			calls: []call{{req: "POST runs", body: `{"prompt":"why slow","chat_id":"` + id3 + `","from":"now-6h","to":"now"}`, status: 202, reply: queued}},
			out:   id1 + "\n",
		},
		{name: "a single word with --dashboard is a prompt", args: []string{"errors", "--dashboard", id2, "--no-wait", "-q"}, calls: []call{{req: "POST runs", body: `{"prompt":"errors","dashboard_id":"` + id2 + `"}`, status: 202, reply: queued}}, out: id1 + "\n"},
		{name: "--revise needs --dashboard", args: []string{"a b", "--revise"}, code: 2, err: "--revise needs --dashboard\n"},
		{name: "--new-chat excludes --chat", args: []string{"a b", "--new-chat", "--chat", id1}, code: 2, err: "--new-chat excludes --chat and --thread\n"},
		{name: "--new-chat excludes --thread", args: []string{"a b", "--new-chat", "--thread", id1}, code: 2, err: "--new-chat excludes --chat and --thread\n"},
		{
			name:  "a prompt in a thread sends the thread",
			args:  []string{"and now?", "--thread", id3, "--no-wait"},
			calls: []call{{req: "POST runs", body: `{"prompt":"and now?","thread_id":"` + id3 + `"}`, status: 202, reply: queued}},
			out:   id1 + "\n",
		},
		{name: "--from excludes --dashboard", args: []string{"a b", "--from", "now-1h", "--to", "now", "--dashboard", id1}, code: 2, err: "--from and --to are for a question about no dashboard; leave out --dashboard\n"},
		{name: "--from needs --to", args: []string{"a b", "--from", "now-1h"}, code: 2, err: "--from and --to go together\n"},
		{name: "--timeout must be positive", args: []string{"a b", "--timeout", "0s"}, code: 2, err: "--timeout must be positive\n"},
		{name: "--model must not be empty", args: []string{"a b", "--model", " "}, code: 2, err: "--model must not be empty\n"},
		{name: "--effort must not be empty", args: []string{"a b", "--effort", " "}, code: 2, err: "--effort must not be empty\n"},
		{name: "--model and --effort go in the request", args: []string{"a b", "--model", "anthropic/m", "--effort", " high ", "--no-wait", "-q"}, calls: []call{{req: "POST runs", body: `{"prompt":"a b","model":"anthropic/m","effort":"high"}`, status: 202, reply: queued}}, out: id1 + "\n"},
		{
			name:  "--context sends typed references",
			args:  []string{"a b", "--context", "dashboard:" + id2, "--context", "panel:" + id2 + "/p1", "--context", "service:prom/cart", "--context", "datasource:prom", "--context", "time_range:now-6h..now", "--context", "user:" + id2, "--context", "agent:observer", "--context", "service:checkout", "--context", "query:loki/logql/{app=\"cart\"} |= \"x/y\"", "--no-wait", "-q"},
			calls: []call{{req: "POST runs", body: `{"prompt":"a b","context":[{"kind":"dashboard","id":"` + id2 + `"},{"id":"p1","kind":"panel","parent_id":"` + id2 + `"},{"id":"cart","kind":"service","parent_id":"prom"},{"id":"prom","kind":"datasource"},{"from":"now-6h","kind":"time_range","to":"now"},{"id":"` + id2 + `","kind":"user"},{"id":"observer","kind":"agent"},{"id":"checkout","kind":"service"},{"kind":"query","language":"logql","parent_id":"loki","query":"{app=\"cart\"} |= \"x/y\""}]}`, status: 202, reply: queued}},
			out:   id1 + "\n",
		},
		{name: "--context needs a kind and a reference", args: []string{"a b", "--context", "dashboard"}, code: 2, err: "--context \"dashboard\" must be <kind>:<reference>\n"},
		{name: "--context panel needs its dashboard", args: []string{"a b", "--context", "panel:p1"}, code: 2, err: "--context panel takes <dashboard id>/<panel id>\n"},
		{name: "--context service needs both parts of a nested name", args: []string{"a b", "--context", "service:prom/"}, code: 2, err: "--context service takes <name> or <datasource uid>/<name>\n"},
		{name: "--context takes at most 20 values", args: append([]string{"a b"}, manyContext(21)...), code: 2, err: "--context takes at most 20 values\n"},
		{name: "--context time_range needs both ends", args: []string{"a b", "--context", "time_range:now-1h"}, code: 2, err: "--context time_range takes <from>..<to>\n"},
		{name: "--context kind is checked", args: []string{"a b", "--context", "team:x"}, code: 2, err: "--context kind must be dashboard, panel, observation, saved_search, datasource, service, time_range, user, agent, query or run\n"},
		{name: "--context query needs a source, a language and text", args: []string{"a b", "--context", "query:loki/{up}"}, code: 2, err: "--context query takes <datasource uid>/<language>/<query>\n"},
		{name: "--datasource must not be empty", args: []string{"a b", "--datasource", " "}, code: 2, err: "--datasource must not be empty\n"},
		{name: "--service takes at most 20", args: append([]string{"a b"}, strings.Split(strings.Repeat("--service s ", 21), " ")[:42]...), code: 2, err: "--service takes at most 20 values\n"},
		{name: "--datasource takes at most 20", args: append([]string{"a b"}, tooMany...), code: 2, err: "--datasource takes at most 20 values\n"},
		{name: "--at must parse", args: []string{"a b", "--dashboard", id1, "--at", "nope"}, code: 2, err: "--at: " + anchorError("nope") + "\n"},
		{name: "--dashboard must be an id", args: []string{"a b", "--dashboard", "d"}, code: 2, err: "\"d\" is not a valid id\n"},
		{name: "a prompt needs a key", bare: true, args: []string{"--server", "{server}", "a b"}, code: 1, err: msgSignIn + "\n"},
		{name: "a refused prompt prints the error", args: []string{"a b"}, calls: []call{{req: "POST runs", body: `{"prompt":"a b"}`, status: 503, reply: `{"error":"no agent","code":"agent_unavailable"}`}}, code: 1, err: "no agent (agent_unavailable)\n"},
		{name: "an unreadable queued reply fails", args: []string{"a b"}, calls: []call{{req: "POST runs", body: `{"prompt":"a b"}`, status: 202, reply: `<`, loose: true}}, code: 1, err: notJSONError},
		{
			name: "a new dashboard prints its steps, panels and titled address",
			args: []string{"a b"},
			calls: []call{
				{req: "POST runs", body: `{"prompt":"a b"}`, status: 202, reply: queued},
				{req: getRun, reply: request(`,"state":"succeeded","dashboard_id":"` + id2 + `","result_version":1,` + steps)},
				{req: "GET dashboards/" + id2, reply: savedDash},
			},
			out: "{server}/d/" + id2 + "/checkout\n",
			err: "  query  reading\nPanel 1: Errors (stat)\nPanel 2: p2 (timeseries)\nSaved version 1\n",
		},
		{
			name: "a finished revise catches up from its base version",
			args: []string{"a b"},
			calls: []call{
				{req: "POST runs", body: `{"prompt":"a b"}`, status: 202, reply: queued},
				{req: getRun, reply: request(`,"state":"succeeded","dashboard_id":"` + id2 + `","result_version":4,"url":"{server}/d/` + id2 + `"`)},
				{req: "GET dashboards/" + id2, reply: savedDash},
				{req: "GET runs/" + id1 + "/build", reply: `{"build":{"dashboard_id":"` + id2 + `","base_version":3,"planned_panels":2,"spec":{}}}`},
				{req: "GET dashboards/" + id2 + "/versions/3", reply: `{"dashboard":{"id":"` + id2 + `"},"version":{"version":3,"spec":{"panels":[{"id":"p1","type":"stat"}]}}}`},
			},
			out: "{server}/d/" + id2 + "/checkout\n",
			err: "Panel 2 of 2: p2 (timeseries)\nSaved version 4\n",
		},
		{
			name: "a finished revise without a build prints no panels",
			args: []string{"a b"},
			calls: []call{
				{req: "POST runs", body: `{"prompt":"a b"}`, status: 202, reply: queued},
				{req: getRun, reply: request(`,"state":"succeeded","dashboard_id":"` + id2 + `","result_version":4`)},
				{req: "GET dashboards/" + id2, reply: savedDash},
				{req: "GET runs/" + id1 + "/build", status: 404, reply: notFound},
			},
			out: "{server}/d/" + id2 + "/checkout\n",
			err: "Saved version 4\n",
		},
		{
			name: "a revise kept as a draft says nothing changed yet",
			args: []string{"a b"},
			calls: []call{
				{req: "POST runs", body: `{"prompt":"a b"}`, status: 202, reply: queued},
				{req: getRun, reply: request(`,"state":"succeeded","result_kind":"draft","dashboard_id":"` + id2 + `"`)},
				{req: "GET dashboards/" + id2, reply: savedDash},
				{req: "GET runs/" + id1 + "/build", status: 404, reply: notFound},
			},
			out: "{server}/d/" + id2 + "/checkout\n",
			err: "Kept as your unsaved draft; nothing changes until you save it on the dashboard\n",
		},
		{
			name: "a revise that ends in a proposal says how to merge it",
			args: []string{"a b"},
			calls: []call{
				{req: "POST runs", body: `{"prompt":"a b"}`, status: 202, reply: queued},
				{req: getRun, reply: request(`,"state":"succeeded","kind":"build","dashboard_id":"` + id2 + `","proposal_id":"` + id3 + `"`)},
				{req: "GET proposals/" + id3, reply: `{"id":"` + id3 + `","dashboard_id":"` + id2 + `","title":"Faster","state":"open","revision":2,"target_version":6,"panel_counts":{"added":1,"changed":1,"removed":0,"moved":2},"waiting_for":{"kind":"requester","user":{"name":"Bo"}}}`},
			},
			out: "{server}/proposals/" + id3 + "\n",
			err: "Proposal ready; nothing changes until it is merged as version 6\nPanels: 1 added, 1 changed, 0 removed, 2 moved\nMerge it with: observebase proposals merge " + id3 + " --revision 2\nOr discard it with: observebase proposals discard " + id3 + "\n",
		},
		{
			name: "a proposal waiting for an editor names who",
			args: []string{"a b"},
			calls: []call{
				{req: "POST runs", body: `{"prompt":"a b"}`, status: 202, reply: queued},
				{req: getRun, reply: request(`,"state":"succeeded","kind":"build","dashboard_id":"` + id2 + `","proposal_id":"` + id3 + `"`)},
				{req: "GET proposals/" + id3, reply: `{"id":"` + id3 + `","dashboard_id":"` + id2 + `","title":"Faster","state":"open","revision":1,"waiting_for":{"kind":"editors","user":{"name":"Cy"}}}`},
			},
			out: "{server}/proposals/" + id3 + "\n",
			err: "Proposal ready; nothing changes until it is merged\nPanels: 0 added, 0 changed, 0 removed, 0 moved\nWaiting for Cy, who can edit the dashboard\n",
		},
		{
			name: "a proposal that cannot be read still prints its address",
			args: []string{"a b"},
			calls: []call{
				{req: "POST runs", body: `{"prompt":"a b"}`, status: 202, reply: queued},
				{req: getRun, reply: request(`,"state":"succeeded","kind":"build","dashboard_id":"` + id2 + `","proposal_id":"` + id3 + `"`)},
				{req: "GET proposals/" + id3, status: 404, reply: notFound},
			},
			out: "{server}/proposals/" + id3 + "\n",
			err: "could not read the proposal: not found (not_found)\nProposal ready; nothing changes until it is merged\n",
		},
		{
			name: "a proposal in JSON prints the run",
			args: []string{"--json", "a b"},
			calls: []call{
				{req: "POST runs", body: `{"prompt":"a b"}`, status: 202, reply: queued},
				{req: getRun, reply: request(`,"state":"succeeded","kind":"build","dashboard_id":"` + id2 + `","proposal_id":"` + id3 + `"`)},
			},
			out: "{reply:1}\n",
		},
		{
			name: "a run without a version prints the plain address",
			args: []string{"a b", "-q"},
			calls: []call{
				{req: "POST runs", body: `{"prompt":"a b"}`, status: 202, reply: queued},
				{req: getRun, reply: request(`,"state":"succeeded","dashboard_id":"` + id2 + `"`)},
				{req: "GET dashboards/" + id2, status: 404, reply: notFound},
			},
			out: "{server}/d/" + id2 + "\n",
		},
		{
			name:  "a run with no address fails",
			args:  []string{"a b"},
			calls: []call{{req: "POST runs", body: `{"prompt":"a b"}`, status: 202, reply: queued}, {req: getRun, reply: request(`,"state":"succeeded"`)}},
			code:  1,
			err:   "the agent finished without a dashboard address\n",
		},
		{
			name:  "--json prints the finished run",
			args:  []string{"a b", "--json"},
			calls: []call{{req: "POST runs", body: `{"prompt":"a b"}`, status: 202, reply: queued}, {req: getRun, reply: request(`,"state":"succeeded"`)}},
			out:   "{reply:1}\n",
		},
		{
			name:  "a failed run names the next step and exits 1",
			args:  []string{"a b", "--json"},
			calls: []call{{req: "POST runs", body: `{"prompt":"a b"}`, status: 202, reply: queued}, {req: getRun, reply: request(`,"state":"failed","error":"model down","allowed_actions":["retry"]`)}},
			out:   "{reply:1}\n",
			code:  1,
			err:   `{"error":"observebase failed: model down\nRun it again: observebase retry ` + id1 + `","code":"failed","run_id":"` + id1 + `","run_state":"failed"}` + "\n",
		},
		{
			name:  "a canceled run says so",
			args:  []string{"a b"},
			calls: []call{{req: "POST runs", body: `{"prompt":"a b"}`, status: 202, reply: queued}, {req: getRun, reply: request(`,"state":"canceled","allowed_actions":["continue","keep_build"]`)}},
			code:  1,
			err:   "observebase canceled: the agent gave no reason\nSave it in the browser, or continue it: observebase continue " + id1 + "\n",
		},
		{
			name:  "a canceled run that kept nothing can only be continued",
			args:  []string{"a b"},
			calls: []call{{req: "POST runs", body: `{"prompt":"a b"}`, status: 202, reply: queued}, {req: getRun, reply: request(`,"state":"canceled","allowed_actions":["continue"]`)}},
			code:  1,
			err:   "observebase canceled: the agent gave no reason\nContinue it: observebase continue " + id1 + "\n",
		},
		{
			name:  "a poll that is refused stops the wait",
			args:  []string{"a b"},
			calls: []call{{req: "POST runs", body: `{"prompt":"a b"}`, status: 202, reply: queued}, {req: getRun, status: 404, reply: notFound}},
			code:  1,
			err:   "not found (not_found)\nthe run may still be running: observebase status " + id1 + "\n",
		},
		{
			name:  "an unreadable poll stops the wait",
			args:  []string{"a b"},
			calls: []call{{req: "POST runs", body: `{"prompt":"a b"}`, status: 202, reply: queued}, {req: getRun, reply: `<`, loose: true}},
			code:  1,
			err:   notJSONError,
		},
		{
			name: "a build in progress prints its panels as they are saved",
			args: []string{"a b"},
			calls: []call{
				{req: "POST runs", body: `{"prompt":"a b"}`, status: 202, reply: queued},
				{req: getRun, reply: request(`,"state":"running","build":{"saves":1,"panels":1,"planned_panels":3},` + steps)},
				{req: "GET runs/" + id1 + "/build", reply: `{"build":{"dashboard_id":null,"base_version":null,"planned_panels":3,"spec":{"panels":[{"id":"p1","type":"stat","title":"Errors"}]}}}`},
				{req: getRun, status: 500, reply: `{"error":"blip","code":"internal"}`},
				{req: getRun, reply: request(`,"state":"succeeded","dashboard_id":"` + id2 + `","result_version":1,"build":{"saves":1},"steps":[{"at":"` + at1 + `","attempt":1,"phase":"query","message":"reading"},{"at":"` + at1 + `","attempt":1,"phase":"save","message":"saved"}]`)},
				{req: "GET dashboards/" + id2, reply: savedDash},
			},
			out: "{server}/d/" + id2 + "/checkout\n",
			err: "  query  reading\nPanel 1 of 3: Errors (stat)\n  save  saved\nPanel 2 of 3: p2 (timeseries)\nSaved version 1\n",
		},
		{
			name: "a revise build in progress skips the panels of its base",
			args: []string{"a b", "--revise", "--dashboard", id2},
			calls: []call{
				{req: "POST runs", body: `{"prompt":"a b","kind":"revise","dashboard_id":"` + id2 + `"}`, status: 202, reply: queued},
				{req: getRun, reply: request(`,"state":"running","build":{"saves":2,"planned_panels":0},"steps":[{"at":"2026-01-02T03:04:06Z","attempt":1,"phase":"lint","message":"one"}]`)},
				{req: "GET runs/" + id1 + "/build", reply: `{"build":{"dashboard_id":"` + id2 + `","base_version":3,"planned_panels":0,"spec":{"panels":[{"id":"p1","type":"stat"},{"id":"p9","type":"logs","title":"New"}]}}}`},
				{req: "GET dashboards/" + id2 + "/versions/3", reply: `{"dashboard":{"id":"` + id2 + `"},"version":{"version":3,"spec":{"panels":[{"id":"p1","type":"stat"}]}}}`},
				{req: getRun, reply: request(`,"state":"failed","error":"x","build":{"saves":3},"steps":[{"at":"2026-01-02T03:04:07Z","attempt":2,"phase":"write","message":"two"}]`)},
				{req: "GET runs/" + id1 + "/build", reply: `{"build":{"dashboard_id":"` + id2 + `","base_version":3,"planned_panels":0,"spec":{"panels":[{"id":"p9","type":"logs","title":"New"},{"id":"p10","type":"text"}]}}}`},
			},
			code: 1,
			err:  "  lint  one\nPanel 2: New (logs)\n  write  two\nPanel 3: p10 (text)\nobservebase failed: x\n",
		},
		{
			name: "a revise build whose base does not load marks the build as seen",
			args: []string{"a b"},
			calls: []call{
				{req: "POST runs", body: `{"prompt":"a b"}`, status: 202, reply: queued},
				{req: getRun, reply: request(`,"state":"running","build":{"saves":1}`)},
				{req: "GET runs/" + id1 + "/build", reply: `{"build":{"dashboard_id":"` + id2 + `","base_version":3,"spec":{"panels":[{"id":"p1","type":"stat"}]}}}`},
				{req: "GET dashboards/" + id2 + "/versions/3", status: 404, reply: notFound},
				{req: getRun, reply: request(`,"state":"canceled","build":{"saves":1}`)},
			},
			code: 1,
			err:  "observebase canceled: the agent gave no reason\n",
		},
		{
			name: "a build that does not load is skipped",
			args: []string{"a b"},
			calls: []call{
				{req: "POST runs", body: `{"prompt":"a b"}`, status: 202, reply: queued},
				{req: getRun, reply: request(`,"state":"running","build":{"saves":1}`)},
				{req: "GET runs/" + id1 + "/build", reply: `[`, loose: true},
				{req: getRun, reply: request(`,"state":"running","build":{"saves":2}`)},
				{req: "GET runs/" + id1 + "/build", status: 404, reply: notFound},
				{req: getRun, reply: request(`,"state":"failed"`)},
			},
			code: 1,
			err:  "observebase failed: the agent gave no reason\n",
		},
		{
			name:  "--timeout gives up and names the run",
			args:  []string{"a b", "--timeout", "1ns"},
			calls: []call{{req: "POST runs", body: `{"prompt":"a b"}`, status: 202, reply: queued}, {req: getRun, reply: request(`,"state":"running"`), maybe: true}},
			code:  1,
			err:   "gave up after 1ns; the run continues on the server: observebase status " + id1 + "\n",
		},
		{
			name:  "an investigation prints its finding",
			args:  []string{"a b"},
			calls: []call{{req: "POST runs", body: `{"prompt":"a b"}`, status: 202, reply: queued}, {req: getRun, reply: request(`,"kind":"investigate","state":"succeeded","finding":{"title":"Disk full","markdown":"The disk\nfilled.","url":"{server}/o/` + id3 + `"}`)}},
			out:   "Disk full\n\nThe disk\nfilled.\n\n{server}/o/" + id3 + "\n",
		},
		{
			name:  "an investigation without an answer fails",
			args:  []string{"a b"},
			calls: []call{{req: "POST runs", body: `{"prompt":"a b"}`, status: 202, reply: queued}, {req: getRun, reply: request(`,"kind":"investigate","state":"succeeded"`)}},
			code:  1,
			err:   "the investigation finished without an answer: observebase status " + id1 + "\n",
		},
		{
			name: "a chat answer names where to ask for the change",
			args: []string{"make it red"},
			calls: []call{{req: "POST runs", body: `{"prompt":"make it red"}`, status: 202, reply: queued}, {req: getRun, reply: request(`,"state":"succeeded","prompt":"make it red","finding":{"title":"Answer","markdown":"ok","url":"",` +
				`"ask_on":{"dashboard_id":"` + id2 + `","title":"Checkout"},"suggested_change":"color 'red'","dashboard_id":"` + id2 + `",` +
				`"root_cause":{"component":"db","kind":"resource","summary":"pool"},"causes":[{"component":{"name":"db","namespace":"prod"},"mechanism":"pool","stated":true},{"component":{"name":"api"},"mechanism":"retries","stated":true,"knock_on_of":0,"band":"medium"},{"component":{"name":"cache"},"mechanism":"evictions","stated":false}],` +
				`"no_incident":true,"onset":"2026-01-02T03:04:05Z","impact":"5xx","confidence":"high","ruled_out":["dns"],"next_steps":["scale","alert"],"unverified":[{"kind":"candidate","text":"gc"},{"kind":"fact","text":"logs"}]}`)}},
			out: "Answer\n\nRoot cause: db (resource) - pool\nAlso caused by: api (knock-on, medium) - retries\nUnconfirmed cause: cache - evictions\nNo incident found.\nOnset: 2026-01-02T03:04:05Z\nImpact: 5xx\nConfidence: high\nRuled out: dns\nNext steps: scale; alert\nNot found in what the agent read: logs\nTriage candidates left open: gc\n\nok\n\n" +
				"Suggested change: color 'red'\n  observebase --revise --dashboard " + id2 + " 'color '\\''red'\\'''\n\n" +
				"This answer is kept in the chat only. Save it as an observation: observebase save-answer " + id1 + "\n\nThis change is made on the dashboard Checkout. Ask there:\n  observebase --revise --dashboard " + id2 + " 'make it red'\n",
		},
		{
			name:  "--apply sends the finding to apply",
			args:  []string{"--revise", "--dashboard", id2, "--apply", id3, "--no-wait", "--model", "m"},
			calls: []call{{req: "POST runs", body: `{"kind":"revise","dashboard_id":"` + id2 + `","applies_finding_id":"` + id3 + `","model":"m"}`, status: 202, reply: queued}},
			out:   id1 + "\n",
		},
		{name: "--apply takes no prompt", args: []string{"x y", "--apply", id3}, code: 2, err: "--apply takes no prompt: the answer's suggested change is the prompt\n"},
		{name: "--apply needs --revise", args: []string{"--apply", id3}, code: 2, err: "--apply needs --revise\n"},
		{name: "--apply needs a positive timeout", args: []string{"--apply", id3, "--revise", "--timeout", "-1s"}, code: 2, err: "--timeout must be positive\n"},
		{name: "--apply needs an id", args: []string{"--apply", "f", "--revise"}, code: 2, err: "\"f\" is not a valid id\n"},
		{name: "--apply checks the other flags", args: []string{"--apply", id3, "--revise"}, code: 2, err: "--revise needs --dashboard\n"},
		{name: "--apply checks the model", args: []string{"--apply", id3, "--revise", "--dashboard", id2, "--model", ""}, code: 2, err: "--model must not be empty\n"},
		{name: "--apply needs a key", bare: true, args: []string{"--server", "{server}", "--apply", id3, "--revise", "--dashboard", id2}, code: 1, err: msgSignIn + "\n"},
	})
}

func TestAFinishedRunPrintsItsAddressWhenItsPanelsCannotBeRead(t *testing.T) {
	t.Parallel()
	queued := request(`,"state":"queued"`)
	getRun := "GET runs/" + id1
	build := "GET runs/" + id1 + "/build"
	savedDash := `{"dashboard":{"id":"` + id2 + `","title":"Checkout"},"version":{"version":4,"spec":{"panels":[{"id":"p1","type":"stat"}]}}}`
	finished := func(fields string) call {
		return call{req: getRun, reply: request(`,"state":"succeeded","dashboard_id":"` + id2 + `","result_version":4` + fields)}
	}
	runCases(t, []cliCase{
		{name: "an unreadable dashboard", args: []string{"a b"}, calls: []call{{req: "POST runs", body: `{"prompt":"a b"}`, status: 202, reply: queued}, finished(""), {req: "GET dashboards/" + id2, reply: `[]`, loose: true}}, out: "{server}/d/" + id2 + "\n", err: "Saved version 4\n"},
		{name: "a build without a base", args: []string{"a b"}, calls: []call{{req: "POST runs", body: `{"prompt":"a b"}`, status: 202, reply: queued}, finished(""), {req: "GET dashboards/" + id2, reply: savedDash}, {req: build, reply: `{"build":{"dashboard_id":null,"base_version":null,"planned_panels":1,"spec":{}}}`}}, out: "{server}/d/" + id2 + "/checkout\n", err: "Saved version 4\n"},
		{name: "an unreadable base version", args: []string{"a b"}, calls: []call{{req: "POST runs", body: `{"prompt":"a b"}`, status: 202, reply: queued}, finished(""), {req: "GET dashboards/" + id2, reply: savedDash}, {req: build, reply: `{"build":{"dashboard_id":"` + id2 + `","base_version":3,"planned_panels":1,"spec":{}}}`}, {req: "GET dashboards/" + id2 + "/versions/3", reply: `[]`, loose: true}}, out: "{server}/d/" + id2 + "/checkout\n", err: "Saved version 4\n"},
		{name: "an address elsewhere", args: []string{"a b", "-q"}, calls: []call{{req: "POST runs", body: `{"prompt":"a b"}`, status: 202, reply: queued}, finished(`,"url":"{server}/elsewhere"`), {req: "GET dashboards/" + id2, reply: savedDash}}, out: "{server}/elsewhere\n"},
		{name: "an address without a host", args: []string{"a b", "-q"}, calls: []call{{req: "POST runs", body: `{"prompt":"a b"}`, status: 202, reply: queued}, finished(`,"url":"/d/` + id2 + `"`), {req: "GET dashboards/" + id2, reply: savedDash}}, out: "/d/" + id2 + "\n"},
	})
}

func manyContext(n int) []string {
	var args []string
	for i := range n {
		args = append(args, "--context", fmt.Sprintf("service:svc-%d", i))
	}
	return args
}
