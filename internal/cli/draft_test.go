package cli

import (
	"net/http"
	"testing"
)

func TestADraftIsWaitedFor(t *testing.T) {
	t.Parallel()
	args := []string{"logs", "--ask", "q", "--datasource", "loki", "--dry-run"}
	asked := call{req: "POST datasources/loki/draft-query", body: `{"question":"q","from":"now-1h","to":"now","signal":"logs"}`, status: http.StatusAccepted, reply: `{"id":"` + draftID + `","state":"queued"}`}
	read := func(status int, reply string) call {
		return call{req: "GET drafts/" + draftID, status: status, reply: reply}
	}
	down := read(http.StatusInternalServerError, `{"error":"down","code":"internal"}`)
	canceled := call{req: "DELETE drafts/" + draftID, status: http.StatusNoContent}
	written := read(http.StatusOK, `{"state":"succeeded","query":{"query":"x","explanation":"all"}}`)
	runCases(t, []cliCase{
		{name: "until it is written, past a failed read", args: args, calls: []call{asked, read(http.StatusOK, `{"state":"running"}`), down, written}, err: "Query: x\nall\n"},
		{name: "and says why it failed", args: args, calls: []call{asked, read(http.StatusOK, `{"state":"failed","failure":{"code":"cannot_translate","error":"no logs of that"}}`)}, code: 1, err: "no logs of that (cannot_translate)\n"},
		{name: "and says when the agent was turned off meanwhile", args: args, calls: []call{asked, read(http.StatusOK, `{"state":"failed","failure":{"code":"agent_off","error":"off"}}`)}, code: 1, err: agentOffText + "\n"},
		{name: "and says when it was canceled", args: args, calls: []call{asked, read(http.StatusOK, `{"state":"canceled"}`)}, code: 1, err: "the draft was canceled\n"},
		{name: "and is canceled when it cannot be read", args: args, calls: []call{asked, down, down, down, canceled}, code: 1, err: "down (internal)\n"},
		{name: "and is canceled when it is gone", args: args, calls: []call{asked, read(http.StatusNotFound, `{"error":"gone","code":"not_found"}`), canceled}, code: 1, err: "gone (not_found)\n"},
		{name: "and an unreadable answer is an error", args: args, calls: []call{{req: "*", reply: `[]`, loose: true}}, code: 1, err: unreadableJSON},
		{name: "and an unreadable draft is an error", args: args, calls: []call{asked, {req: "*", reply: `[]`, loose: true}, canceled}, code: 1, err: unreadableJSON},
	})
}
