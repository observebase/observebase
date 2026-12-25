package cli

import (
	"strings"
	"testing"
)

func TestMCPSources(t *testing.T) {
	t.Parallel()
	h := func(c string) string { return strings.Repeat(c, 64) }
	full := `{"uid":"docs","name":"Docs","description":"Product docs","url":"https://docs.example.com/mcp","audience":"everyone","secret_header":"Authorization","secret_set":true,"provisioned":true,"private":true,"state":"unreachable","failure":"timeout","checked_at":"` + at1 + `","tools":{"offered":1,"approved":2,"changed":1,"gone":4,"refused":3},"updated_at":"` + at1 + `"}`
	bare := func(fields string) string {
		return `{"uid":"docs","name":"Docs","description":null,"url":"https://docs.example.com/mcp","audience":"admins","secret_header":null,"secret_set":false,"provisioned":false,"private":false,"state":"unchecked","failure":null,"checked_at":null,"tools":{"offered":0,"approved":0,"changed":0,"gone":0,"refused":0},"updated_at":"` + at1 + `"` + fields + `}`
	}
	tools := `{"tools":[` +
		`{"name":"search","state":"approved","refusal":null,"description":"Search the docs\nin full","read_only":true,"hash":"` + h("1") + `","seen":null},` +
		`{"name":"write","state":"offered","refusal":null,"description":"Write a page","read_only":false,"hash":"` + h("2") + `","seen":null},` +
		`{"name":"fetch","state":"changed","refusal":null,"description":"Fetch","read_only":false,"hash":"` + h("3") + `","seen":{"description":"Fetch v2","input_schema":{},"read_only":true,"hash":"` + h("4") + `"}},` +
		`{"name":"drop","state":"refused","refusal":"too large","description":"Drop","read_only":false,"hash":"` + h("5") + `","seen":null},` +
		`{"name":"a b","state":"offered","refusal":null,"description":"","read_only":true,"hash":"` + h("6") + `","seen":null},` +
		`{"name":"purge","state":"offered","refusal":null,"description":"Purge a queue","read_only":false,"destructive":true,"hash":"` + h("7") + `","seen":null}]}`
	listTools := call{req: "GET mcp-sources/docs/tools", reply: tools}
	discovered := func(source, tally string, superseded bool) string {
		s := "false"
		if superseded {
			s = "true"
		}
		return `{"source":` + source + `,"tally":` + tally + `,"superseded":` + s + `}`
	}
	runCases(t, []cliCase{
		{
			name:  "list prints each source with its tool counts",
			args:  []string{"mcp-sources", "list"},
			calls: []call{{req: "GET mcp-sources?limit=250", reply: `{"mcp_sources":[` + full + `,` + bare("") + `]}`}},
			out: tab("UID\tNAME\tSTATE\tAUDIENCE\tTOOLS\tURL",
				"docs\tDocs\tunreachable\teveryone\t2 approved, 1 offered, 1 changed, 4 gone, 3 refused\thttps://docs.example.com/mcp",
				"docs\tDocs\tunchecked\tadmins\t0 approved\thttps://docs.example.com/mcp"),
		},
		{name: "list --json prints the body", args: []string{"--json", "mcp-sources", "list"}, calls: []call{{req: "GET mcp-sources?limit=250", reply: `{"mcp_sources":[]}`}}, out: "{reply:0}\n"},
		{name: "list reports an unreadable reply", args: []string{"mcp-sources", "list"}, calls: []call{{req: "*", reply: `[]`, loose: true}}, code: 1, err: unreadableJSON},
		{name: "list reports a failing read", args: []string{"mcp-sources", "list"}, calls: []call{{req: "GET mcp-sources?limit=250", status: 403, reply: `{"error":"admins only","code":"forbidden"}`}}, code: 1, err: "admins only (forbidden)\n"},
		{name: "list takes at most one uid", args: []string{"mcp-sources", "list", "a", "b"}, code: 2, err: "observebase mcp-sources list takes at most one MCP source uid\n"},
		{name: "list needs a key", bare: true, args: []string{"--server", "{server}", "mcp-sources", "list"}, code: 1, err: msgSignIn + "\n"},
		{
			name:  "list with a uid shows every detail",
			args:  []string{"mcp-sources", "list", "docs"},
			calls: []call{{req: "GET mcp-sources/docs", reply: full}},
			out: tab("UID\tdocs", "Name\tDocs", "Description\tProduct docs", "URL\thttps://docs.example.com/mcp", "Audience\teveryone", "State\tunreachable",
				"Tools\t2 approved, 1 offered, 1 changed, 4 gone, 3 refused", "Secret\tset in Authorization", "Failure\ttimeout", "Checked\t2026-01-02T03:04Z",
				"Managed by\tthe provisioning file", "Network\tprivate addresses allowed by the provisioning file", "Updated\t2026-01-02T03:04Z"),
		},
		{
			name:  "list with a uid leaves out what is not set",
			args:  []string{"mcp-sources", "list", "do cs"},
			calls: []call{{req: "GET mcp-sources/do%20cs", reply: bare("")}},
			out:   tab("UID\tdocs", "Name\tDocs", "URL\thttps://docs.example.com/mcp", "Audience\tadmins", "State\tunchecked", "Tools\t0 approved", "Secret\tnone", "Updated\t2026-01-02T03:04Z"),
		},
		{
			name:  "list with a uid shows a secret without its header",
			args:  []string{"mcp-sources", "list", "docs"},
			calls: []call{{req: "GET mcp-sources/docs", reply: bare(`,"secret_set":true`)}},
			out:   tab("UID\tdocs", "Name\tDocs", "URL\thttps://docs.example.com/mcp", "Audience\tadmins", "State\tunchecked", "Tools\t0 approved", "Secret\tset", "Updated\t2026-01-02T03:04Z"),
		},
		{name: "list with a uid reports a missing source", args: []string{"mcp-sources", "list", "docs"}, calls: []call{{req: "GET mcp-sources/docs", status: 404, reply: notFound}}, code: 1, err: "not found (not_found)\n"},
		{
			name:  "add registers a source with a secret from stdin",
			args:  []string{"mcp-sources", "add", "docs", "--url", "https://docs.example.com/mcp", "--name", "Docs", "--description", "Product docs", "--audience", "admins", "--secret-header", "Authorization", "--secret-stdin"},
			stdin: "Bearer s3cret\n",
			calls: []call{{req: "POST mcp-sources", body: `{"audience":"admins","description":"Product docs","name":"Docs","secret":"Bearer s3cret","secret_header":"Authorization","uid":"docs","url":"https://docs.example.com/mcp"}`, status: 201, reply: full}},
			out:   "Registered MCP source docs; run \"observebase mcp-sources discover docs\" to list its tools\n",
		},
		{name: "add --json prints the body", args: []string{"--json", "mcp-sources", "add", "docs", "--url", "https://d"}, calls: []call{{req: "POST mcp-sources", body: `{"uid":"docs","url":"https://d"}`, status: 201, reply: bare("")}}, out: "{reply:0}\n"},
		{name: "add needs a url", args: []string{"mcp-sources", "add", "docs"}, code: 2, err: "pass the server's address with --url\n"},
		{name: "add needs a header with the secret", args: []string{"mcp-sources", "add", "docs", "--url", "https://d", "--secret-stdin"}, code: 2, err: "--secret-header and --secret-stdin go together\n"},
		{name: "add needs a secret with the header", args: []string{"mcp-sources", "add", "docs", "--url", "https://d", "--secret-header", "X-Key"}, code: 2, err: "--secret-header and --secret-stdin go together\n"},
		{name: "add refuses an empty secret", args: []string{"mcp-sources", "add", "docs", "--url", "https://d", "--secret-header", "X-Key", "--secret-stdin"}, stdin: "\n", code: 2, err: "the credential in standard input is empty\n"},
		{name: "add needs a uid", args: []string{"mcp-sources", "add"}, code: 2, err: "observebase mcp-sources add takes an MCP source uid\n"},
		{name: "add needs a key", bare: true, args: []string{"--server", "{server}", "mcp-sources", "add", "docs", "--url", "https://d"}, code: 1, err: msgSignIn + "\n"},
		{name: "add reports a refused source", args: []string{"mcp-sources", "add", "docs", "--url", "https://d"}, calls: []call{{req: "POST mcp-sources", body: `{"uid":"docs","url":"https://d"}`, status: 422, reply: `{"error":"domain not allowed","code":"invalid_mcp_source","fields":[{"field":"url","message":"domain not allowed"}]}`}}, code: 1, err: "domain not allowed (invalid_mcp_source)\n"},
		{name: "edit changes what it is given", args: []string{"mcp-sources", "edit", "docs", "--description", "", "--url", "https://e", "--clear-secret"}, calls: []call{{req: "PATCH mcp-sources/docs", body: `{"clear_secret":true,"description":"","url":"https://e"}`, reply: bare("")}}, out: "Updated MCP source docs\n"},
		{name: "edit replaces the secret", args: []string{"--json", "mcp-sources", "edit", "docs", "--secret-stdin"}, stdin: "k2", calls: []call{{req: "PATCH mcp-sources/docs", body: `{"secret":"k2"}`, reply: bare("")}}, out: "{reply:0}\n"},
		{name: "edit refuses a new and a cleared secret", args: []string{"mcp-sources", "edit", "docs", "--secret-stdin", "--clear-secret"}, code: 2, err: "choose --secret-stdin or --clear-secret, not both\n"},
		{name: "edit needs a change", args: []string{"mcp-sources", "edit", "docs"}, code: 2, err: "pass at least one flag to change\n"},
		{name: "edit refuses an empty secret", args: []string{"mcp-sources", "edit", "docs", "--secret-stdin"}, code: 2, err: "the credential in standard input is empty\n"},
		{name: "edit needs a key", bare: true, args: []string{"--server", "{server}", "mcp-sources", "edit", "docs", "--name", "n"}, code: 1, err: msgSignIn + "\n"},
		{name: "edit reports a provisioned source", args: []string{"mcp-sources", "edit", "docs", "--name", "n"}, calls: []call{{req: "PATCH mcp-sources/docs", body: `{"name":"n"}`, status: 409, reply: `{"error":"managed by the file","code":"provisioned"}`}}, code: 1, err: "managed by the file (provisioned)\n"},
		{name: "remove removes it", args: []string{"mcp-sources", "remove", "docs"}, calls: []call{{req: "DELETE mcp-sources/docs", status: 204}}, out: "Removed MCP source docs\n"},
		{name: "remove --json prints nothing", args: []string{"--json", "mcp-sources", "remove", "docs"}, calls: []call{{req: "DELETE mcp-sources/docs", status: 204}}},
		{name: "remove needs a key", bare: true, args: []string{"--server", "{server}", "mcp-sources", "remove", "docs"}, code: 1, err: msgSignIn + "\n"},
		{name: "remove reports a missing source", args: []string{"mcp-sources", "remove", "docs"}, calls: []call{{req: "DELETE mcp-sources/docs", status: 404, reply: notFound}}, code: 1, err: "not found (not_found)\n"},
		{
			name:  "discover prints the tally and the tools that stopped",
			args:  []string{"mcp-sources", "discover", "docs"},
			calls: []call{{req: "POST mcp-sources/docs/discover", body: `{}`, reply: discovered(bare(""), `{"found":4,"new":1,"changed":2,"gone":0,"ignored":1}`, false)}},
			out:   "Found 4 tools: 1 new, 2 changed, 0 gone, 1 ignored\n",
			err:   "2 changed tools stopped being served until you approve them again\n",
		},
		{
			name:  "discover names one changed tool",
			args:  []string{"mcp-sources", "discover", "docs"},
			calls: []call{{req: "POST mcp-sources/docs/discover", body: `{}`, reply: discovered(bare(""), `{"found":1,"new":0,"changed":1,"gone":0,"ignored":0}`, false)}},
			out:   "Found 1 tools: 0 new, 1 changed, 0 gone, 0 ignored\n",
			err:   "1 changed tool stopped being served until you approve it again\n",
		},
		{name: "discover says nothing changed when it lost a race", args: []string{"mcp-sources", "discover", "docs"}, calls: []call{{req: "POST mcp-sources/docs/discover", body: `{}`, reply: discovered(bare(""), `{"found":0,"new":0,"changed":0,"gone":0,"ignored":0}`, true)}}, out: "Another discovery of this source finished first; its result is stored, so this one changed nothing\n"},
		{name: "discover reports a failed discovery", args: []string{"mcp-sources", "discover", "docs"}, calls: []call{{req: "POST mcp-sources/docs/discover", body: `{}`, reply: discovered(bare(`,"failure":"unauthorized"`), `{"found":0,"new":0,"changed":0,"gone":0,"ignored":0}`, false)}}, code: 1, err: "discovery failed: unauthorized\n"},
		{name: "discover --json prints the body", args: []string{"--json", "mcp-sources", "discover", "docs"}, calls: []call{{req: "POST mcp-sources/docs/discover", body: `{}`, reply: discovered(bare(""), `{"found":0,"new":0,"changed":0,"gone":0,"ignored":0}`, false)}}, out: "{reply:0}\n"},
		{name: "discover reports an unreadable reply", args: []string{"mcp-sources", "discover", "docs"}, calls: []call{{req: "*", reply: `[]`, loose: true}}, code: 1, err: unreadableJSON},
		{name: "discover needs a key", bare: true, args: []string{"--server", "{server}", "mcp-sources", "discover", "docs"}, code: 1, err: msgSignIn + "\n"},
		{name: "discover reports a failing call", args: []string{"mcp-sources", "discover", "docs"}, calls: []call{{req: "POST mcp-sources/docs/discover", body: `{}`, status: 404, reply: notFound}}, code: 1, err: "not found (not_found)\n"},
		{
			name:  "tools lists what discovery found",
			args:  []string{"mcp-sources", "tools", "docs"},
			calls: []call{listTools},
			out: tab("TOOL\tSTATE\tREAD-ONLY\tNOTE",
				"search\tapproved\tyes\tSearch the docs",
				"write\toffered\tno\tWrite a page",
				"fetch\tchanged\tyes\tFetch",
				"drop\trefused\tno\trefused: too large",
				"a b\toffered\tyes\t",
				"purge\toffered\tno\tdestructive: Purge a queue"),
		},
		{name: "tools --json prints the body", args: []string{"--json", "mcp-sources", "tools", "docs"}, calls: []call{listTools}, out: "{reply:0}\n"},
		{name: "tools reports an unreadable reply", args: []string{"mcp-sources", "tools", "docs"}, calls: []call{{req: "*", reply: `[]`, loose: true}}, code: 1, err: unreadableJSON},
		{name: "tools needs a key", bare: true, args: []string{"--server", "{server}", "mcp-sources", "tools", "docs"}, code: 1, err: msgSignIn + "\n"},
		{name: "tools reports a missing source", args: []string{"mcp-sources", "tools", "docs"}, calls: []call{{req: "GET mcp-sources/docs/tools", status: 404, reply: notFound}}, code: 1, err: "not found (not_found)\n"},
		{name: "approve pins a read-only tool by its hash", args: []string{"mcp-sources", "approve", "docs", "search"}, calls: []call{listTools, {req: "POST mcp-sources/docs/tools/search/approve", body: `{"hash":"` + h("1") + `"}`, reply: `{"name":"search"}`}}, out: "Approved search\n"},
		{name: "approve pins a changed tool as it is now", args: []string{"mcp-sources", "approve", "docs", "fetch"}, calls: []call{listTools, {req: "POST mcp-sources/docs/tools/fetch/approve", body: `{"hash":"` + h("4") + `"}`, reply: `{"name":"fetch"}`}}, out: "Approved fetch\n"},
		{name: "approve escapes the tool name", args: []string{"--json", "mcp-sources", "approve", "docs", "a b"}, calls: []call{listTools, {req: "POST mcp-sources/docs/tools/a%20b/approve", body: `{"hash":"` + h("6") + `"}`, reply: `{"name":"a b"}`}}, out: "{reply:1}\n"},
		{
			name:  "approve warns about a tool not marked read-only",
			args:  []string{"mcp-sources", "approve", "docs", "write"},
			calls: []call{listTools, {req: "POST mcp-sources/docs/tools/write/approve", body: `{"hash":"` + h("2") + `"}`, reply: `{"name":"write"}`}},
			out:   "Approved write\n",
			err:   "The server does not mark write as read-only: an agent may now ask to call it, and each call runs only after a user approves it\n",
		},
		{
			name:  "approve warns about a destructive tool",
			args:  []string{"mcp-sources", "approve", "docs", "purge"},
			calls: []call{listTools, {req: "POST mcp-sources/docs/tools/purge/approve", body: `{"hash":"` + h("7") + `"}`, reply: `{"name":"purge"}`}},
			out:   "Approved purge\n",
			err:   "The server marks purge as destructive: an agent may now ask to call it, and each call runs only after a user approves it\n",
		},
		{
			name:  "approve explains a refused tool",
			args:  []string{"mcp-sources", "approve", "docs", "drop"},
			calls: []call{listTools, {req: "POST mcp-sources/docs/tools/drop/approve", body: `{"hash":"` + h("5") + `"}`, status: 409, reply: `{"error":"tool is refused","code":"tool_refused","refusal":"too large"}`}},
			code:  1,
			err:   "tool is refused (tool_refused)\nA tool whose description or input schema is too large cannot be approved\n",
		},
		{name: "approve passes on any other refusal", args: []string{"mcp-sources", "approve", "docs", "search"}, calls: []call{listTools, {req: "POST mcp-sources/docs/tools/search/approve", body: `{"hash":"` + h("1") + `"}`, status: 409, reply: `{"error":"tool changed","code":"hash_mismatch"}`}}, code: 1, err: "tool changed (hash_mismatch)\n"},
		{name: "approve names a tool discovery has not found", args: []string{"mcp-sources", "approve", "docs", "nope"}, calls: []call{listTools}, code: 1, err: "MCP source docs has no tool nope; run \"observebase mcp-sources discover docs\" first\n"},
		{name: "approve reports a failing tool list", args: []string{"mcp-sources", "approve", "docs", "search"}, calls: []call{{req: "GET mcp-sources/docs/tools", status: 404, reply: notFound}}, code: 1, err: "not found (not_found)\n"},
		{name: "approve needs a tool or --all-read-only", args: []string{"mcp-sources", "approve", "docs"}, code: 2, err: "pass a tool name, or --all-read-only to approve every read-only tool\n"},
		{name: "approve refuses a tool with --all-read-only", args: []string{"mcp-sources", "approve", "docs", "search", "--all-read-only"}, code: 2, err: "--all-read-only takes an MCP source uid and no tool name\n"},
		{name: "approve needs a key", bare: true, args: []string{"--server", "{server}", "mcp-sources", "approve", "docs", "search"}, code: 1, err: msgSignIn + "\n"},
		{name: "approve --all-read-only counts the approved tools", args: []string{"mcp-sources", "approve", "docs", "--all-read-only"}, calls: []call{{req: "POST mcp-sources/docs/tools/approve-read-only", body: `{}`, reply: `{"approved":[{"name":"search"},{"name":"a b"}]}`}}, out: "Approved 2 tools\n"},
		{name: "approve --all-read-only names one tool", args: []string{"mcp-sources", "approve", "docs", "--all-read-only"}, calls: []call{{req: "POST mcp-sources/docs/tools/approve-read-only", body: `{}`, reply: `{"approved":[{"name":"search"}]}`}}, out: "Approved 1 tool\n"},
		{name: "approve --all-read-only --json prints the body", args: []string{"--json", "mcp-sources", "approve", "docs", "--all-read-only"}, calls: []call{{req: "POST mcp-sources/docs/tools/approve-read-only", body: `{}`, reply: `{"approved":[]}`}}, out: "{reply:0}\n"},
		{name: "approve --all-read-only reports an unreadable reply", args: []string{"mcp-sources", "approve", "docs", "--all-read-only"}, calls: []call{{req: "*", reply: `[]`, loose: true}}, code: 1, err: unreadableJSON},
		{name: "approve --all-read-only reports a failing call", args: []string{"mcp-sources", "approve", "docs", "--all-read-only"}, calls: []call{{req: "POST mcp-sources/docs/tools/approve-read-only", body: `{}`, status: 404, reply: notFound}}, code: 1, err: "not found (not_found)\n"},
		{name: "revoke withdraws an approval", args: []string{"mcp-sources", "revoke", "docs", "search"}, calls: []call{{req: "POST mcp-sources/docs/tools/search/revoke", body: `{}`, reply: `{"name":"search"}`}}, out: "Withdrew the approval of search\n"},
		{name: "revoke --json prints the body", args: []string{"--json", "mcp-sources", "revoke", "docs", "search"}, calls: []call{{req: "POST mcp-sources/docs/tools/search/revoke", body: `{}`, reply: `{"name":"search"}`}}, out: "{reply:0}\n"},
		{name: "revoke needs a tool", args: []string{"mcp-sources", "revoke", "docs"}, code: 2, err: "observebase mcp-sources revoke takes an MCP source uid and a tool name\n"},
		{name: "revoke needs a key", bare: true, args: []string{"--server", "{server}", "mcp-sources", "revoke", "docs", "search"}, code: 1, err: msgSignIn + "\n"},
		{name: "revoke reports a failing call", args: []string{"mcp-sources", "revoke", "docs", "search"}, calls: []call{{req: "POST mcp-sources/docs/tools/search/revoke", body: `{}`, status: 409, reply: `{"error":"not approved","code":"invalid_transition"}`}}, code: 1, err: "not approved (invalid_transition)\n"},
	})
}
