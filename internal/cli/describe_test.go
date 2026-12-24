package cli

import "testing"

func TestDescribe(t *testing.T) {
	t.Parallel()
	card := `{"kind":"panel","id":"up","parent_id":"` + id1 + `","title":"Up","text":"Panel on dashboard Shop: timeseries.\nQuery: up","links":[{"kind":"dashboard","id":"` + id1 + `","parent_id":null}],"state":{"name":"saved","allowed_actions":[]}}`
	runCases(t, []cliCase{
		{
			name:  "describe prints a card",
			args:  []string{"describe", "panel", "up", "--dashboard", id1, "--budget", "500"},
			calls: []call{{req: "GET objects/panel/card?budget=500&dashboard_id=" + id1 + "&id=up", reply: card}},
			out:   "panel up in " + id1 + "  Up\nPanel on dashboard Shop: timeseries.\nQuery: up\nState: saved; you may: none\nLinks to dashboard " + id1 + "\n",
		},
		{
			name:  "describe prints the actions and a card left out",
			args:  []string{"describe", "block", "b", "--observation", id2},
			calls: []call{{req: "GET objects/block/card?id=b&observation_id=" + id2, reply: `{"kind":"block","id":"b","parent_id":"` + id2 + `","title":"","text":"Left out.","links":[],"state":{"name":"draft","allowed_actions":["keep","discard"]}}`}},
			out:   "block b in " + id2 + "  (no title)\nLeft out.\nState: draft; you may: keep, discard\n",
		},
		{name: "describe sends a service name with a slash and its datasource", args: []string{"describe", "service", "a/b c", "--datasource", "prom"}, calls: []call{{req: "GET objects/service/card?datasource_uid=prom&id=a%2Fb+c", reply: `{"kind":"service","id":"a/b c","parent_id":null,"title":"a/b c","text":"Service a/b c.","links":[],"state":{"name":"observed","allowed_actions":[]}}`}}, out: "service a/b c  a/b c\nService a/b c.\nState: observed; you may: none\n"},
		{name: "describe --json prints the body", args: []string{"--json", "describe", "panel", "up", "--dashboard", id1}, calls: []call{{req: "GET objects/panel/card?dashboard_id=" + id1 + "&id=up", reply: card}}, out: "{reply:0}\n"},
		{name: "describe needs a kind and an id", args: []string{"describe", "panel"}, code: 2, err: "observebase describe takes a kind and an id\n"},
		{name: "describe refuses a bad dashboard", args: []string{"describe", "panel", "up", "--dashboard", "d"}, code: 2, err: "\"d\" is not a valid id\n"},
		{name: "describe needs a key", bare: true, args: []string{"--server", "{server}", "describe", "dashboard", id1}, code: 1, err: msgSignIn + "\n"},
		{name: "describe reports a missing object", args: []string{"describe", "dashboard", id1}, calls: []call{{req: "GET objects/dashboard/card?id=" + id1, status: 404, reply: notFound}}, code: 1, err: "not found (not_found)\n"},
	})
}
