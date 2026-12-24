package cli

import "testing"

func TestEveryCommandOfTheBuiltInAgentSaysItIsOff(t *testing.T) {
	t.Parallel()
	const off = `{"error":"the built-in agent is off on this server","code":"agent_off"}`
	const told = "The built-in agent is off on this server.\n"
	runCases(t, []cliCase{
		{name: "agents list", args: []string{"agents", "list", "--limit", "1"}, calls: []call{{req: "GET agents?limit=1", status: 404, reply: off}}, code: 1, err: told},
		{name: "agents draft", args: []string{"agents", "draft", "tell me when checkout errors pass 2%"}, calls: []call{{req: "POST custom-agents/draft", body: `{"request":"tell me when checkout errors pass 2%"}`, status: 404, reply: off}}, code: 1, err: told},
		{name: "models", args: []string{"models"}, calls: []call{{req: "GET models", status: 404, reply: off}}, code: 1, err: told},
		{name: "models providers", args: []string{"models", "providers", "list"}, calls: []call{{req: "GET model-providers", status: 404, reply: off}}, code: 1, err: told},
		{name: "logs --ask", args: []string{"logs", "--ask", "q", "--datasource", "loki"}, calls: []call{{req: "POST datasources/loki/draft-query", body: `{"question":"q","from":"now-1h","to":"now","signal":"logs"}`, status: 404, reply: off}}, code: 1, err: told},
	})
}

func TestDoctorSaysTheBuiltInAgentIsOffAndSkipsTheModelCheck(t *testing.T) {
	t.Parallel()
	runCases(t, []cliCase{{
		name: "doctor with the built-in agent off",
		args: []string{"doctor"},
		calls: []call{
			{req: "GET /readyz", reply: `{"status":"ok"}`, loose: true},
			{req: "GET me", reply: `{"name":"Bot","kind":"service_account","role":"editor","builtin_agent":false,"studio":false}`},
			{req: "GET instance", reply: `{"version":"1.2.3"}`},
			{req: "GET datasources?limit=250", reply: `{"datasources":[{"uid":"prom","type":"prometheus","healthy":true}]}`},
		},
		out: tab("CHECK\tSTATUS\tDETAIL", "server\tok\t{server} is ready", "key\tok\tBot (service_account)", "role\tok\teditor", "version\tok\tCLI test, server 1.2.3", "datasource\tok\tprom (prometheus)",
			"builtin_agent\tok\toff (OBSERVEBASE_BUILTIN_AGENT=off): prompts, models and custom-agent drafts are not available", "model\tskip\tthe built-in agent is off"),
	}})
}
