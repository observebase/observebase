package cli

import "testing"

func TestAgentsAddAnA2AAgent(t *testing.T) {
	t.Parallel()
	added := `{"id":"` + id1 + `","name":"Triage","cost_cap_usd":1,"monthly_cap_usd":50,"protocol":"a2a","a2a":{"binding":"JSONRPC","endpoint_url":"https://triage.example.com/a2a","secret_set":true}}`
	runCases(t, []cliCase{
		{
			name:  "add sends the card and reads the secret from standard input",
			args:  []string{"agents", "add", "--a2a", "https://triage.example.com", "--auth", "bearer", "--secret-stdin", "--role", "editor", "--write-mode", "direct", "--allow-private", "--datasource", "loki", "--tell-user-group", id2},
			stdin: "tok-1\n",
			calls: []call{{req: "POST custom-agents", body: `{"protocol":"a2a","card_url":"https://triage.example.com","auth_kind":"bearer","secret":"tok-1","role":"editor","write_mode":"direct","allow_private":true,"datasource_uids":["loki"],"tell_team_ids":["` + id2 + `"]}`, status: 201, reply: added}},
			out:   "Triage\nJSONRPC at https://triage.example.com/a2a\n",
			err:   "Added A2A agent " + id1 + "\n",
		},
		{
			name:  "add with only a card takes the card's name",
			args:  []string{"agents", "add", "--a2a", "https://triage.example.com"},
			calls: []call{{req: "POST custom-agents", body: `{"protocol":"a2a","card_url":"https://triage.example.com"}`, status: 201, reply: added}},
			out:   "Triage\nJSONRPC at https://triage.example.com/a2a\n",
			err:   "Added A2A agent " + id1 + "\n",
		},
		{name: "add needs a card", args: []string{"agents", "add"}, code: 2, err: "--a2a <card url> is required\n"},
		{name: "add needs the secret with an auth kind", args: []string{"agents", "add", "--a2a", "https://t", "--auth", "bearer"}, code: 2, err: "--auth and --secret-stdin go together\n"},
		{name: "add refuses an empty secret", args: []string{"agents", "add", "--a2a", "https://t", "--auth", "bearer", "--secret-stdin"}, stdin: "\n", code: 2, err: "the credential in standard input is empty\n"},
		{
			name:  "add reports a refused card",
			args:  []string{"agents", "add", "--a2a", "https://t"},
			calls: []call{{req: "POST custom-agents", body: `{"protocol":"a2a","card_url":"https://t"}`, status: 422, reply: `{"error":"the agent card could not be fetched","code":"a2a_card_unreachable"}`}},
			code:  1,
			err:   "the agent card could not be fetched (a2a_card_unreachable)\n",
		},
	})
}
