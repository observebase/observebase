package cli

import "testing"

func TestWorkspaceRotateSecretKey(t *testing.T) {
	t.Parallel()
	const rotated = `{"version":2,"resealed":{"datasources":3,"mcp_sources":1,"grafana_connections":0,"webhooks":2,"model_providers":1,"a2a_agents":1,"mail_servers":1,"unreadable":`
	runCases(t, []cliCase{
		{
			name:  "rotate-secret-key prints what was sealed again",
			args:  []string{"workspace", "rotate-secret-key"},
			calls: []call{{req: "POST workspace/secret-key/rotate", body: `{}`, reply: rotated + `0}}`}},
			out:   "Rotated the workspace's secret key to version 2\n" + tab("Datasources\t3", "MCP sources\t1", "Grafana connections\t0", "Webhooks\t2", "Model providers\t1", "A2A agents\t1", "Mail servers\t1"),
		},
		{
			name:  "rotate-secret-key says what it could not read",
			args:  []string{"workspace", "rotate-secret-key"},
			calls: []call{{req: "POST workspace/secret-key/rotate", body: `{}`, reply: rotated + `2}}`}},
			out:   "Rotated the workspace's secret key to version 2\n" + tab("Datasources\t3", "MCP sources\t1", "Grafana connections\t0", "Webhooks\t2", "Model providers\t1", "A2A agents\t1", "Mail servers\t1"),
			err:   "2 stored credentials could not be read with OBSERVEBASE_SECRET_KEY and were left as they are.\n",
		},
		{name: "rotate-secret-key --json prints the body", args: []string{"--json", "workspace", "rotate-secret-key"}, calls: []call{{req: "POST workspace/secret-key/rotate", body: `{}`, reply: rotated + `0}}`}}, out: "{reply:0}\n"},
		{name: "rotate-secret-key refuses an argument", args: []string{"workspace", "rotate-secret-key", "x"}, code: 2, err: "unexpected argument \"x\" for observebase workspace rotate-secret-key\n"},
		{name: "rotate-secret-key needs a key", bare: true, args: []string{"--server", "{server}", "workspace", "rotate-secret-key"}, code: 1, err: msgSignIn + "\n"},
		{name: "rotate-secret-key reports a missing secret key", args: []string{"workspace", "rotate-secret-key"}, calls: []call{{req: "POST workspace/secret-key/rotate", body: `{}`, status: 409, reply: `{"error":"OBSERVEBASE_SECRET_KEY must be set","code":"secret_key_missing"}`}}, code: 1, err: "OBSERVEBASE_SECRET_KEY must be set (secret_key_missing)\n"},
	})
}
