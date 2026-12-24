package config_test

import (
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/observebase/observebase/internal/config"
	"github.com/observebase/observebase/internal/datasource"
)

const providersEnv = "OBSERVEBASE_MODEL_PROVIDERS_FILE"

func TestModelProvidersFile(t *testing.T) {
	t.Parallel()
	keyFile := writeFile(t, "key", "file-key\n")
	ok := `modelProviders:
  - uid: main
    kind: anthropic
    label: " Anthropic "
    models: [claude-sonnet-5-5]
    defaultEffort: high
    secretEnv: OBSERVEBASE_PROVIDER_KEY
  - uid: local
    kind: openai_compatible
    label: Local
    baseUrl: " http://vllm:8000/v1 "
    models: [llama]
  - uid: second
    kind: openai
    label: OpenAI
    models: [gpt]
    secretFile: ` + keyFile + `
`
	cfg := mustLoad(t, map[string]string{providersEnv: writeFile(t, "providers.yaml", ok), "OBSERVEBASE_PROVIDER_KEY": "env-key"})
	got := make([]config.ModelProvider, len(cfg.ModelProviders))
	var keys []string
	for i, p := range cfg.ModelProviders {
		keys = append(keys, p.Key.Reveal())
		p.Key = datasource.Secret{}
		got[i] = p
	}
	want := []config.ModelProvider{
		{UID: "main", Kind: "anthropic", Label: "Anthropic", Models: []string{"claude-sonnet-5-5"}, DefaultEffort: "high"},
		{UID: "local", Kind: "openai_compatible", Label: "Local", BaseURL: "http://vllm:8000/v1", Models: []string{"llama"}},
		{UID: "second", Kind: "openai", Label: "OpenAI", Models: []string{"gpt"}},
	}
	if !reflect.DeepEqual(got, want) || !reflect.DeepEqual(keys, []string{"env-key", "", "file-key"}) {
		t.Errorf("providers = %+v\nwant %+v\nkeys %q", got, want, keys)
	}
	cases := []struct {
		name, yaml string
		want       []string
	}{
		{"empty", "", []string{"invalid model providers file: modelProviders: required"}},
		{"unknown", "modelProviders: []\napiKey: x\n", []string{`invalid model providers file: line 2 column 1: unknown field "apiKey"`}},
		{"a key written in the entry", "modelProviders:\n  - {uid: a, kind: anthropic, apiKey: sk-live}\n", []string{`invalid model providers file: line 2 column 31: unknown field "apiKey"`}},
		{"two documents", "modelProviders: []\n---\nmodelProviders: []\n", []string{"invalid model providers file: multiple YAML documents are not supported"}},
		{"uid", "modelProviders:\n  - {uid: -x}\n", []string{"modelProviders[0].uid: must match ^[A-Za-z0-9][A-Za-z0-9_-]{0,39}$"}},
		{"secret both", "modelProviders:\n  - {uid: a, secretEnv: OBSERVEBASE_A, secretFile: /a}\n", []string{"modelProviders[0]: secretEnv and secretFile are mutually exclusive"}},
		{"secret env", "modelProviders:\n  - {uid: a, secretEnv: HOME}\n  - {uid: b, secretEnv: OBSERVEBASE_UNSET}\n", []string{
			"modelProviders[0].secretEnv: must start with OBSERVEBASE_",
			"modelProviders[1].secretEnv: OBSERVEBASE_UNSET is not set or empty",
		}},
		{"duplicate uid", "modelProviders:\n  - {uid: a}\n  - {uid: a}\n", []string{`modelProviders[1].uid: "a" is already used by modelProviders[0]`}},
	}
	for _, tc := range cases {
		_, err := load(t, map[string]string{providersEnv: writeFile(t, "providers.yaml", tc.yaml)})
		if want := providersEnv + ": " + strings.Join(tc.want, "\n"); err == nil || err.Error() != want {
			t.Errorf("%s: err = %v\nwant  %s", tc.name, err, want)
		}
	}
	missing := filepath.Join(t.TempDir(), "missing")
	if _, err := load(t, map[string]string{providersEnv: missing}); err == nil || err.Error() != providersEnv+": open "+missing+": no such file or directory" {
		t.Errorf("missing file: %v", err)
	}
}

func TestAWorkspaceFolderLoadsItsModelProviders(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	workspaceFolder(t, root, "acme", map[string]string{
		"model-providers.yaml": "modelProviders:\n  - {uid: acme-main, kind: openai, label: Acme, models: [gpt], secretEnv: OBSERVEBASE_ACME_KEY}\n",
	})
	acme, err := config.LoadWorkspaceFiles(lookupOf(map[string]string{"OBSERVEBASE_ACME_KEY": "k"}), root, "acme")
	if err != nil {
		t.Fatal(err)
	}
	if len(acme.ModelProviders) != 1 || acme.ModelProviders[0].UID != "acme-main" || acme.ModelProviders[0].Key.Reveal() != "k" {
		t.Errorf("acme = %+v", acme)
	}
	workspaceFolder(t, root, "bad", map[string]string{"model-providers.yaml": "modelProviders:\n  - {uid: ' '}\n"})
	_, err = config.LoadWorkspaceFiles(lookupOf(nil), root, "bad")
	if err == nil || !strings.Contains(err.Error(), filepath.Join(root, "bad", "model-providers.yaml")) || !strings.Contains(err.Error(), "modelProviders[0].uid") {
		t.Errorf("err = %v", err)
	}
}

func TestAModelProvidersFileNeedsTheBuiltInAgent(t *testing.T) {
	t.Parallel()
	file := writeFile(t, "providers.yaml", "modelProviders: []\n")
	vars := map[string]string{"OBSERVEBASE_DATABASE_URL": dbURL, "OBSERVEBASE_PUBLIC_URL": "http://observebase.test", providersEnv: file, "OBSERVEBASE_BUILTIN_AGENT": "off"}
	_, err := config.Load(lookupOf(vars))
	want := providersEnv + ": a model providers file needs OBSERVEBASE_BUILTIN_AGENT=on"
	if err == nil || err.Error() != want {
		t.Errorf("err = %v, want %s", err, want)
	}
	delete(vars, providersEnv)
	if _, err := config.Load(lookupOf(vars)); err != nil {
		t.Errorf("off without a file: %v", err)
	}
}
