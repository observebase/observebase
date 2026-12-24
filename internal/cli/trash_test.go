package cli

import "testing"

func TestTrash(t *testing.T) {
	t.Parallel()
	item := func(kind, fields string) string {
		return `{"kind":"` + kind + `","id":"` + id1 + `","title":"Shop","folder":{"id":"` + id2 + `","title":"Ops","general":false,"personal":false},"deleted_at":"` + at1 + `","deleted_by":{"label":"Ed"},"purge_at":"` + at1 + `"` + fields + `}`
	}
	runCases(t, []cliCase{
		{
			name:  "list prints the trash",
			args:  []string{"trash", "list", "--kind", "rca", "--limit", "2"},
			calls: []call{{req: "GET trash?kind=rca&limit=2", reply: `{"items":[` + item("rca", `,"observation_id":"`+id2+`","revision":3`) + `,` + item("dashboard", `,"observation_id":null,"revision":null`) + `],"next_cursor":"n","total_count":3}`}},
			out: tab("KIND\tID\tTITLE\tFOLDER\tDELETED BY\tDELETED\tGONE FOR GOOD",
				"rca\t"+id1+"\tShop (observation "+id2+", revision 3)\tOps\tEd\t2026-01-02T03:04Z\t2026-01-02T03:04Z",
				"dashboard\t"+id1+"\tShop\tOps\tEd\t2026-01-02T03:04Z\t2026-01-02T03:04Z"),
			err: "Page 1 of 2 (3 total). Next: --page 2.\n",
		},
		{name: "list refuses an unknown kind", args: []string{"trash", "list", "--kind", "folder"}, code: 2, err: "the kind must be dashboard, observation or rca, not \"folder\"\n"},
		{name: "list refuses a bad limit", args: []string{"trash", "list", "--limit", "101"}, code: 2, err: "--limit must be 1 to 100\n"},
		{name: "list needs a key", bare: true, args: []string{"--server", "{server}", "trash", "list"}, code: 1, err: msgSignIn + "\n"},
		{name: "list reports a failing read", args: []string{"trash", "list"}, calls: []call{{req: "GET trash?limit=50", status: 500, reply: `{"error":"internal error","code":"internal"}`}}, code: 1, err: "internal error (internal)\n"},
		{name: "restore brings a dashboard back", args: []string{"trash", "restore", "dashboard", id1}, calls: []call{{req: "POST dashboards/" + id1 + "/restore", body: `{}`, reply: `{}`}}, out: "Restored dashboard " + id1 + "\n"},
		{name: "restore brings an observation back as JSON", args: []string{"--json", "trash", "restore", "observation", id1}, calls: []call{{req: "POST observations/" + id1 + "/restore", body: `{}`, reply: `{"observation":{}}`}}, out: "{reply:0}\n"},
		{name: "restore brings a revision back", args: []string{"trash", "restore", "rca", id1, "2"}, calls: []call{{req: "POST observations/" + id1 + "/rcas/2/restore", body: `{}`, reply: `{}`}}, out: "Restored rca " + id1 + "\n"},
		{name: "restore needs a revision for an rca", args: []string{"trash", "restore", "rca", id1}, code: 2, err: "restore takes dashboard|observation <id>, or rca <observation-id> <revision>\n"},
		{name: "restore takes no revision for a dashboard", args: []string{"trash", "restore", "dashboard", id1, "2"}, code: 2, err: "restore takes dashboard|observation <id>, or rca <observation-id> <revision>\n"},
		{name: "restore refuses a bad revision", args: []string{"trash", "restore", "rca", id1, "0"}, code: 2, err: "the revision must be a positive whole number, not \"0\"\n"},
		{name: "restore refuses an unknown kind", args: []string{"trash", "restore", "folder", id1}, code: 2, err: "the kind must be dashboard, observation or rca, not \"folder\"\n"},
		{name: "restore refuses a bad id", args: []string{"trash", "restore", "dashboard", "x"}, code: 2, err: "\"x\" is not a valid id\n"},
		{name: "restore needs a key", bare: true, args: []string{"--server", "{server}", "trash", "restore", "dashboard", id1}, code: 1, err: msgSignIn + "\n"},
		{name: "restore reports a refusal", args: []string{"trash", "restore", "dashboard", id1}, calls: []call{{req: "POST dashboards/" + id1 + "/restore", body: `{}`, status: 404, reply: notFound}}, code: 1, err: "not found (not_found)\n"},
		{name: "delete deletes an item for good", args: []string{"trash", "delete", "rca", id1}, calls: []call{{req: "DELETE trash/rca/" + id1, status: 204}}, out: "Deleted rca " + id1 + " for good\n"},
		{name: "delete --json prints nothing", args: []string{"--json", "trash", "delete", "dashboard", id1}, calls: []call{{req: "DELETE trash/dashboard/" + id1, status: 204}}},
		{name: "delete refuses an unknown kind", args: []string{"trash", "delete", "folder", id1}, code: 2, err: "the kind must be dashboard, observation or rca, not \"folder\"\n"},
		{name: "delete refuses a bad id", args: []string{"trash", "delete", "observation", "x"}, code: 2, err: "\"x\" is not a valid id\n"},
		{name: "delete needs a key", bare: true, args: []string{"--server", "{server}", "trash", "delete", "dashboard", id1}, code: 1, err: msgSignIn + "\n"},
		{name: "delete reports a refusal", args: []string{"trash", "delete", "dashboard", id1}, calls: []call{{req: "DELETE trash/dashboard/" + id1, status: 403, reply: `{"error":"no","code":"forbidden_role"}`}}, code: 1, err: "no (forbidden_role)\n"},
	})
}
