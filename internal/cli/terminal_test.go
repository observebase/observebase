package cli

import "testing"

func TestATerminalShowsProgressInPlace(t *testing.T) {
	t.Parallel()
	queued := request(`,"state":"queued"`)
	getRun := "GET runs/" + id1
	steps := `"steps":[{"at":"` + at1 + `","attempt":1,"phase":"query","message":"reading"}]`
	panels := `{"panels":[{"id":"p1","type":"stat","title":"Errors"},{"id":"p2","type":"timeseries"}]}`
	savedDash := `{"dashboard":{"id":"` + id2 + `","title":"Checkout"},"version":{"version":1,"spec":` + panels + `}}`
	runCases(t, []cliCase{
		{
			name:     "a new dashboard on a narrow terminal",
			terminal: true,
			columns:  10,
			args:     []string{"a b"},
			calls: []call{
				{req: "POST runs", body: `{"prompt":"a b"}`, status: 202, reply: queued},
				{req: getRun, reply: request(`,"state":"succeeded","dashboard_id":"` + id2 + `","result_version":1,` + steps)},
				{req: "GET dashboards/" + id2, reply: savedDash},
			},
			out: clearLine + "query  r…" + clearLine + "Panel 1: Errors (stat)\nPanel 2: p2 (timeseries)\nSaved version 1  {server}/d/" + id2 + "/checkout\n",
		},
		{
			name:     "a build in progress",
			terminal: true,
			args:     []string{"a b"},
			calls: []call{
				{req: "POST runs", body: `{"prompt":"a b"}`, status: 202, reply: queued},
				{req: getRun, reply: request(`,"state":"running","build":{"saves":1,"panels":1,"planned_panels":2},` + steps)},
				{req: "GET runs/" + id1 + "/build", reply: `{"build":{"dashboard_id":null,"base_version":null,"planned_panels":2,"spec":{"panels":[{"id":"p1","type":"stat","title":"Errors"}]}}}`},
				{req: getRun, reply: request(`,"state":"succeeded","dashboard_id":"` + id2 + `","result_version":1,"build":{"saves":1},"steps":[]`)},
				{req: "GET dashboards/" + id2, reply: savedDash},
			},
			out: clearLine + "query  reading" + clearLine + "Panel 1 of 2: Errors (stat)\n" + clearLine + "query  reading" + clearLine + "Panel 2 of 2: p2 (timeseries)\nSaved version 1  {server}/d/" + id2 + "/checkout\n",
		},
		{
			name:     "a Grafana import",
			terminal: true,
			args:     []string{"grafana", "import", id1, "--all"},
			calls: []call{
				{req: "POST grafana/" + id1 + "/imports", body: `{"folders":"all"}`, status: 202, reply: grafanaSync("running")},
				{req: "GET grafana/" + id1 + "/imports/" + id2, reply: grafanaSync("running")},
				{req: "GET grafana/" + id1 + "/imports/" + id2, reply: grafanaSync("finished")},
			},
			out: clearLine + "Imported 3 of 5" + clearLine + "3 done, 1 skipped, 0 failed of 5\n",
		},
		{
			name:     "a revise kept as a draft",
			terminal: true,
			args:     []string{"a b"},
			calls: []call{
				{req: "POST runs", body: `{"prompt":"a b"}`, status: 202, reply: queued},
				{req: getRun, reply: request(`,"state":"succeeded","result_kind":"draft","dashboard_id":"` + id2 + `"`)},
				{req: "GET dashboards/" + id2, reply: savedDash},
				{req: "GET runs/" + id1 + "/build", status: 404, reply: notFound},
			},
			out: "Kept as your unsaved draft; nothing changes until you save it on the dashboard  {server}/d/" + id2 + "/checkout\n",
		},
		{
			name:     "a proposal",
			terminal: true,
			args:     []string{"a b"},
			calls: []call{
				{req: "POST runs", body: `{"prompt":"a b"}`, status: 202, reply: queued},
				{req: getRun, reply: request(`,"state":"succeeded","kind":"build","dashboard_id":"` + id2 + `","proposal_id":"` + id3 + `"`)},
				{req: "GET proposals/" + id3, reply: `{"id":"` + id3 + `","dashboard_id":"` + id2 + `","title":"Faster","state":"open","revision":2}`},
			},
			out: "Proposal ready; nothing changes until it is merged\n{server}/proposals/" + id3 + "\n",
			err: "Panels: 0 added, 0 changed, 0 removed, 0 moved\nMerge it with: observebase proposals merge " + id3 + " --revision 2\nOr discard it with: observebase proposals discard " + id3 + "\n",
		},
	})
}

func TestATerminalPaintsUnlessNoColorIsSet(t *testing.T) {
	t.Setenv("NO_COLOR", "")
	runCLI(t, cliCase{
		terminal: true,
		args:     []string{"a b"},
		calls: []call{
			{req: "POST runs", body: `{"prompt":"a b"}`, status: 202, reply: request(`,"state":"queued"`)},
			{req: "GET runs/" + id1, reply: request(`,"state":"succeeded","kind":"build","dashboard_id":"` + id2 + `","proposal_id":"` + id3 + `"`)},
			{req: "GET proposals/" + id3, reply: `{"id":"` + id3 + `","dashboard_id":"` + id2 + `","title":"Faster","state":"open","revision":2}`},
		},
		out: "\x1b[32mProposal ready; nothing changes until it is merged\x1b[0m\n{server}/proposals/" + id3 + "\n",
		err: "Panels: 0 added, 0 changed, 0 removed, 0 moved\nMerge it with: observebase proposals merge " + id3 + " --revision 2\nOr discard it with: observebase proposals discard " + id3 + "\n",
	})
}

func TestServerTextIsShownWithoutControlOrHiddenCharacters(t *testing.T) {
	t.Parallel()
	cases := map[string]string{
		"a\x1b[2Jb":       "a [2Jb",
		"left\u202eright": "left right",
		"tab\there":       "tab here",
		"plain":           "plain",
	}
	for in, want := range cases {
		if got := text(in); got != want {
			t.Errorf("text(%q) = %q, want %q", in, got, want)
		}
	}
	if got := when("yesterday\x07"); got != "yesterday " {
		t.Errorf("when = %q", got)
	}
	if got := when("2026-01-02T05:04:05+02:00"); got != "2026-01-02T03:04Z" {
		t.Errorf("when = %q", got)
	}
}

func grafanaSync(state string) string {
	return `{"id":"` + id2 + `","connection_id":"` + id1 + `","status":"` + state + `","state":"` + state + `","total":5,"done":3,"failed":0,"skipped":1,"error":null,"results":[]}`
}
