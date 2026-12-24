package cli

import "testing"

func TestModelProviders(t *testing.T) {
	t.Parallel()
	provider := func(fields string) string {
		return `{"id":"` + id1 + `","uid":"prov-abcdefgh","kind":"openai_compatible","label":"vLLM","base_url":"http://vllm.internal:8000/v1","key_set":false,"models":["llama","qwen"],"default_effort":null,"created_at":"` + at1 + `","updated_at":"` + at1 + `"` + fields + `}`
	}
	shown := func(keySet string) string {
		return tab("UID\tprov-abcdefgh", "Label\tvLLM", "Kind\topenai_compatible", "Base URL\thttp://vllm.internal:8000/v1", "Key\t"+keySet, "Models\tllama, qwen", "Default effort\t-", "Listed\tnot fetched")
	}
	env := `{"provider":"anthropic","host":null,"models":[]}`
	runCases(t, []cliCase{
		{
			name:  "list prints the environment provider then the records",
			args:  []string{"models", "providers", "list"},
			calls: []call{{req: "GET model-providers", reply: `{"environment":` + env + `,"providers":[` + provider("") + `]}`}},
			out: "Set by the server: anthropic; listed: not fetched\n" + tab("ID\tUID\tLABEL\tKIND\tBASE URL\tKEY\tMODELS\tDEFAULT EFFORT\tLISTED",
				id1+"\tprov-abcdefgh\tvLLM\topenai_compatible\thttp://vllm.internal:8000/v1\tno\tllama, qwen\t-\tnot fetched"),
		},
		{
			name:  "list marks a provider from the provisioning file",
			args:  []string{"models", "providers", "list"},
			calls: []call{{req: "GET model-providers", reply: `{"environment":` + env + `,"providers":[` + provider(`,"provisioned":true`) + `]}`}},
			out: "Set by the server: anthropic; listed: not fetched\n" + tab("ID\tUID\tLABEL\tKIND\tBASE URL\tKEY\tMODELS\tDEFAULT EFFORT\tLISTED",
				id1+"\tprov-abcdefgh\tvLLM (file)\topenai_compatible\thttp://vllm.internal:8000/v1\tno\tllama, qwen\t-\tnot fetched"),
		},
		{
			name:  "edit reports a provider from the provisioning file",
			args:  []string{"models", "providers", "edit", id1, "--label", "x"},
			calls: []call{{req: "PATCH model-providers/" + id1, body: `{"label":"x"}`, status: 409, reply: `{"error":"managed by the file","code":"provisioned"}`}},
			code:  1,
			err:   "managed by the file (provisioned)\n",
		},
		{
			name:  "list names the environment host",
			args:  []string{"models", "providers", "list"},
			calls: []call{{req: "GET model-providers", reply: `{"environment":{"provider":"openai","host":"gw.example.com","models":[]},"providers":[]}`}},
			out:   "Set by the server: openai at gw.example.com; listed: not fetched\n",
			err:   "No providers added\n",
		},
		{
			name:  "list says when the server has no provider",
			args:  []string{"models", "providers", "list"},
			calls: []call{{req: "GET model-providers", reply: `{"environment":null,"providers":[]}`}},
			out:   "The server has no provider of its own; no prompt can run and none can be added.\n",
			err:   "No providers added\n",
		},
		{
			name: "list shows what was fetched and why a fetch failed",
			args: []string{"models", "providers", "list"},
			calls: []call{{req: "GET model-providers", reply: `{"environment":{"provider":"anthropic","host":null,"models":[],"model_list":{"models":[{"id":"a","label":"A","hidden":false},{"id":"b","label":"B","hidden":true}],"fetched_at":"` + at1 + `","error":null}},"providers":[` +
				provider(`,"model_list":{"models":[],"fetched_at":null,"error":{"code":"unauthorized","message":"the provider refused the key"}}`) + `]}`}},
			out: "Set by the server: anthropic; listed: 2 models, 2026-01-02T03:04Z, 1 hidden\n" + tab("ID\tUID\tLABEL\tKIND\tBASE URL\tKEY\tMODELS\tDEFAULT EFFORT\tLISTED",
				id1+"\tprov-abcdefgh\tvLLM\topenai_compatible\thttp://vllm.internal:8000/v1\tno\tllama, qwen\t-\tlast fetch failed: the provider refused the key"),
		},
		{
			name:  "refresh fetches every list and prints the providers",
			args:  []string{"models", "providers", "refresh"},
			calls: []call{{req: "POST model-providers/refresh", body: `{}`, reply: `{"environment":` + env + `,"providers":[` + provider(`,"model_list":{"models":[],"fetched_at":null,"error":null}`) + `]}`}},
			out: "Set by the server: anthropic; listed: not fetched\n" + tab("ID\tUID\tLABEL\tKIND\tBASE URL\tKEY\tMODELS\tDEFAULT EFFORT\tLISTED",
				id1+"\tprov-abcdefgh\tvLLM\topenai_compatible\thttp://vllm.internal:8000/v1\tno\tllama, qwen\t-\tnot fetched"),
		},
		{
			name:  "refresh reports an agent that is not running",
			args:  []string{"models", "providers", "refresh"},
			calls: []call{{req: "POST model-providers/refresh", body: `{}`, status: 503, reply: `{"error":"the built-in agent is not running","code":"agent_unavailable"}`}},
			code:  1,
			err:   "the built-in agent is not running (agent_unavailable)\n",
		},
		{name: "refresh needs a key", bare: true, args: []string{"--server", "{server}", "models", "providers", "refresh"}, code: 1, err: msgSignIn + "\n"},
		{name: "list reports a failing read", args: []string{"models", "providers", "list"}, calls: []call{{req: "GET model-providers", status: 403, reply: `{"error":"admins only","code":"forbidden_role"}`}}, code: 1, err: "admins only (forbidden_role)\n"},
		{
			name:  "add sends the key read from standard input",
			args:  []string{"models", "providers", "add", "--kind", "openai_compatible", "--label", "vLLM", "--base-url", "http://vllm.internal:8000/v1", "--model", "llama", "--model", "qwen", "--default-effort", "low", "--key-file", "-"},
			stdin: "sk-secret\n",
			calls: []call{{req: "POST model-providers", body: `{"api_key":"sk-secret","base_url":"http://vllm.internal:8000/v1","default_effort":"low","kind":"openai_compatible","label":"vLLM","models":["llama","qwen"]}`, status: 201, reply: provider(`,"key_set":true`)}},
			out:   "Added model provider " + id1 + "\n" + shown("yes"),
		},
		{
			name:  "add without a key sends none",
			args:  []string{"models", "providers", "add", "--kind", "openai_compatible", "--label", "vLLM", "--model", "llama"},
			calls: []call{{req: "POST model-providers", body: `{"kind":"openai_compatible","label":"vLLM","models":["llama"]}`, status: 201, reply: provider("")}},
			out:   "Added model provider " + id1 + "\n" + shown("no"),
		},
		{name: "add needs a kind and a label", args: []string{"models", "providers", "add", "--kind", "openai"}, code: 2, err: "pass --kind and --label\n"},
		{
			name:  "add without models leaves the list to the provider",
			args:  []string{"models", "providers", "add", "--kind", "openai_compatible", "--label", "vLLM", "--base-url", "http://vllm.internal:8000/v1"},
			calls: []call{{req: "POST model-providers", body: `{"base_url":"http://vllm.internal:8000/v1","kind":"openai_compatible","label":"vLLM"}`, status: 201, reply: provider("")}},
			out:   "Added model provider " + id1 + "\n" + shown("no"),
		},
		{name: "add refuses an empty key", args: []string{"models", "providers", "add", "--kind", "openai", "--label", "x", "--model", "m", "--key-file", "-"}, stdin: "\n", code: 2, err: "the credential in standard input is empty\n"},
		{name: "add needs a key", bare: true, args: []string{"--server", "{server}", "models", "providers", "add", "--kind", "openai", "--label", "x", "--model", "m"}, code: 1, err: msgSignIn + "\n"},
		{
			name:  "default chooses a model",
			args:  []string{"models", "default", "prov-abcdefgh/qwen"},
			calls: []call{{req: "PUT model-providers/default-model", body: `{"model":"prov-abcdefgh/qwen"}`, reply: `{"default_model":"prov-abcdefgh/qwen","environment":null,"providers":[]}`}},
			out:   "The default model is prov-abcdefgh/qwen\n",
		},
		{
			name:  "default goes back to automatic",
			args:  []string{"models", "default", "automatic"},
			calls: []call{{req: "PUT model-providers/default-model", body: `{"model":null}`, reply: `{"default_model":null,"environment":null,"providers":[]}`}},
			out:   "The default model is automatic\n",
		},
		{name: "default refuses an empty id", args: []string{"models", "default", " "}, code: 2, err: "a model id cannot be empty\n"},
		{
			name:  "default reports a model the workspace does not offer",
			args:  []string{"models", "default", "gone"},
			calls: []call{{req: "PUT model-providers/default-model", body: `{"model":"gone"}`, status: 422, reply: `{"error":"model: is not a model this workspace offers","code":"invalid_model_provider"}`}},
			code:  1,
			err:   "model: is not a model this workspace offers (invalid_model_provider)\n",
		},
		{
			name:  "edit changes what it is given",
			args:  []string{"models", "providers", "edit", id1, "--label", "L", "--base-url", "http://h", "--model", "a", "--default-effort", "low"},
			calls: []call{{req: "PATCH model-providers/" + id1, body: `{"base_url":"http://h","default_effort":"low","label":"L","models":["a"]}`, reply: provider("")}},
			out:   "Updated model provider " + id1 + "\n" + shown("no"),
		},
		{
			name:  "edit replaces the key",
			args:  []string{"models", "providers", "edit", id1, "--key-file", "-"},
			stdin: "new\n",
			calls: []call{{req: "PATCH model-providers/" + id1, body: `{"api_key":"new"}`, reply: provider(`,"key_set":true`)}},
			out:   "Updated model provider " + id1 + "\n" + shown("yes"),
		},
		{
			name:  "edit clears the key",
			args:  []string{"--json", "models", "providers", "edit", id1, "--clear-key"},
			calls: []call{{req: "PATCH model-providers/" + id1, body: `{"api_key":""}`, reply: provider("")}},
			out:   "{reply:0}\n",
		},
		{name: "edit refuses a key and a clear together", args: []string{"models", "providers", "edit", id1, "--key-file", "-", "--clear-key"}, code: 2, err: "pass --key-file or --clear-key, not both\n"},
		{name: "edit refuses an empty key", args: []string{"models", "providers", "edit", id1, "--key-file", "-"}, stdin: "\n", code: 2, err: "the credential in standard input is empty\n"},
		{name: "edit needs a key", bare: true, args: []string{"--server", "{server}", "models", "providers", "edit", id1, "--label", "L"}, code: 1, err: msgSignIn + "\n"},
		{name: "remove needs a key", bare: true, args: []string{"--server", "{server}", "models", "providers", "remove", id1}, code: 1, err: msgSignIn + "\n"},
		{name: "edit needs a change", args: []string{"models", "providers", "edit", id1}, code: 2, err: "pass at least one of --label, --base-url, --key-file, --clear-key, --model or --default-effort\n"},
		{name: "edit refuses a bad id", args: []string{"models", "providers", "edit", "x", "--label", "L"}, code: 2, err: "\"x\" is not a valid id\n"},
		{
			name:  "edit reports a model still in use",
			args:  []string{"models", "providers", "edit", id1, "--model", "a"},
			calls: []call{{req: "PATCH model-providers/" + id1, body: `{"models":["a"]}`, status: 409, reply: `{"error":"a custom agent names llama","code":"provider_in_use"}`}},
			code:  1,
			err:   "a custom agent names llama (provider_in_use)\n",
		},
		{name: "remove deletes it", args: []string{"models", "providers", "remove", id1}, calls: []call{{req: "DELETE model-providers/" + id1, status: 204}}, out: "Removed model provider " + id1 + "\n"},
		{name: "remove --json prints nothing", args: []string{"--json", "models", "providers", "remove", id1}, calls: []call{{req: "DELETE model-providers/" + id1, status: 204}}},
		{name: "remove refuses a bad id", args: []string{"models", "providers", "remove", "x"}, code: 2, err: "\"x\" is not a valid id\n"},
		{name: "remove reports a provider in use", args: []string{"models", "providers", "remove", id1}, calls: []call{{req: "DELETE model-providers/" + id1, status: 409, reply: `{"error":"a custom agent names llama","code":"provider_in_use"}`}}, code: 1, err: "a custom agent names llama (provider_in_use)\n"},
		{name: "remove reports a missing provider", args: []string{"models", "providers", "remove", id1}, calls: []call{{req: "DELETE model-providers/" + id1, status: 404, reply: notFound}}, code: 1, err: "not found (not_found)\n"},
	})
}

