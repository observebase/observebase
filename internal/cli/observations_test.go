package cli

import (
	"strings"
	"testing"
)

func TestObservations(t *testing.T) {
	t.Parallel()
	obs := func(fields string) string {
		return `{"observation":{"id":"` + id1 + `","title":"Disk"` + fields + `}}`
	}
	block := func(kind, state string) string {
		return `{"block":{"id":"` + id2 + `","kind":"` + kind + `","state":"` + state + `","version":2}}`
	}
	panelFile := map[string]string{"p.json": `{"id":"p1","type":"stat"}`}
	long := strings.Repeat("w", 90)
	runCases(t, []cliCase{
		{
			name:  "new starts an observation with a first text block",
			args:  []string{"o", "new", "Disk", "full", "--folder", id2, "--from", at1, "--to", at1, "--text-file", "{dir}/t.md"},
			files: map[string]string{"t.md": "# Notes"},
			calls: []call{{req: "POST observations", body: `{"title":"Disk full","folder_id":"` + id2 + `","from":"` + at1 + `","to":"` + at1 + `","first_block":{"kind":"text","body":{"markdown":"# Notes"}}}`, status: 201, reply: obs(`,"url":"{server}/o/` + id1 + `"`)}},
			out:   "Created Disk {server}/o/" + id1 + "\n",
		},
		{name: "new --json prints the body", args: []string{"observations", "new", "Disk", "--text", "hi", "--json"}, calls: []call{{req: "POST observations", body: `{"title":"Disk","first_block":{"kind":"text","body":{"markdown":"hi"}}}`, status: 201, reply: obs("")}}, out: "{reply:0}\n"},
		{name: "new refuses half a range", args: []string{"o", "new", "D", "--from", at1}, code: 2, err: "--from and --to are given together\n"},
		{name: "new refuses both text sources", args: []string{"o", "new", "D", "--text", "a", "--text-file", "b"}, code: 2, err: "--text and --text-file cannot be used together\n"},
		{name: "new refuses a missing text file", args: []string{"o", "new", "D", "--text-file", "{dir}/none"}, code: 2, err: "cannot read {dir}/none: open {dir}/none: no such file or directory\n"},
		{name: "new refuses a bad folder", args: []string{"o", "new", "D", "--folder", "f"}, code: 2, err: "\"f\" is not a valid id\n"},
		{name: "new reports an unreadable reply", args: []string{"o", "new", "D"}, calls: []call{{req: "POST observations", body: `{"title":"D"}`, status: 201, reply: `[]`, loose: true}}, code: 1, err: unreadableJSON},
		{
			name: "show prints the fields, answers and blocks",
			args: []string{"o", "show", id1},
			calls: []call{{req: "GET observations/" + id1, reply: obs(`,"state":"open","summary":"was full","url":"u","findings":[{"run_id":"` + id3 + `","no_incident":true},{"run_id":"` + id4 + `"}],"blocks":[` +
				`{"id":"` + id2 + `","kind":"text","state":"live","position":0,"width":"full","version":1,"body":{"markdown":"` + long + `\nmore"}},` +
				`{"id":"` + id3 + `","kind":"panel","state":"requested","position":1,"width":"half","height":240,"version":3,"body":{"panel":{"title":"CPU"},"from":"` + at1 + `","to":"` + at1 + `"}},` +
				`{"id":"` + id4 + `","kind":"panel","state":"live","position":2,"width":"half","version":1,"body":{"panel":{"title":""}}},` +
				`{"id":"` + id4 + `","kind":"snapshot","state":"live","position":3,"width":"half","version":1,"body":{}}]`)}},
			out: tab("Title\tDisk", "State\topen", "Last summary\twas full", "URL\tu") + "\nAnswer of run " + id3 + "\nNo incident found.\n\n" +
				tab("POS\tID\tKIND\tSTATE\tVERSION\tWIDTH\tHEIGHT\tRANGE\tCONTENT",
					"0\t"+id2+"\ttext\tlive\t1\tfull\tauto\t-\t"+strings.Repeat("w", 77)+"...",
					"1\t"+id3+"\tpanel\trequested\t3\thalf\t240\t2026-01-02T03:04Z..2026-01-02T03:04Z\tCPU",
					"2\t"+id4+"\tpanel\tlive\t1\thalf\tauto\tpage\t-",
					"3\t"+id4+"\tsnapshot\tlive\t1\thalf\tauto\t-\t-"),
		},
		{name: "show of a resolved observation calls it the summary", args: []string{"o", "show", id1}, calls: []call{{req: "GET observations/" + id1, reply: obs(`,"state":"resolved","summary":"done","url":"u","blocks":[]`)}}, out: tab("Title\tDisk", "State\tresolved", "Summary\tdone", "URL\tu")},
		{name: "show without a summary prints a dash", args: []string{"o", "show", id1}, calls: []call{{req: "GET observations/" + id1, reply: obs(`,"state":"open","summary":null,"url":"u"`)}}, out: tab("Title\tDisk", "State\topen", "Summary\t-", "URL\tu")},
		{name: "show refuses a bad id", args: []string{"o", "show", "x"}, code: 2, err: "\"x\" is not a valid id\n"},
		{name: "show reports a failing read", args: []string{"o", "show", id1}, calls: []call{{req: "GET observations/" + id1, status: 404, reply: notFound}}, code: 1, err: "not found (not_found)\n"},
		{
			name:  "add adds a half width text block at a position",
			args:  []string{"o", "add", id1, "--text", "hello", "--half", "--position", "0"},
			calls: []call{{req: "POST observations/" + id1 + "/blocks", body: `{"kind":"text","body":{"markdown":"hello"},"width":"half","position":0}`, status: 201, reply: block("text", "live")}},
			out:   "Added text block " + id2 + " (live)\n",
		},
		{
			name:  "add adds a panel with its range, variables, width and height",
			args:  []string{"o", "add", id1, "--panel-file", "{dir}/p.json", "--from", at1, "--to", at1, "--var", "svc=a", "--var", "svc=b", "--width", "third", "--height", "240"},
			files: panelFile,
			calls: []call{{req: "POST observations/" + id1 + "/blocks", body: `{"kind":"panel","body":{"panel":{"id":"p1","type":"stat"},"from":"` + at1 + `","to":"` + at1 + `","variable_values":{"svc":["a","b"]}},"width":"third","height":240}`, status: 201, reply: block("panel", "requested")}},
			out:   "Added panel block " + id2 + " (requested)\n",
		},
		{name: "add freezes a snapshot", args: []string{"o", "add", id1, "--snapshot-of", id3}, calls: []call{{req: "POST observations/" + id1 + "/blocks", body: `{"kind":"snapshot","from_block_id":"` + id3 + `"}`, status: 201, reply: block("snapshot", "live")}}, out: "Added snapshot block " + id2 + " (live)\n"},
		{name: "add needs exactly one source", args: []string{"o", "add", id1, "--text", "a", "--snapshot-of", id3}, code: 2, err: "give exactly one of --text, --text-file, --panel-file and --snapshot-of\n"},
		{name: "add needs a source", args: []string{"o", "add", id1}, code: 2, err: "give exactly one of --text, --text-file, --panel-file and --snapshot-of\n"},
		{name: "add --from goes with a panel", args: []string{"o", "add", id1, "--text", "a", "--from", at1}, code: 2, err: "--from and --to go with --panel-file\n"},
		{name: "add --var goes with a panel", args: []string{"o", "add", id1, "--text", "a", "--var", "a=b"}, code: 2, err: "--var goes with --panel-file\n"},
		{name: "add refuses a bad variable", args: []string{"o", "add", id1, "--panel-file", "{dir}/p.json", "--var", "a="}, files: panelFile, code: 2, err: "--var takes name=value, such as --var service=checkout; repeat it for more values\n"},
		{name: "add refuses half a panel range", args: []string{"o", "add", id1, "--panel-file", "{dir}/p.json", "--to", at1}, files: panelFile, code: 2, err: "--from and --to are given together\n"},
		{name: "add refuses a panel that is not an object", args: []string{"o", "add", id1, "--panel-file", "{dir}/p.json"}, files: map[string]string{"p.json": `[1]`}, code: 2, err: "{dir}/p.json must hold one JSON object, the panel\n"},
		{name: "add refuses a missing panel file", args: []string{"o", "add", id1, "--panel-file", "{dir}/none"}, code: 2, err: "cannot read {dir}/none: open {dir}/none: no such file or directory\n"},
		{name: "add refuses a bad snapshot id", args: []string{"o", "add", id1, "--snapshot-of", "s"}, code: 2, err: "\"s\" is not a valid id\n"},
		{name: "add refuses two widths", args: []string{"o", "add", id1, "--text", "a", "--half", "--width", "full"}, code: 2, err: "give one of --width, --half and --full\n"},
		{name: "add refuses a zero height", args: []string{"o", "add", id1, "--text", "a", "--height", "0"}, code: 2, err: "--height takes a number of pixels, 120 to 960\n"},
		{name: "add refuses both text sources", args: []string{"o", "add", id1, "--text", "a", "--text-file", "b"}, code: 2, err: "--text and --text-file cannot be used together\n"},
		{name: "add refuses a bad id", args: []string{"o", "add", "x"}, code: 2, err: "\"x\" is not a valid id\n"},
		{name: "resolve closes it", args: []string{"o", "resolve", id1, "--summary", "fixed"}, calls: []call{{req: "POST observations/" + id1 + "/resolve", body: `{"summary":"fixed"}`, reply: obs("")}}, out: "Resolved Disk\n"},
		{name: "resolve needs a summary", args: []string{"o", "resolve", id1}, code: 2, err: "--summary <line> is required\n"},
		{name: "resolve refuses extra words", args: []string{"o", "resolve", id1, "fixed", "it"}, code: 2, err: "observebase o resolve takes one observation id; a summary of several words goes in quotes after --summary\n"},
		{name: "delete needs --yes", args: []string{"o", "delete", id1}, code: 2, err: "deleting " + id1 + " moves it with its blocks, RCA revisions and discussion to the trash for everyone; rerun with --yes\n"},
		{name: "delete deletes it", args: []string{"o", "delete", id1, "--yes"}, calls: []call{{req: "DELETE observations/" + id1, status: 204}}, out: "Deleted observation " + id1 + "\n"},
		{
			name:  "list filters by folder, state and title",
			args:  []string{"o", "list", "--folder", id2, "--state", "open", "--title", "disk"},
			calls: []call{{req: "GET observations?folder_id=" + id2 + "&limit=50&q=disk&state=open", reply: `{"observations":[{"id":"` + id1 + `","title":"Disk","state":"open","updated_at":"` + at1 + `"}],"next_cursor":"n","total_count":1}`}},
			out:   tab("ID\tTITLE\tSTATE\tUPDATED", id1+"\tDisk\topen\t2026-01-02T03:04Z"),
			err:   "Showing 1 of 1. More: --cursor n, or --all for every page.\n",
		},
		{
			name:  "list shows the observations of custom agents when asked",
			args:  []string{"o", "list", "--include-agents"},
			calls: []call{{req: "GET observations?include_agents=true&limit=50", reply: `{"observations":[{"id":"` + id1 + `","title":"Watcher","state":"open","updated_at":"` + at1 + `"}],"next_cursor":null,"total_count":1}`}},
			out:   tab("ID\tTITLE\tSTATE\tUPDATED", id1+"\tWatcher\topen\t2026-01-02T03:04Z"),
			err:   "Page 1 of 1 (1 total)\n",
		},
		{name: "list refuses an unknown state", args: []string{"o", "list", "--state", "x"}, code: 2, err: "--state must be open or resolved\n"},
		{name: "list refuses a bad folder", args: []string{"o", "list", "--folder", "f"}, code: 2, err: "\"f\" is not a valid id\n"},
		{name: "list refuses a bad limit", args: []string{"o", "list", "--limit", "101"}, code: 2, err: "--limit must be 1 to 100\n"},
		{name: "list needs a key", bare: true, args: []string{"--server", "{server}", "o", "list"}, code: 1, err: msgSignIn + "\n"},
		{name: "list reports a failing read", args: []string{"o", "list"}, calls: []call{{req: "GET observations?limit=50", status: 400, reply: `{"error":"bad","code":"invalid_request"}`}}, code: 1, err: "bad (invalid_request)\n"},
		{name: "keep keeps a block", args: []string{"o", "keep", id2, "--version", "2"}, calls: []call{{req: "POST blocks/" + id2 + "/keep", body: `{"version":2}`, reply: block("text", "live")}}, out: "Kept text block " + id2 + "\n"},
		{name: "keep needs a version", args: []string{"o", "keep", id2}, code: 2, err: "--version <n> is required, the block's version from observebase o show\n"},
		{name: "discard discards a block", args: []string{"o", "discard", id2}, calls: []call{{req: "POST blocks/" + id2 + "/discard", status: 204}}, out: "Discarded block " + id2 + "\n"},
		{name: "publish prints the revision", args: []string{"o", "publish", id1}, calls: []call{{req: "POST observations/" + id1 + "/rcas", status: 201, reply: `{"rca":{"revision":2,"title":"Disk"}}`}}, out: "Published revision 2 of Disk\n"},
		{
			name:  "edit-block changes the text, width, height and position",
			args:  []string{"o", "edit-block", id2, "--version", "2", "--text", "new", "--full", "--height", "0", "--position", "1"},
			calls: []call{{req: "PATCH blocks/" + id2, body: `{"version":2,"body":{"markdown":"new"},"width":"full","height":null,"position":1}`, reply: block("text", "live")}},
			out:   "Changed text block " + id2 + "\n",
		},
		{
			name:  "edit-block changes a panel and its range",
			args:  []string{"o", "edit-block", id2, "--version", "2", "--panel-file", "{dir}/p.json", "--from", at1, "--to", at1, "--half", "--height", "300"},
			files: panelFile,
			calls: []call{{req: "PATCH blocks/" + id2, body: `{"version":2,"body":{"panel":{"id":"p1","type":"stat"},"from":"` + at1 + `","to":"` + at1 + `"},"width":"half","height":300}`, reply: block("panel", "live")}},
			out:   "Changed panel block " + id2 + "\n",
		},
		{name: "edit-block follows the page", args: []string{"o", "edit-block", id2, "--version", "2", "--follow-page", "--width", "third"}, calls: []call{{req: "PATCH blocks/" + id2, body: `{"version":2,"follow_page":true,"width":"third"}`, reply: block("panel", "live")}}, out: "Changed panel block " + id2 + "\n"},
		{name: "edit-block needs a version", args: []string{"o", "edit-block", id2, "--text", "a"}, code: 2, err: "--version <n> is required, the block's version from observebase o show\n"},
		{name: "edit-block refuses two widths", args: []string{"o", "edit-block", id2, "--version", "1", "--half", "--full"}, code: 2, err: "give one of --width, --half and --full\n"},
		{name: "edit-block needs a change", args: []string{"o", "edit-block", id2, "--version", "1"}, code: 2, err: "give something to change: --text, --text-file, --panel-file, --width, --height, --position or --follow-page\n"},
		{name: "edit-block refuses a negative position", args: []string{"o", "edit-block", id2, "--version", "1", "--position", "-1"}, code: 2, err: "--position must be 0 or more\n"},
		{name: "edit-block refuses text with a panel", args: []string{"o", "edit-block", id2, "--version", "1", "--text", "a", "--panel-file", "p"}, code: 2, err: "give --text or --text-file, or --panel-file, not both\n"},
		{name: "edit-block refuses --follow-page with text", args: []string{"o", "edit-block", id2, "--version", "1", "--text", "a", "--follow-page"}, code: 2, err: "--follow-page goes without --text, --text-file or --panel-file\n"},
		{name: "edit-block refuses a range without a panel", args: []string{"o", "edit-block", id2, "--version", "1", "--from", at1}, code: 2, err: "--from and --to go with --panel-file\n"},
		{name: "edit-block refuses both text sources", args: []string{"o", "edit-block", id2, "--version", "1", "--text", "a", "--text-file", "b"}, code: 2, err: "--text and --text-file cannot be used together\n"},
		{name: "edit-block refuses a bad id", args: []string{"o", "edit-block", "x"}, code: 2, err: "\"x\" is not a valid id\n"},
		{name: "remove-block removes it", args: []string{"o", "remove-block", id2, "--version", "3"}, calls: []call{{req: "DELETE blocks/" + id2 + "?version=3", status: 204}}, out: "Removed block " + id2 + "\n"},
		{name: "remove-block --json prints the body", args: []string{"o", "remove-block", id2, "--version", "3", "--json"}, calls: []call{{req: "DELETE blocks/" + id2 + "?version=3", status: 204}}, out: "\n"},
		{name: "remove-block needs a version", args: []string{"o", "remove-block", id2}, code: 2, err: "--version <n> is required, the block's version from observebase o show\n"},
		{name: "remove-block reports a conflict", args: []string{"o", "remove-block", id2, "--version", "3"}, calls: []call{{req: "DELETE blocks/" + id2 + "?version=3", status: 409, reply: `{"error":"changed","code":"version_conflict"}`}}, code: 1, err: "changed (version_conflict)\n"},
		{name: "remove-block refuses a bad id", args: []string{"o", "remove-block", "x"}, code: 2, err: "\"x\" is not a valid id\n"},
		{name: "remove-block needs a key", bare: true, args: []string{"--server", "{server}", "o", "remove-block", id2, "--version", "1"}, code: 1, err: msgSignIn + "\n"},
		{
			name:  "arrange sends the order, widths and heights",
			args:  []string{"o", "arrange", id1, id2, id3 + ":half", id4 + "::auto", id2 + ":full:300"},
			calls: []call{{req: "PUT observations/" + id1 + "/layout", body: `{"blocks":[{"id":"` + id2 + `"},{"id":"` + id3 + `","width":"half"},{"id":"` + id4 + `","height":null},{"id":"` + id2 + `","width":"full","height":300}]}`, reply: `{"blocks":[]}`}},
			out:   "Arranged 4 blocks\n",
		},
		{name: "arrange refuses too many parts", args: []string{"o", "arrange", id1, id2 + ":a:b:c"}, code: 2, err: "\"" + id2 + ":a:b:c\" is not <block-id>[:<width>[:<height>]]\n"},
		{name: "arrange refuses a bad height", args: []string{"o", "arrange", id1, id2 + ":half:tall"}, code: 2, err: "the height in \"" + id2 + ":half:tall\" is a number of pixels or auto\n"},
		{name: "arrange refuses a bad block id", args: []string{"o", "arrange", id1, "b"}, code: 2, err: "\"b\" is not a valid id\n"},
		{name: "arrange needs a block", args: []string{"o", "arrange", id1}, code: 2, err: "observebase o arrange takes an observation id and the block ids in the order you want them\n"},
		{name: "edit renames and sets the range", args: []string{"o", "edit", id1, "--title", "New", "--from", at1, "--to", at1}, calls: []call{{req: "PATCH observations/" + id1, body: `{"title":"New","from":"` + at1 + `","to":"` + at1 + `"}`, reply: obs(`,"chat_rename":"renamed"`)}}, out: "Updated Disk, and renamed the chat it was made from\n"},
		{name: "edit clears the range", args: []string{"o", "edit", id1, "--clear-range"}, calls: []call{{req: "PATCH observations/" + id1, body: `{"from":null,"to":null}`, reply: obs(`,"chat_rename":"kept"`)}}, out: "Updated Disk; the chat it was made from keeps its title because only the user who started it may rename it\n"},
		{name: "edit refuses half a range", args: []string{"o", "edit", id1, "--to", at1}, code: 2, err: "--from and --to are given together\n"},
		{name: "edit refuses a range with --clear-range", args: []string{"o", "edit", id1, "--from", at1, "--to", at1, "--clear-range"}, code: 2, err: "--clear-range cannot be used with --from and --to\n"},
		{name: "edit needs a change", args: []string{"o", "edit", id1}, code: 2, err: "give --title, --from with --to, or --clear-range\n"},
		{name: "move moves it", args: []string{"o", "move", id1, "--folder", id2}, calls: []call{{req: "POST observations/" + id1 + "/move", body: `{"folder_id":"` + id2 + `"}`, reply: obs("")}}, out: "Moved Disk to folder " + id2 + "\n"},
		{name: "move needs a folder", args: []string{"o", "move", id1}, code: 2, err: "--folder <folder-id> is required\n"},
		{name: "move refuses a bad folder", args: []string{"o", "move", id1, "--folder", "f"}, code: 2, err: "\"f\" is not a valid id\n"},
		{name: "reopen reopens it", args: []string{"o", "reopen", id1}, calls: []call{{req: "POST observations/" + id1 + "/reopen", reply: obs("")}}, out: "Reopened Disk\n"},
		{
			name:  "rcas lists the revisions",
			args:  []string{"o", "rcas", id1},
			calls: []call{{req: "GET observations/" + id1 + "/rcas", reply: `{"rcas":[{"revision":2,"title":"Disk","observation_state":"resolved","created_by":{"label":"Ada"},"created_at":"` + at1 + `"}]}`}},
			out:   tab("REVISION\tTITLE\tSTATE\tPUBLISHED BY\tPUBLISHED", "2\tDisk\tresolved\tAda\t2026-01-02T03:04Z"),
		},
		{
			name:  "rcas prints one revision",
			args:  []string{"o", "rcas", id1, "2"},
			calls: []call{{req: "GET observations/" + id1 + "/rcas/2", reply: `{"rca":{"revision":2,"title":"Disk","summary":"full","blocks":[{"kind":"text","markdown":"a\nb"},{"kind":"snapshot","snapshot_id":"` + id3 + `"}]}}`}},
			out:   "Disk (revision 2)\nfull\n\na\nb\n\nsnapshot " + id3 + "\n",
		},
		{name: "rcas refuses a bad revision", args: []string{"o", "rcas", id1, "0"}, code: 2, err: "\"0\" is not a revision; a revision is a positive number\n"},
		{name: "rcas reports an unreadable list", args: []string{"o", "rcas", id1}, calls: []call{{req: "GET observations/" + id1 + "/rcas", reply: `[]`, loose: true}}, code: 1, err: unreadableJSON},
		{name: "rcas reports an unreadable revision", args: []string{"o", "rcas", id1, "1"}, calls: []call{{req: "GET observations/" + id1 + "/rcas/1", reply: `[]`, loose: true}}, code: 1, err: unreadableJSON},
		{
			name:  "timeline lists what happened",
			args:  []string{"o", "timeline", id1},
			calls: []call{{req: "GET observations/" + id1 + "/timeline?limit=50", reply: `{"entries":[{"kind":"verdict","at":"` + at1 + `","text":"Errors go up","outcome":"act_now","actor":{"label":"Ada"}},{"kind":"alert_opened","at":"` + at1 + `","text":"HighErrorRate","outcome":null,"actor":null}],"next_cursor":null}`}},
			out:   tab("TIME\tWHAT\tOUTCOME\tBY\tTEXT", "2026-01-02T03:04Z\tverdict\tact_now\tAda\tErrors go up", "2026-01-02T03:04Z\talert opened\t-\t-\tHighErrorRate"),
		},
		{name: "withdraw needs --yes", args: []string{"o", "withdraw", id1, "2"}, code: 2, err: "withdrawing revision 2 moves it to the trash for everyone; rerun with --yes\n"},
		{name: "withdraw refuses a bad revision", args: []string{"o", "withdraw", id1, "x"}, code: 2, err: "\"x\" is not a revision; a revision is a positive number\n"},
		{name: "withdraw deletes the revision", args: []string{"o", "withdraw", id1, "2", "--yes"}, calls: []call{{req: "DELETE observations/" + id1 + "/rcas/2", status: 204}}, out: "Withdrew revision 2 of " + id1 + "\n"},
		{name: "pin pins it", args: []string{"o", "pin", id1, "--dashboard", id2}, calls: []call{{req: "POST observations/" + id1 + "/pin", body: `{"dashboard_id":"` + id2 + `"}`, status: 201, reply: `{"dashboard_id":"` + id2 + `","annotation_id":"` + id3 + `"}`}}, out: "Pinned to dashboard " + id2 + " as annotation " + id3 + "\n"},
		{name: "pin refuses a bad dashboard", args: []string{"o", "pin", id1, "--dashboard", "d"}, code: 2, err: "\"d\" is not a valid id\n"},
		{name: "dashboard makes one from the observation", args: []string{"o", "dashboard", id1, "--new"}, calls: []call{{req: "POST observations/" + id1 + "/dashboard", body: `{"new":true}`, status: 201, reply: `{"dashboard":{"id":"` + id2 + `","title":"Disk"},"version":{"version":1}}`}}, out: "Dashboard " + id2 + ": Disk\n"},
		{name: "dashboard makes one from a block", args: []string{"o", "dashboard", id1, "--block", id3}, calls: []call{{req: "POST blocks/" + id3 + "/dashboard", body: `{"new":false}`, reply: `{"dashboard":{"id":"` + id2 + `","title":"Disk"},"version":{"version":1}}`}}, out: "Dashboard " + id2 + ": Disk\n"},
		{name: "dashboard refuses a bad block", args: []string{"o", "dashboard", id1, "--block", "b"}, code: 2, err: "\"b\" is not a valid id\n"},
	})
	var badIDs []cliCase
	for _, args := range [][]string{{"o", "resolve", "x"}, {"o", "delete", "x"}, {"o", "keep", "x"}, {"o", "discard", "x"}, {"o", "publish", "x"}, {"o", "edit", "x"}, {"o", "move", "x"}, {"o", "reopen", "x"}, {"o", "rcas", "x"}, {"o", "timeline", "x"}, {"o", "withdraw", "x", "1"}, {"o", "pin", "x"}, {"o", "dashboard", "x"}, {"o", "arrange", "x", id1}} {
		badIDs = append(badIDs, cliCase{name: strings.Join(args, " ") + " refuses a bad id", args: args, code: 2, err: "\"x\" is not a valid id\n"})
	}
	runCases(t, badIDs)
	var unreadable []cliCase
	for _, c := range []struct{ args []string }{
		{[]string{"o", "resolve", id1, "--summary", "s"}}, {[]string{"o", "add", id1, "--text", "a"}}, {[]string{"o", "keep", id2, "--version", "1"}}, {[]string{"o", "publish", id1}},
		{[]string{"o", "edit-block", id2, "--version", "1", "--text", "a"}}, {[]string{"o", "edit", id1, "--title", "t"}}, {[]string{"o", "move", id1, "--folder", id2}}, {[]string{"o", "reopen", id1}},
		{[]string{"o", "pin", id1}}, {[]string{"o", "dashboard", id1}}, {[]string{"dashboards", "move", id1, "--folder", id2}}, {[]string{"dashboards", "duplicate", id1, "--title", "t"}},
		{[]string{"dashboards", "restore", id1, "--version", "1", "--parent", "1"}}, {[]string{"dashboards", "panels", id1, "--summary", "s", "--remove", "p", "--parent", "1"}}, {[]string{"folders", "create", "t"}}, {[]string{"folders", "rename", id1, "t"}},
	} {
		unreadable = append(unreadable, cliCase{name: strings.Join(c.args, " ") + " reports an unreadable reply", args: c.args, calls: []call{{req: "*", reply: `[]`, loose: true}}, code: 1, err: unreadableJSON})
	}
	runCases(t, unreadable)
}
