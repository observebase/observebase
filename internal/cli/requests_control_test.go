package cli

import (
	"testing"

	"github.com/observebase/observebase/internal/anchor"
)

func TestRequestControls(t *testing.T) {
	t.Parallel()
	run := request(`,"state":"queued"`)
	done := request(`,"state":"succeeded","dashboard_id":"` + id2 + `"`)
	getRun := "GET runs/" + id1
	conflict := func(code, extra string) string { return `{"error":"no","code":"` + code + `"` + extra + `}` }
	full := request(`,"status":"running","state":"running","intent":"apply","investigation":true,"trigger":"user","usage":{"cost_usd":0.004},"dashboard_id":"` + id2 + `","result_version":2,"proposal_id":"` + id3 + `","url":"u","error":"e","title":"T","prompt":"P","model":"m1","effort":"high","context":[{"kind":"time_range","id":null,"parent_id":null,"name":"","from":"now-1h","to":"now"},{"kind":"service","id":"cart","parent_id":null,"name":"cart","from":null,"to":null},{"kind":"query","id":null,"parent_id":"loki","name":"loki","from":null,"to":null,"language":"logql","query":"{app=\"cart\"}"}],"subject_observation_id":"` + id4 + `",` +
		`"finding":{"title":"F","markdown":"m","url":"{server}/o/x"},"anchor":{"kind":"position","pos":{"x":0.5,"y":0.5}},"block_id":"` + id4 + `","queue_position":3,"continued_by":"` + id3 + `","retried_by":"` + id4 + `","allowed_actions":["retry"],` +
		`"steps":[{"at":"` + at1 + `","attempt":1,"phase":"query","message":"m"}],"live_text":"line one\nline two"`)
	runCases(t, []cliCase{
		{
			name:  "status prints every field of a run",
			args:  []string{"status", id1},
			calls: []call{{req: getRun, reply: full}},
			out: tab("ID\t"+id1, "Status\trunning", "State\tRunning", "Intent\tapply", "Investigation\tyes", "Trigger\tuser", "Cost\tunder $0.01", "Dashboard\t"+id2, "Version\t2", "Proposal\t"+id3, "URL\tu", "Error\te", "Title\tT", "Prompt\tP",
				"Model\tm1", "Effort\thigh", "Context\ttime_range now-1h..now", "Context\tservice cart", "Context\tquery on loki: {app=\"cart\"}", "About observation\t"+id4, "Answer\tF", "Answer URL\t{server}/o/x", "Points at\t"+anchorDescription(), "On block\t"+id4) +
				"Queued, position 3\nContinued by " + id3 + "\nRetried by " + id4 + "\nRun it again: observebase retry " + id1 + "\n\n  query  m\n\nLive text\n  line one\n  line two\n",
		},
		{
			name:  "status hides a private chat's words and prices",
			args:  []string{"status", id1},
			calls: []call{{req: getRun, reply: `{"request":{"id":"` + id1 + `","status":"queued","state":"waiting","intent":"ask","trigger":"user","redacted":true,"usage":{"cost_usd":1.5}}}`, loose: true}},
			out:   tab("ID\t"+id1, "Status\tqueued", "State\twaiting", "Intent\task", "Investigation\tno", "Trigger\tuser", "Cost\tabout $1.50", "Dashboard\t-", "Version\t-", "Proposal\t-", "URL\t-", "Error\t-", "Title\t"+privateChatWords, "Prompt\t"+privateChatWords),
		},
		{name: "status prices a free run", args: []string{"status", id1}, calls: []call{{req: getRun, reply: request(`,"usage":{"cost_usd":0}`)}}, out: tab("ID\t"+id1, "Status\tqueued", "State\tQueued", "Intent\task", "Investigation\tno", "Trigger\tuser", "Cost\t$0.00", "Dashboard\t-", "Version\t-", "Proposal\t-", "URL\t-", "Error\t-", "Title\t-", "Prompt\t-")},
		{name: "status names the agent a run waits for", args: []string{"status", id1}, calls: []call{{req: getRun, reply: request(`,"waits_until":"2027-01-02T03:04:05Z","assigned_to":{"kind":"a2a","id":"` + id2 + `","name":"Pager bot"}`)}}, out: tab("ID\t"+id1, "Status\tqueued", "State\tQueued", "Intent\task", "Investigation\tno", "Trigger\tuser", "Cost\t-", "Dashboard\t-", "Version\t-", "Proposal\t-", "URL\t-", "Error\t-", "Title\t-", "Prompt\t-") + "Waiting for Pager bot to take it, until 2027-01-02T03:04:05Z\n"},
		{name: "status --json prints the body", args: []string{"status", id1, "--json"}, calls: []call{{req: getRun, reply: run}}, out: "{reply:0}\n"},
		{name: "status --wait waits like a prompt", args: []string{"status", id1, "--wait", "-q"}, calls: []call{{req: getRun, reply: done}, {req: "GET dashboards/" + id2, status: 404, reply: notFound}}, out: "{server}/d/" + id2 + "\n"},
		{name: "status refuses a bad id", args: []string{"status", "x"}, code: 2, err: "\"x\" is not a valid id\n"},
		{name: "status refuses a zero timeout", args: []string{"status", id1, "--timeout", "0s"}, code: 2, err: "--timeout must be positive\n"},
		{name: "status reports a failing read", args: []string{"status", id1}, calls: []call{{req: getRun, status: 404, reply: notFound}}, code: 1, err: "not found (not_found)\n"},
		{name: "status reports an unreadable read", args: []string{"status", id1}, calls: []call{{req: getRun, reply: `[]`, loose: true}}, code: 1, err: unreadableJSON},
		{name: "cancel prints the run", args: []string{"cancel", id1, "--json"}, calls: []call{{req: "POST runs/" + id1 + "/cancel", reply: run}}, out: "{reply:0}\n"},
		{name: "cancel prints the fields", args: []string{"cancel", id1}, calls: []call{{req: "POST runs/" + id1 + "/cancel", reply: request(`,"status":"failed","state":"canceled","usage":null`)}}, out: tab("ID\t"+id1, "Status\tfailed", "State\tCanceled", "Intent\task", "Investigation\tno", "Trigger\tuser", "Cost\t-", "Dashboard\t-", "Version\t-", "Proposal\t-", "URL\t-", "Error\t-", "Title\t-", "Prompt\t-")},
		{name: "cancel by another user is refused", args: []string{"cancel", id1}, calls: []call{{req: "POST runs/" + id1 + "/cancel", status: 403, reply: conflict("forbidden_role", "")}}, code: 1, err: "only the requester or a Superuser can cancel or continue " + id1 + " (forbidden_role)\n"},
		{name: "cancel of a finished run says so", args: []string{"cancel", id1}, calls: []call{{req: "POST runs/" + id1 + "/cancel", status: 409, reply: conflict("request_finished", "")}}, code: 1, err: "run " + id1 + " already finished, so it cannot be canceled\n"},
		{name: "cancel passes on a 404", args: []string{"cancel", id1}, calls: []call{{req: "POST runs/" + id1 + "/cancel", status: 404, reply: notFound}}, code: 1, err: "not found (not_found)\n"},
		{name: "cancel refuses a bad id", args: []string{"cancel", "x"}, code: 2, err: "\"x\" is not a valid id\n"},
		{name: "continue sends the note and calls", args: []string{"continue", id1, "--note", "go on", "--extra-calls", "5", "--no-wait"}, calls: []call{{req: "POST runs/" + id1 + "/continue", body: `{"note":"go on","extra_calls":5}`, status: 201, reply: request(`,"state":"queued"`)}}, out: id1 + "\n"},
		{name: "continue without flags sends no body", args: []string{"continue", id1, "--no-wait"}, calls: []call{{req: "POST runs/" + id1 + "/continue", status: 201, reply: run}}, out: id1 + "\n"},
		{name: "continue refuses too many calls", args: []string{"continue", id1, "--extra-calls", "21"}, code: 2, err: "--extra-calls must be 1 to 20\n"},
		{name: "continue refuses a zero timeout", args: []string{"continue", id1, "--timeout", "0s"}, code: 2, err: "--timeout must be positive\n"},
		{name: "continue refuses a bad id", args: []string{"continue", "x"}, code: 2, err: "\"x\" is not a valid id\n"},
		{name: "continue of an investigation points at resume", args: []string{"continue", id1}, calls: []call{{req: "POST runs/" + id1 + "/continue", status: 409, reply: conflict("not_continuable", `,"reason":"investigation"`), loose: true}}, code: 1, err: "run " + id1 + " is an investigation that did not stop at its model-call budget, so it cannot be continued; observebase resume resumes one that failed on a model provider error\n"},
		{name: "continue without a build says so", args: []string{"continue", id1}, calls: []call{{req: "POST runs/" + id1 + "/continue", status: 409, reply: conflict("not_continuable", "")}}, code: 1, err: "run " + id1 + " has no stopped build to continue: it did not fail, was saved, was already continued or lost its build\n"},
		{name: "continue passes on another conflict", args: []string{"continue", id1}, calls: []call{{req: "POST runs/" + id1 + "/continue", status: 409, reply: conflict("other", "")}}, code: 1, err: "no (other)\n"},
		{name: "continue by another user is refused", args: []string{"continue", id1}, calls: []call{{req: "POST runs/" + id1 + "/continue", status: 403, reply: `{"error":"no"}`, loose: true}}, code: 1, err: "only the requester or a Superuser can cancel or continue " + id1 + "\n"},
		{name: "retry starts a new run", args: []string{"retry", id1, "--no-wait"}, calls: []call{{req: "POST runs/" + id1 + "/retry", status: 202, reply: run}}, out: id1 + "\n"},
		{name: "retry refuses a zero timeout", args: []string{"retry", id1, "--timeout", "0s"}, code: 2, err: "--timeout must be positive\n"},
		{name: "retry refuses a bad id", args: []string{"retry", "x"}, code: 2, err: "\"x\" is not a valid id\n"},
		{name: "retry refused by role says so", args: []string{"retry", id1}, calls: []call{{req: "POST runs/" + id1 + "/retry", status: 403, reply: conflict("forbidden_role", "")}}, code: 1, err: "you may not start this kind of run on the dashboard of " + id1 + "\n"},
		{name: "retry of a running run names its state", args: []string{"retry", id1}, calls: []call{{req: "POST runs/" + id1 + "/retry", status: 409, reply: conflict("invalid_transition", `,"state":"running","allowed_actions":[]`)}}, code: 1, err: "run " + id1 + " is running and cannot be retried\n"},
		{name: "retry passes on another conflict", args: []string{"retry", id1}, calls: []call{{req: "POST runs/" + id1 + "/retry", status: 409, reply: conflict("already_retried", "")}}, code: 1, err: "no (already_retried)\n"},
		{name: "rerun sends the new window and zone", args: []string{"rerun", id1, "--from", "now-1d", "--to", "now", "--time-zone", "UTC", "--as-of", "2026-01-01T00:00:00Z", "--no-wait"}, calls: []call{{req: "POST runs/" + id1 + "/rerun", body: `{"from":"now-1d","to":"now","time_zone":"UTC","as_of":"2026-01-01T00:00:00Z"}`, status: 202, reply: run}}, out: id1 + "\n"},
		{name: "rerun --live clears the replay time", args: []string{"rerun", id1, "--live", "--no-wait"}, calls: []call{{req: "POST runs/" + id1 + "/rerun", body: `{"as_of":null}`, status: 202, reply: run}}, out: id1 + "\n"},
		{name: "rerun sends a new model and effort", args: []string{"rerun", id1, "--model", " anthropic/m ", "--effort", "low", "--no-wait"}, calls: []call{{req: "POST runs/" + id1 + "/rerun", body: `{"model":"anthropic/m","effort":"low"}`, status: 202, reply: run}}, out: id1 + "\n"},
		{name: "rerun refuses an empty effort", args: []string{"rerun", id1, "--effort", " "}, code: 2, err: "--effort must not be empty\n"},
		{name: "rerun reports a model the server refuses", args: []string{"rerun", id1, "--model", "x"}, calls: []call{{req: "POST runs/" + id1 + "/rerun", body: `{"model":"x"}`, status: 400, reply: conflict("model_not_allowed", "")}}, code: 1, err: "no (model_not_allowed)\n"},
		{name: "rerun needs a change", args: []string{"rerun", id1}, code: 2, err: "a re-run changes something: give --from and --to, --as-of, --live, --time-zone, --model or --effort\n"},
		{name: "rerun refuses --live with --as-of", args: []string{"rerun", id1, "--live", "--as-of", "1"}, code: 2, err: "--live excludes --as-of\n"},
		{name: "rerun refuses a zero timeout", args: []string{"rerun", id1, "--live", "--timeout", "0s"}, code: 2, err: "--timeout must be positive\n"},
		{name: "rerun refuses half a window", args: []string{"rerun", id1, "--to", "now"}, code: 2, err: "--from and --to go together\n"},
		{name: "rerun refuses a bad id", args: []string{"rerun", "x"}, code: 2, err: "\"x\" is not a valid id\n"},
		{name: "rerun of an unfinished ask says why", args: []string{"rerun", id1, "--live"}, calls: []call{{req: "POST runs/" + id1 + "/rerun", body: `{"as_of":null}`, status: 409, reply: conflict("invalid_transition", `,"state":"running","allowed_actions":[]`)}}, code: 1, err: "run " + id1 + " cannot be re-run: only your own finished ask from Home or a chat, or investigation, can (it is Running)\n"},
		{name: "rerun by another user is refused", args: []string{"rerun", id1, "--live"}, calls: []call{{req: "POST runs/" + id1 + "/rerun", body: `{"as_of":null}`, status: 403, reply: conflict("not_requester", "")}}, code: 1, err: "only the user who started run " + id1 + " can re-run it\n"},
		{name: "rerun without the role is refused", args: []string{"rerun", id1, "--live"}, calls: []call{{req: "POST runs/" + id1 + "/rerun", body: `{"as_of":null}`, status: 403, reply: conflict("forbidden_role", "")}}, code: 1, err: "you may not re-run " + id1 + ": a replay time needs the Admin role, and your role or folders must allow starting it\n"},
		{name: "conclude prints the run", args: []string{"conclude", id1, "--json"}, calls: []call{{req: "POST runs/" + id1 + "/conclude", reply: run}}, out: "{reply:0}\n"},
		{name: "conclude prints the fields", args: []string{"conclude", id1, "-q"}, calls: []call{{req: "POST runs/" + id1 + "/conclude", status: 201, reply: request(`,"status":"queued","state":"queued"`)}}, out: tab("ID\t"+id1, "Status\tqueued", "State\tQueued", "Intent\task", "Investigation\tno", "Trigger\tuser", "Cost\t-", "Dashboard\t-", "Version\t-", "Proposal\t-", "URL\t-", "Error\t-", "Title\t-", "Prompt\t-")},
		{name: "conclude of a finished run says why", args: []string{"conclude", id1}, calls: []call{{req: "POST runs/" + id1 + "/conclude", status: 409, reply: conflict("not_concludable", `,"state":"succeeded","reason":"finished"`), loose: true}}, code: 1, err: "run " + id1 + " is not a running investigation or one stopped at its call budget, so it cannot be asked to conclude (it is Done, reason finished)\n"},
		{name: "conclude passes on a transport-free error", args: []string{"conclude", id1}, calls: []call{{req: "POST runs/" + id1 + "/conclude", status: 404, reply: notFound}}, code: 1, err: "not found (not_found)\n"},
		{name: "conclude refuses a bad id", args: []string{"conclude", "x"}, code: 2, err: "\"x\" is not a valid id\n"},
		{name: "conclude reports an unreadable reply", args: []string{"conclude", id1}, calls: []call{{req: "POST runs/" + id1 + "/conclude", reply: `[]`, loose: true}}, code: 1, err: unreadableJSON},
		{name: "resume sends a note", args: []string{"resume", id1, "--note", "", "--no-wait"}, calls: []call{{req: "POST runs/" + id1 + "/resume", body: `{"note":""}`, status: 201, reply: run}}, out: id1 + "\n"},
		{name: "resume without a note sends no body", args: []string{"resume", id1, "--no-wait"}, calls: []call{{req: "POST runs/" + id1 + "/resume", status: 201, reply: run}}, out: id1 + "\n"},
		{name: "resume refuses a zero timeout", args: []string{"resume", id1, "--timeout", "0s"}, code: 2, err: "--timeout must be positive\n"},
		{name: "resume refuses a bad id", args: []string{"resume", "x"}, code: 2, err: "\"x\" is not a valid id\n"},
		{name: "resume of a run that cannot resume says why", args: []string{"resume", id1}, calls: []call{{req: "POST runs/" + id1 + "/resume", status: 409, reply: conflict("not_continuable", "")}}, code: 1, err: "run " + id1 + " cannot be resumed: only an investigation that failed on a model provider error, and that nothing continued or retried yet, can (it is Queued)\n"},
		{name: "save-answer saves", args: []string{"save-answer", id1}, calls: []call{{req: "POST runs/" + id1 + "/observation", status: 201, reply: `{"observation_id":"` + id2 + `","url":"{server}/o/` + id2 + `","replayed":false,"outcome":"created"}`}}, out: "Saved as an observation: {server}/o/" + id2 + "\n"},
		{name: "save-answer says when it was saved before", args: []string{"save-answer", id1}, calls: []call{{req: "POST runs/" + id1 + "/observation", reply: `{"observation_id":"` + id2 + `","url":"u","replayed":true}`}}, out: "Already an observation: u\n"},
		{name: "save-answer --json prints the body", args: []string{"save-answer", id1, "--json"}, calls: []call{{req: "POST runs/" + id1 + "/observation", reply: `{"observation_id":"` + id2 + `","url":"u"}`}}, out: "{reply:0}\n"},
		{name: "save-answer without an answer says so", args: []string{"save-answer", id1}, calls: []call{{req: "POST runs/" + id1 + "/observation", status: 409, reply: conflict("no_answer", "")}}, code: 1, err: "run " + id1 + " has no answer to save\n"},
		{name: "save-answer of another's run says so", args: []string{"save-answer", id1}, calls: []call{{req: "POST runs/" + id1 + "/observation", status: 404, reply: notFound}}, code: 1, err: "run " + id1 + " was not found, or it is not yours: only the user who started it can save its answer\n"},
		{name: "save-answer without the role says so", args: []string{"save-answer", id1}, calls: []call{{req: "POST runs/" + id1 + "/observation", status: 403, reply: conflict("forbidden_role", "")}}, code: 1, err: "you may not file an observation: your role or your folders do not allow it\n"},
		{name: "save-answer passes on another error", args: []string{"save-answer", id1}, calls: []call{{req: "POST runs/" + id1 + "/observation", status: 409, reply: conflict("restricted_answer", "")}}, code: 1, err: "no (restricted_answer)\n"},
		{name: "save-answer refuses a bad id", args: []string{"save-answer", "x"}, code: 2, err: "\"x\" is not a valid id\n"},
		{name: "save-answer reports an unreadable reply", args: []string{"save-answer", id1}, calls: []call{{req: "POST runs/" + id1 + "/observation", reply: `1`, loose: true}}, code: 1, err: unreadableJSON},
		{
			name:  "answer prints the answer of a run",
			args:  []string{"answer", id1},
			calls: []call{{req: "GET runs/" + id1 + "/answer", reply: `{"finding":{"id":"` + id1 + `","title":"Disk","markdown":"Full.\nSlow.","url":""}}`}},
			out:   "Disk\n\nFull.\nSlow.\n\nThis answer is kept in the chat only. Save it as an observation: observebase save-answer " + id1 + "\n",
		},
		{name: "answer --json prints the body", args: []string{"answer", id1, "--json"}, calls: []call{{req: "GET runs/" + id1 + "/answer", reply: `{"finding":{}}`}}, out: "{reply:0}\n"},
		{name: "answer refuses a bad id", args: []string{"answer", "x"}, code: 2, err: "\"x\" is not a valid id\n"},
		{name: "answer of a run with none is not found", args: []string{"answer", id1}, calls: []call{{req: "GET runs/" + id1 + "/answer", status: 404, reply: notFound}}, code: 1, err: "not found (not_found)\n"},
		{
			name:  "answer dashboard saves the evidence as a dashboard",
			args:  []string{"answer", "dashboard", id1},
			calls: []call{{req: "POST runs/" + id1 + "/answer/dashboard", status: 201, reply: `{"dashboard":{"id":"` + id2 + `"},"version":{"version":1}}`}},
			out:   "Saved as dashboard " + id2 + "\n",
		},
		{name: "answer dashboard reports an unreadable reply", args: []string{"answer", "dashboard", id1}, calls: []call{{req: "POST runs/" + id1 + "/answer/dashboard", reply: `1`, loose: true}}, code: 1, err: unreadableJSON},
		{name: "answer dashboard refuses a bad id", args: []string{"answer", "dashboard", "x"}, code: 2, err: "\"x\" is not a valid id\n"},
	})
}

func anchorDescription() string {
	a, err := anchor.Parse(`{"kind":"position","pos":{"x":0.5,"y":0.5}}`)
	if err != nil {
		panic(err)
	}
	return a.Describe()
}
