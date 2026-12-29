package cli

import (
	"strings"
	"testing"
)

func TestKnowledge(t *testing.T) {
	t.Parallel()
	entry := func(fields string) string {
		return `{"id":"` + id1 + `","kind":"runbook","title":"Pool is full","services":["checkout","cart"],"version":2,"author":{"label":"Ada"},"updated_at":"2026-03-01T12:00:00Z"` + fields + `}`
	}
	proposal := func(fields string) string {
		return `{"id":"` + id1 + `","kind":"knowledge","entry_kind":"lesson","title":"Pool is full","services":[],"state":"open","revision":1,"summary":"Pool is full","actor":{"label":"Ada"}` + fields + `}`
	}
	runCases(t, []cliCase{
		{
			name:  "list prints the entries",
			args:  []string{"knowledge", "list", "--kind", "runbook", "--service", "checkout", "--search", "pool"},
			calls: []call{{req: "GET knowledge?kind=runbook&limit=50&q=pool&service=checkout", reply: `{"knowledge":[` + entry("") + `],"next_cursor":null}`}},
			out:   tab("ID\tKIND\tUPDATED\tSERVICES\tTITLE", id1+"\trunbook\t2026-03-01T12:00Z\tcheckout, cart\tPool is full"),
		},
		{name: "list refuses an unknown kind", args: []string{"knowledge", "list", "--kind", "x"}, code: 2, err: "--kind must be one of runbook, lesson\n"},
		{name: "list refuses a bad limit", args: []string{"knowledge", "list", "--limit", "0"}, code: 2, err: "--limit must be 1 to 200\n"},
		{
			name:  "show prints the text and a file that is gone",
			args:  []string{"knowledge", "show", id1},
			calls: []call{{req: "GET knowledge/" + id1, reply: entry(`,"body":"First.\nSecond.","source_path":"runbooks/pool.md","source_gone":true,"approved_by":"Eve"`)}},
			out:   tab("Title\tPool is full", "ID\t"+id1, "Kind\trunbook", "Version\t2", "Services\tcheckout, cart", "Author\tAda", "Approved by\tEve", "File\trunbooks/pool.md (the file is gone)", "Updated\t2026-03-01T12:00Z") + "\nFirst.\nSecond.\n",
		},
		{
			name:  "list --json prints the body",
			args:  []string{"knowledge", "list", "--json"},
			calls: []call{{req: "GET knowledge?limit=50", reply: `{"knowledge":[],"next_cursor":null}`}},
			out:   "{reply:0}\n",
		},
		{
			name:  "list passes on what the server refuses",
			args:  []string{"knowledge", "list"},
			calls: []call{{req: "GET knowledge?limit=50", status: 403, reply: `{"error":"no","code":"forbidden"}`}},
			code:  1,
			err:   "no (forbidden)\n",
		},
		{
			name:  "list says when the reply is not one it knows",
			args:  []string{"knowledge", "list"},
			calls: []call{{req: "GET knowledge?limit=50", reply: `{"knowledge":1}`, loose: true}},
			code:  1,
			err:   "the server sent a response the CLI cannot read; check that the CLI and the server versions match\n",
		},
		{
			name:  "proposals says when the reply is not one it knows",
			args:  []string{"knowledge", "proposals"},
			calls: []call{{req: "GET knowledge/proposals?limit=50", reply: `{"proposals":1}`, loose: true}},
			code:  1,
			err:   "the server sent a response the CLI cannot read; check that the CLI and the server versions match\n",
		},
		{
			name:  "show says when the reply is not one it knows",
			args:  []string{"knowledge", "show", id1},
			calls: []call{{req: "GET knowledge/" + id1, reply: `{"title":1}`, loose: true}},
			code:  1,
			err:   "the server sent a response the CLI cannot read; check that the CLI and the server versions match\n",
		},
		{
			name:  "a proposal says when the reply is not one it knows",
			args:  []string{"proposals", "show", id1},
			calls: []call{{req: "GET proposals/" + id1, reply: `{"kind":"knowledge","title":1}`, loose: true}},
			code:  1,
			err:   "the server sent a response the CLI cannot read; check that the CLI and the server versions match\n",
		},
		{name: "proposals refuses a bad limit", args: []string{"knowledge", "proposals", "--limit", "0"}, code: 2, err: "--limit must be 1 to 100\n"},
		{name: "show refuses a bad id", args: []string{"knowledge", "show", "x"}, code: 2, err: "\"x\" is not a valid id\n"},
		{
			name:  "proposals prints what waits",
			args:  []string{"knowledge", "proposals", "--entry", id2, "--state", "all"},
			calls: []call{{req: "GET knowledge/proposals?knowledge_id=" + id2 + "&limit=50&state=all", reply: `{"proposals":[` + proposal("") + `,` + proposal(`,"base_version":1`) + `],"next_cursor":null}`}},
			out:   tab("ID\tSTATE\tREVISION\tSUGGESTS\tTITLE", id1+"\topen\t1\tnew lesson\tPool is full", id1+"\topen\t1\tchange to a lesson\tPool is full"),
		},
		{name: "proposals refuses an unknown state", args: []string{"knowledge", "proposals", "--state", "x"}, code: 2, err: "--state must be one of open, merged, discarded, all\n"},
		{name: "proposals refuses a bad entry", args: []string{"knowledge", "proposals", "--entry", "x"}, code: 2, err: "\"x\" is not a valid id\n"},
		{
			name:  "a proposal shows its text and conflicts",
			args:  []string{"proposals", "show", id1},
			calls: []call{{req: "GET proposals/" + id1, reply: proposal(`,"knowledge_id":"` + id2 + `","base_version":1,"entry":{"body":"Raise it."},"changed":["body"],"conflicts":["body"],"allowed_actions":["merge","discard"]`)}},
			out: tab("Title\tPool is full", "ID\t"+id1, "Suggests\tchange to a lesson", "Entry\t"+id2, "State\topen", "Revision\t1", "Services\t-", "Author\tAda", "Changes\tbody") +
				"\nRaise it.\n\nConflicts\n  field body: the entry changed too\n\nAllowed actions: merge, discard\n",
		},
		{
			name:  "a discarded proposal shows its summary and why",
			args:  []string{"proposals", "show", id1},
			calls: []call{{req: "GET proposals/" + id1, reply: strings.Replace(proposal(`,"entry":{"body":"Raise it."},"close_reason":"Known already"`), `"summary":"Pool is full"`, `"summary":"It cost an hour"`, 1)}},
			out: tab("Title\tPool is full", "ID\t"+id1, "Suggests\tnew lesson", "Entry\t-", "State\topen", "Revision\t1", "Services\t-", "Author\tAda", "Summary\tIt cost an hour", "Discarded because\tKnown already") +
				"\nRaise it.\n\nAllowed actions: -\n",
		},
		{
			name:  "merge takes a side of a field",
			args:  []string{"proposals", "merge", id1, "--revision", "1", "--take", "field:body=theirs"},
			calls: []call{{req: "POST proposals/" + id1 + "/merge", body: `{"revision":1,"choices":[{"kind":"field","id":"body","take":"theirs"}]}`, reply: proposal("")}},
			out:   "Merged into the knowledge base\n",
		},
		{
			name:  "merge says which proposed field the entry did not take",
			args:  []string{"proposals", "merge", id1, "--revision", "1", "--take", "field:body=ours"},
			calls: []call{{req: "POST proposals/" + id1 + "/merge", body: `{"revision":1,"choices":[{"kind":"field","id":"body","take":"ours"}]}`, reply: proposal("")}},
			out:   "Merged into the knowledge base\nThe proposed change to field \"body\" was dropped; the entry keeps its own\n",
		},
	})
}
