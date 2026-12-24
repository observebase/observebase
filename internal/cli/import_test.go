package cli

import (
	"strings"
	"testing"
)

func TestImport(t *testing.T) {
	t.Parallel()
	grafana := `{"title":"G"}`
	report := `{"counts":{"total":3,"imported":1,"partial":1,"placeholder":1,"unverified":0},"panels":[{"title":"A","source_type":"graph","status":"imported","reasons":[]},{"title":"B","source_type":"table","status":"partial","reasons":["` + strings.Repeat("r", 125) + `"]},{"title":"","source_type":"","status":"placeholder","reasons":[]}]}`
	attention := tab("STATUS\tPANEL\tTYPE\tREASON", "partial\tB\ttable\t"+strings.Repeat("r", 120)+"...", "placeholder\t-\t-\t-")
	imported := `{"dashboard":{"id":"` + id1 + `","title":"Checkout","folder":{"title":"Shop"}},"import":{"title":"G","report":` + report + `},"folder_note":"not in Ops","warning":"managed by file"}`
	runCases(t, []cliCase{
		{
			name:  "import saves a file and reports what needs attention",
			args:  []string{"import", "{dir}/g.json", "--map", "prometheus=prom", "--map", "a=b=c", "--folder", "Ops"},
			files: map[string]string{"g.json": grafana},
			calls: []call{{req: "POST imports", body: `{"json":"{\"title\":\"G\"}","mapping":{"prometheus":"prom","a=b":"c"},"folder":"Ops","refuse_existing":true}`, status: 201, reply: imported}},
			out:   "{server}/d/" + id1 + "/checkout\n",
			err:   "Imported \"G\": 3 panels, 1 imported, 1 partial, 1 placeholders, 0 unverified\nFolder: Shop\nnot in Ops\nmanaged by file\n" + attention,
		},
		{
			name:  "import --update reads standard input",
			args:  []string{"import", "-", "--update", id1},
			stdin: grafana,
			calls: []call{{req: "POST imports", body: `{"json":"{\"title\":\"G\"}","update_dashboard":"` + id1 + `","refuse_existing":true}`, reply: `{"dashboard":{"id":"` + id1 + `","title":"Checkout","folder":{"title":"Shop"}},"version":{"version":2},"import":{"title":"G","report":{"counts":{"total":1,"imported":1},"panels":[]}},"folder_note":null}`}},
			out:   "{server}/d/" + id1 + "/checkout\n",
			err:   "Updated \"G\": 1 panels, 1 imported, 0 partial, 0 placeholders, 0 unverified\nFolder: Shop\n",
		},
		{
			name:  "import --as-new --json prints the body",
			args:  []string{"import", "-", "--as-new", "--json"},
			stdin: grafana,
			calls: []call{{req: "POST imports", body: `{"json":"{\"title\":\"G\"}"}`, status: 201, reply: imported}},
			out:   "{reply:0}\n",
		},
		{
			name:  "import --preview prints the report",
			args:  []string{"import", "-", "--preview", "--folder", "ignored"},
			stdin: grafana,
			calls: []call{{req: "POST imports/preview", body: `{"json":"{\"title\":\"G\"}"}`, reply: `{"summary":{"format":"export","title":"G","schema_version":39,"panels":3,"rows":1,"variables":2},"datasources":[{"key":"prometheus","type":"prometheus","panels":2,"match":"prom","matched_by":"alias","candidates":["prom"]},{"key":"loki","panels":1,"candidates":[]}],"ready":true,"report":` + report + `,"existing":{"dashboard_id":"` + id2 + `","title":"Old","version":4,"can_update":true}}`}},
			out: tab("Title\tG", "Format\texport", "Schema version\t39", "Panels\t3", "Rows\t1", "Variables\t2", "Ready\tyes") +
				"\nAlready imported as \"Old\" (dashboard " + id2 + ", version 4). Run it again with --update " + id2 + " to save it as version 5, or with --as-new to make another dashboard.\n\n" +
				tab("GRAFANA\tTYPE\tPANELS\tMATCH\tBY", "prometheus\tprometheus\t2\tprom\talias", "loki\t-\t1\t-\t-") +
				"3 panels, 1 imported, 1 partial, 1 placeholders, 0 unverified\n\n" + attention,
		},
		{
			name:  "import --preview without problems prints no attention table",
			args:  []string{"import", "-", "--preview"},
			stdin: grafana,
			calls: []call{{req: "POST imports/preview", body: `{"json":"{\"title\":\"G\"}"}`, reply: `{"summary":{"format":"export","title":"","schema_version":1},"datasources":[],"ready":false,"report":{"counts":{},"panels":[]},"existing":null}`}},
			out:   tab("Title\t-", "Format\texport", "Schema version\t1", "Panels\t0", "Rows\t0", "Variables\t0", "Ready\tno") + "\nGRAFANA  TYPE  PANELS  MATCH  BY\n0 panels, 0 imported, 0 partial, 0 placeholders, 0 unverified\n",
		},
		{
			name:  "import lists unresolved datasources with their candidates",
			args:  []string{"import", "-"},
			stdin: grafana,
			calls: []call{{req: "POST imports", body: `{"json":"{\"title\":\"G\"}","refuse_existing":true}`, status: 422, reply: `{"error":"unresolved","code":"datasources_unresolved","datasources":[{"key":"prometheus","type":"prometheus","panels":2,"match":"prom","matched_by":"uid","candidates":[]},{"key":"loki","type":"loki","panels":1,"match":null,"matched_by":null,"candidates":["l1","l2"]},{"key":"x","type":null,"panels":0,"match":null,"matched_by":null,"candidates":[]}]}`}},
			code:  1,
			err: "unresolved (datasources_unresolved)\n" + strings.TrimSuffix(tab("GRAFANA\tTYPE\tPANELS\tMATCH\tBY", "prometheus\tprometheus\t2\tprom\tuid", "loki\tloki\t1\t-\t-", "x\t-\t0\t-\t-"), "\n") +
				"\nMap each one with --map '<grafana>=<uid>'; candidates: loki: l1, l2\nMap each one with --map '<grafana>=<uid>'; candidates: x: -\n",
		},
		{
			name:  "import names the existing dashboard it would update",
			args:  []string{"import", "-"},
			stdin: grafana,
			calls: []call{{req: "POST imports", body: `{"json":"{\"title\":\"G\"}","refuse_existing":true}`, status: 409, reply: `{"error":"already imported","code":"already_imported","existing":{"dashboard_id":"` + id2 + `","title":"Old","version":1,"can_update":false}}`}},
			code:  1,
			err:   "already imported (already_imported)\nYou cannot edit it; run it again with --as-new to make your own copy.\n",
		},
		{
			name:  "import passes on other errors",
			args:  []string{"import", "-"},
			stdin: grafana,
			calls: []call{{req: "POST imports", body: `{"json":"{\"title\":\"G\"}","refuse_existing":true}`, status: 409, reply: `{"error":"mismatch","code":"grafana_uid_mismatch"}`}},
			code:  1,
			err:   "mismatch (grafana_uid_mismatch)\n",
		},
		{
			name:  "import with an unreadable conflict body passes it on",
			args:  []string{"import", "-"},
			stdin: grafana,
			calls: []call{{req: "POST imports", body: `{"json":"{\"title\":\"G\"}","refuse_existing":true}`, status: 409, reply: `{"error":"x","code":"already_imported","existing":5}`, loose: true}},
			code:  1,
			err:   "x (already_imported)\n",
		},
		{name: "import needs a key", bare: true, args: []string{"--server", "{server}", "import", "-"}, stdin: grafana, code: 1, err: msgSignIn + "\n"},
		{name: "import refuses --update with --as-new", args: []string{"import", "-", "--update", id1, "--as-new"}, code: 2, err: "--update and --as-new cannot be used together\n"},
		{name: "import refuses a mapping without a uid", args: []string{"import", "-", "--map", "prom="}, code: 2, err: "--map wants <grafana datasource>=<our uid>, got \"prom=\"\n"},
		{name: "import refuses a mapping twice", args: []string{"import", "-", "--map", "a=b", "--map", "a=c"}, code: 2, err: "--map names \"a\" twice\n"},
		{name: "import refuses a missing file", args: []string{"import", "{dir}/none.json"}, code: 2, err: "read {dir}/none.json: open {dir}/none.json: no such file or directory\n"},
		{name: "import refuses a directory", args: []string{"import", "{dir}"}, code: 2, err: "read {dir}: read {dir}: is a directory\n"},
		{name: "import refuses empty input", args: []string{"import", "-"}, code: 1, err: "standard input is empty\n"},
		{name: "import refuses input over 8 MiB", args: []string{"import", "-"}, stdin: strings.Repeat("x", 8<<20+1), code: 1, err: "standard input is larger than 8 MiB, the import limit\n"},
		{name: "import needs one file", args: []string{"import"}, code: 2, err: "observebase import takes one file, or - for standard input\n"},
		{name: "import --preview reports an unreadable reply", args: []string{"import", "-", "--preview"}, stdin: grafana, calls: []call{{req: "POST imports/preview", body: `{"json":"{\"title\":\"G\"}"}`, reply: `{"summary":1}`, loose: true}}, code: 1, err: "the server sent a response the CLI cannot read; check that the CLI and the server versions match\n"},
		{name: "import reports an unreadable reply", args: []string{"import", "-"}, stdin: grafana, calls: []call{{req: "POST imports", body: `{"json":"{\"title\":\"G\"}","refuse_existing":true}`, reply: `{"dashboard":1}`, loose: true}}, code: 1, err: "the server sent a response the CLI cannot read; check that the CLI and the server versions match\n"},
	})
}
