package cli

import "testing"

func TestModels(t *testing.T) {
	t.Parallel()
	catalogue := `{"models":[` +
		`{"id":"anthropic/claude-sonnet-5-5","provider":"anthropic","model":"claude-sonnet-5-5","label":"claude-sonnet-5-5","efforts":["low","medium","high"],"default_effort":"medium","priced":true},` +
		`{"id":"anthropic/custom","provider":"anthropic","model":"custom","label":"custom","efforts":[],"default_effort":null,"priced":false}` +
		`],"default_model":"anthropic/claude-sonnet-5-5"}`
	runCases(t, []cliCase{
		{
			name:  "models lists each model with its efforts, price and default",
			args:  []string{"models"},
			calls: []call{{req: "GET models", reply: catalogue}},
			out: tab("ID\tLABEL\tEFFORTS\tDEFAULT EFFORT\tPRICED\tDEFAULT",
				"anthropic/claude-sonnet-5-5\tclaude-sonnet-5-5\tlow, medium, high\tmedium\tyes\tyes",
				"anthropic/custom\tcustom\t-\t-\tno\t-"),
		},
		{name: "models prints the catalogue as JSON", args: []string{"--json", "models"}, calls: []call{{req: "GET models", reply: `{"models":[],"default_model":null}`}}, out: "{reply:0}\n"},
		{name: "models says when no model is configured", args: []string{"models"}, calls: []call{{req: "GET models", reply: `{"models":[],"default_model":null}`}}, out: "No model is connected; prompts cannot run. An Admin adds a provider in Settings, under Agents and models.\n"},
		{name: "models needs a key", bare: true, args: []string{"--server", "{server}", "models"}, code: 1, err: msgSignIn + "\n"},
		{name: "models reports a failing read", args: []string{"models"}, calls: []call{{req: "GET models", status: 500, reply: `{"error":"boom","code":"internal"}`}}, code: 1, err: "boom (internal)\n"},
		{name: "models takes no argument", args: []string{"models", "x"}, code: 2, err: "unexpected argument \"x\" for observebase models\n"},
	})
}