func TestModelProvidersHideAndShow(t *testing.T) {
	t.Parallel()
	listed := func(hidden string) string {
		return `{"models":[{"id":"a","label":"A","hidden":false},{"id":"b","label":"B","hidden":false}],"hidden":[` + hidden + `],"fetched_at":"` + at1 + `","error":null}`
	}
	providers := func(envHidden, hidden string) string {
		return `{"environment":{"provider":"anthropic","host":null,"models":[],"model_list":` + listed(envHidden) + `},"providers":[{"id":"` + id1 + `","uid":"prov-abcdefgh","kind":"openai","label":"OpenAI","base_url":null,"key_set":true,"models":[],"default_effort":null,"model_list":` + listed(hidden) + `}]}`
	}
	runCases(t, []cliCase{
		{
			name: "hide adds the models to the hidden ones",
			args: []string{"models", "providers", "hide", id1, "b", "a", "b"},
			calls: []call{
				{req: "GET model-providers", reply: providers(``, `"old"`)},
				{req: "PUT model-providers/" + id1 + "/hidden-models", body: `{"models":["old","b","a"]}`, reply: providers(``, `"old","b","a"`)},
			},
			out: "Model provider " + id1 + " hides old, b, a\n",
		},
		{
			name: "hide names the server's own provider as environment",
			args: []string{"models", "providers", "hide", "environment", "a"},
			calls: []call{
				{req: "GET model-providers", reply: providers(``, ``)},
				{req: "PUT model-providers/environment/hidden-models", body: `{"models":["a"]}`, reply: providers(`"a"`, ``)},
			},
			out: "Model provider environment hides a\n",
		},
		{
			name: "show takes the models off the hidden ones",
			args: []string{"models", "providers", "show", id1, "a", "missing"},
			calls: []call{
				{req: "GET model-providers", reply: providers(``, `"a","b"`)},
				{req: "PUT model-providers/" + id1 + "/hidden-models", body: `{"models":["b"]}`, reply: providers(``, `"b"`)},
			},
			out: "Model provider " + id1 + " hides b\n",
		},
		{
			name: "show of the last hidden model sends an empty list",
			args: []string{"models", "providers", "show", id1, "a"},
			calls: []call{
				{req: "GET model-providers", reply: providers(``, `"a"`)},
				{req: "PUT model-providers/" + id1 + "/hidden-models", body: `{"models":[]}`, reply: providers(``, ``)},
			},
			out: "Model provider " + id1 + " hides no models\n",
		},
		{
			name: "hide --json prints the providers",
			args: []string{"--json", "models", "providers", "hide", id1, "a"},
			calls: []call{
				{req: "GET model-providers", reply: providers(``, ``)},
				{req: "PUT model-providers/" + id1 + "/hidden-models", body: `{"models":["a"]}`, reply: providers(``, `"a"`)},
			},
			out: "{reply:1}\n",
		},
		{
			name:  "hide refuses a provider the workspace does not have",
			args:  []string{"models", "providers", "hide", id2, "a"},
			calls: []call{{req: "GET model-providers", reply: providers(``, ``)}},
			code:  1,
			err:   "the workspace has no model provider " + id2 + "; observebase models providers list prints the ids\n",
		},
		{
			name:  "hide refuses environment when the server has no provider",
			args:  []string{"models", "providers", "hide", "environment", "a"},
			calls: []call{{req: "GET model-providers", reply: `{"environment":null,"providers":[]}`}},
			code:  1,
			err:   "the workspace has no model provider environment; observebase models providers list prints the ids\n",
		},
		{
			name: "hide reports a model still in use",
			args: []string{"models", "providers", "hide", id1, "a"},
			calls: []call{
				{req: "GET model-providers", reply: providers(``, ``)},
				{req: "PUT model-providers/" + id1 + "/hidden-models", body: `{"models":["a"]}`, status: 409, reply: `{"error":"a custom agent names a","code":"provider_in_use"}`},
			},
			code: 1,
			err:  "a custom agent names a (provider_in_use)\n",
		},
		{name: "hide refuses a bad id", args: []string{"models", "providers", "hide", "x", "a"}, code: 2, err: "\"x\" is not a valid id\n"},
		{name: "hide refuses an empty model", args: []string{"models", "providers", "hide", id1, " "}, code: 2, err: "a model id cannot be empty\n"},
		{name: "show needs a model", args: []string{"models", "providers", "show", id1}, code: 2, err: "observebase models providers show takes a provider id or environment, then one or more models\n"},
		{name: "hide needs a key", bare: true, args: []string{"--server", "{server}", "models", "providers", "hide", id1, "a"}, code: 1, err: msgSignIn + "\n"},
	})
}
