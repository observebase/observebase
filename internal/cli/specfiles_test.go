package cli

import "testing"

func TestExportAndApply(t *testing.T) {
	t.Parallel()
	folders := call{req: "GET folders", reply: `{"folders":[{"id":"` + id1 + `","title":"Pay/ments","level":"edit"},{"id":"` + id2 + `","title":"Dup","level":"edit"},{"id":"` + id3 + `","title":"dup","level":"edit"}]}`}
	spec := func(title string) string {
		return `{"dashboard":{"id":"` + id1 + `"},"version":{"spec":{"title":"` + title + `","panels":[]}}}`
	}
	runCases(t, []cliCase{
		{
			name: "export writes each dashboard and keeps applied names",
			args: []string{"dashboards", "export", "pay/MENTS", "--dir", "{dir}/out"},
			calls: []call{
				folders,
				{req: "GET dashboards?folder=" + id1 + "&limit=200", reply: `{"dashboards":[{"id":"` + id3 + `","title":"Checkout"},{"id":"` + id2 + `","title":"Checkout"}],"next_cursor":"n"}`},
				{req: "GET dashboards?cursor=n&folder=" + id1 + "&limit=200", reply: `{"dashboards":[{"id":"` + id4 + `","title":"!!!"},{"id":"` + id1 + `","title":"Old"}],"next_cursor":null}`},
				{req: "GET provision/applied?folder_id=" + id1, reply: `{"applied":[{"path":"Pay%2Fments/checkout.json","dashboard_id":"` + id1 + `"},{"path":"x/.json","dashboard_id":"` + id4 + `"}]}`},
				{req: "GET dashboards/" + id3, reply: spec("C3")},
				{req: "GET dashboards/" + id2, reply: spec("C2")},
				{req: "GET dashboards/" + id4, reply: spec("D")},
				{req: "GET dashboards/" + id1, reply: spec("Old")},
			},
			out: tab("FILE\tDASHBOARD\tTITLE", "Pay%2Fments/checkout-3.json\t"+id3+"\tCheckout", "Pay%2Fments/checkout-2.json\t"+id2+"\tCheckout", "Pay%2Fments/dashboard.json\t"+id4+"\t!!!", "Pay%2Fments/checkout.json\t"+id1+"\tOld"),
			want: map[string]string{
				"out/Pay%2Fments/checkout.json":   "{\n  \"panels\": [],\n  \"title\": \"Old\"\n}\n",
				"out/Pay%2Fments/checkout-2.json": "{\n  \"panels\": [],\n  \"title\": \"C2\"\n}\n",
				"out/Pay%2Fments/checkout-3.json": "{\n  \"panels\": [],\n  \"title\": \"C3\"\n}\n",
				"out/Pay%2Fments/dashboard.json":  "{\n  \"panels\": [],\n  \"title\": \"D\"\n}\n",
			},
		},
		{
			name:  "export --json lists the files by folder id",
			args:  []string{"dashboards", "export", id2, "--dir", "{dir}", "--json"},
			calls: []call{folders, {req: "GET dashboards?folder=" + id2 + "&limit=200", reply: `{"dashboards":[{"id":"` + id1 + `","title":"A"}]}`}, {req: "GET provision/applied?folder_id=" + id2, reply: `{"applied":[]}`}, {req: "GET dashboards/" + id1, reply: spec("A")}},
			out:   `[{"path":"Dup/a.json","dashboard_id":"` + id1 + `","title":"A"}]` + "\n",
		},
		{name: "export refuses an ambiguous title", args: []string{"dashboards", "export", "DUP"}, calls: []call{folders}, code: 2, err: "more than one folder is titled \"DUP\"; pass the folder id\n"},
		{name: "export refuses an unknown folder", args: []string{"dashboards", "export", "Nope"}, calls: []call{folders}, code: 2, err: "no folder you can see has the id or title \"Nope\"\n"},
		{
			name:  "export reports a directory it cannot create",
			args:  []string{"dashboards", "export", id2, "--dir", "{dir}/f"},
			files: map[string]string{"f": ""},
			calls: []call{folders, {req: "GET dashboards?folder=" + id2 + "&limit=200", reply: `{"dashboards":[]}`}, {req: "GET provision/applied?folder_id=" + id2, reply: `{"applied":[]}`}},
			code:  1,
			err:   "create the folder directory: mkdir {dir}/f: not a directory\n",
		},
		{
			name:  "export reports a file it cannot write",
			args:  []string{"dashboards", "export", id2, "--dir", "{dir}"},
			files: map[string]string{"Dup/a.json/x": ""},
			calls: []call{folders, {req: "GET dashboards?folder=" + id2 + "&limit=200", reply: `{"dashboards":[{"id":"` + id1 + `","title":"A"}]}`}, {req: "GET provision/applied?folder_id=" + id2, reply: `{"applied":[]}`}, {req: "GET dashboards/" + id1, reply: spec("A")}},
			code:  1,
			err:   "write {dir}/Dup/a.json: open {dir}/Dup/a.json: is a directory\n",
		},
		{
			name:  "export refuses a Spec it cannot read",
			args:  []string{"dashboards", "export", id2, "--dir", "{dir}"},
			calls: []call{folders, {req: "GET dashboards?folder=" + id2 + "&limit=200", reply: `{"dashboards":[{"id":"` + id1 + `","title":"A"}]}`}, {req: "GET provision/applied?folder_id=" + id2, reply: `{"applied":[]}`}, {req: "GET dashboards/" + id1, reply: `{"version":{}}`, loose: true}},
			code:  1,
			err:   "the server sent a Spec the CLI cannot read\n",
		},
		{
			name:  "export refuses a dashboard id that is not an id",
			args:  []string{"dashboards", "export", id2, "--dir", "{dir}"},
			calls: []call{folders, {req: "GET dashboards?folder=" + id2 + "&limit=200", reply: `{"dashboards":[{"id":"../x","title":"A"}]}`, loose: true}, {req: "GET provision/applied?folder_id=" + id2, reply: `{"applied":[]}`}},
			code:  2,
			err:   "\"../x\" is not a valid id\n",
		},
		{name: "export reports a failing dashboard read", args: []string{"dashboards", "export", id2, "--dir", "{dir}"}, calls: []call{folders, {req: "GET dashboards?folder=" + id2 + "&limit=200", reply: `{"dashboards":[{"id":"` + id1 + `","title":"A"}]}`}, {req: "GET provision/applied?folder_id=" + id2, reply: `{"applied":[]}`}, {req: "GET dashboards/" + id1, status: 404, reply: notFound}}, code: 1, err: "not found (not_found)\n"},
		{name: "export reports a failing binding read", args: []string{"dashboards", "export", id2}, calls: []call{folders, {req: "GET dashboards?folder=" + id2 + "&limit=200", reply: `{"dashboards":[]}`}, {req: "GET provision/applied?folder_id=" + id2, status: 403, reply: `{"error":"no","code":"forbidden_role"}`}}, code: 1, err: "no (forbidden_role)\n"},
		{name: "export reports a failing list", args: []string{"dashboards", "export", id2}, calls: []call{folders, {req: "GET dashboards?folder=" + id2 + "&limit=200", status: 400, reply: `{"error":"bad","code":"invalid_request"}`}}, code: 1, err: "bad (invalid_request)\n"},
		{name: "export reports failing folders", args: []string{"dashboards", "export", id2}, calls: []call{{req: "GET folders", status: 401, reply: `{"error":"no","code":"unauthorized"}`}}, code: 1, err: msgSignIn + "\n"},
		{name: "apply needs --dir", args: []string{"dashboards", "apply"}, code: 2, err: "--dir is required: name the directory of ObserveSpec files to apply\n"},
		{name: "apply takes no file argument", args: []string{"dashboards", "apply", "a.json"}, code: 2, err: "apply takes a directory, not a file: observebase dashboards apply --dir <directory>\n"},
		{name: "apply refuses a missing directory", args: []string{"dashboards", "apply", "--dir", "{dir}/none"}, code: 2, err: "cannot read {dir}/none: lstat {dir}/none: no such file or directory\n"},
		{name: "apply warns about an empty directory", args: []string{"dashboards", "apply", "--dir", "{dir}"}, out: tab("FILE\tOUTCOME\tDASHBOARD\tVERSION\tMESSAGE"), err: "No .json file found under {dir}, so nothing was applied; observebase dashboards export writes the files this reads.\n"},
		{
			name:  "apply sends each file and reports failures",
			args:  []string{"dashboards", "apply", "--dir", "{dir}/d"},
			files: map[string]string{"d/a.json": `{"title":"A"}`, "d/b.json": `{nope`, "d/Shop/c.json": `{"title":"C"}`, "d/.git/x.json": `{}`, "d/notes.txt": "x"},
			calls: []call{
				{req: "POST provision/apply", body: `{"path":"Shop/c.json","spec":{"title":"C"}}`, status: 422, reply: `{"error":"bad spec","code":"invalid_spec"}`, loose: true},
				{req: "POST provision/apply", body: `{"path":"a.json","spec":{"title":"A"}}`, reply: `{"path":"a.json","outcome":"created","dashboard_id":"` + id1 + `","version":1}`},
			},
			out:  tab("FILE\tOUTCOME\tDASHBOARD\tVERSION\tMESSAGE", "Shop/c.json\tfailed\t\t\tbad spec (invalid_spec)", "a.json\tcreated\t"+id1+"\t1\t", "b.json\tfailed\t\t\tthe file is not JSON (invalid_json)"),
			code: 1,
			err:  "2 of 3 files failed\n",
		},
		{
			name:  "apply --json prints the results",
			args:  []string{"dashboards", "apply", "--dir", "{dir}/d", "--json"},
			files: map[string]string{"d/a.json": `{"title":"A"}`},
			calls: []call{{req: "POST provision/apply", body: `{"path":"a.json","spec":{"title":"A"}}`, reply: `{"path":"a.json","outcome":"unchanged","dashboard_id":"` + id1 + `","version":2}`}},
			out:   `[{"path":"a.json","outcome":"unchanged","dashboard_id":"` + id1 + `","version":2}]` + "\n",
		},
		{name: "apply stops on a server error", args: []string{"dashboards", "apply", "--dir", "{dir}/d"}, files: map[string]string{"d/a.json": `{}`}, calls: []call{{req: "POST provision/apply", body: `{"path":"a.json","spec":{}}`, status: 500, reply: `{"error":"down","code":"internal"}`}}, code: 1, err: "down (internal)\n"},
		{name: "apply stops on an unreadable reply", args: []string{"dashboards", "apply", "--dir", "{dir}/d"}, files: map[string]string{"d/a.json": `{}`}, calls: []call{{req: "POST provision/apply", body: `{"path":"a.json","spec":{}}`, reply: `[`, loose: true}}, code: 1, err: "the address answered with something that is not JSON, so it is probably not an Observebase server: check --server or OBSERVEBASE_SERVER, which is the address you open in the browser, with no extra path\n"},
		{name: "apply reports a file it cannot read", args: []string{"dashboards", "apply", "--dir", "{dir}/d"}, files: map[string]string{"d/a.json/x": ""}, out: tab("FILE\tOUTCOME\tDASHBOARD\tVERSION\tMESSAGE"), err: "No .json file found under {dir}/d, so nothing was applied; observebase dashboards export writes the files this reads.\n"},
		{name: "apply needs a key", bare: true, args: []string{"dashboards", "apply", "--dir", "{dir}", "--server", "{server}"}, err: "No .json file found under {dir}, so nothing was applied; observebase dashboards export writes the files this reads.\n" + msgSignIn + "\n", code: 1},
	})
}
