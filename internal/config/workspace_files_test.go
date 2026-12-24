package config_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/observebase/observebase/internal/config"
)

func workspaceFolder(t *testing.T, root, slug string, files map[string]string) {
	t.Helper()
	dir := filepath.Join(root, slug)
	if err := os.MkdirAll(dir, 0o750); err != nil {
		t.Fatal(err)
	}
	for name, body := range files {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}
}

func TestEachWorkspaceFolderLoadsItsOwnFiles(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	key := writeFile(t, "key", "obk_AcmeAcmeAcmeAcmeAcmeAcmeAcmeAcmeAcmeAcmeAcm\n")
	workspaceFolder(t, root, "acme", map[string]string{
		"datasources.yaml":      "datasources:\n  - {uid: acme-prom, type: prometheus, prometheus: {url: 'http://acme-prom:9090', bearerTokenEnv: OBSERVEBASE_ACME_TOKEN}}\n",
		"service-accounts.yaml": "serviceAccounts:\n  - {name: acme-ci, role: editor, keyFile: " + key + "}\n",
		"mcp-sources.yaml":      "mcpSources:\n  - {uid: acme-code, url: 'https://code.acme.example/mcp'}\n",
		"ignored.json":          "{}",
	})
	workspaceFolder(t, root, "globex", map[string]string{
		"datasources.yaml": "datasources:\n  - {uid: globex-loki, type: loki, loki: {url: 'http://globex-loki:3100'}}\n",
	})
	acme, err := config.LoadWorkspaceFiles(lookupOf(map[string]string{"OBSERVEBASE_ACME_TOKEN": "t0k"}), root, "acme")
	if err != nil {
		t.Fatal(err)
	}
	if len(acme.Datasources) != 1 || acme.Datasources[0].UID != "acme-prom" || acme.Datasources[0].Prometheus.BearerToken.Reveal() != "t0k" {
		t.Errorf("acme datasources = %+v", acme.Datasources)
	}
	if len(acme.ServiceAccounts) != 1 || acme.ServiceAccounts[0].Name != "acme-ci" || len(acme.MCPSources) != 1 || acme.MCPSources[0].UID != "acme-code" {
		t.Errorf("acme = %+v", acme)
	}
	globex, err := config.LoadWorkspaceFiles(lookupOf(nil), root, "globex")
	if err != nil {
		t.Fatal(err)
	}
	if len(globex.Datasources) != 1 || globex.Datasources[0].UID != "globex-loki" || len(globex.ServiceAccounts) != 0 || len(globex.MCPSources) != 0 {
		t.Errorf("globex = %+v", globex)
	}
}

func TestAWorkspaceWithoutAFolderOrFilesLoadsNothing(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	workspaceFolder(t, root, "empty", nil)
	for _, c := range []struct{ root, slug string }{{"", "acme"}, {root, "missing"}, {root, "empty"}} {
		got, err := config.LoadWorkspaceFiles(lookupOf(nil), c.root, c.slug)
		if err != nil || len(got.Datasources)+len(got.ServiceAccounts)+len(got.MCPSources) != 0 {
			t.Errorf("%+v: %+v, %v", c, got, err)
		}
	}
}

func TestABadWorkspaceFileNamesItsPathAndAnUnsafeSlugIsRefused(t *testing.T) {
	t.Parallel()
	root := t.TempDir()
	workspaceFolder(t, root, "acme", map[string]string{"datasources.yaml": "datasources:\n  - {uid: 'Bad Uid', type: prometheus}\n"})
	_, err := config.LoadWorkspaceFiles(lookupOf(nil), root, "acme")
	if err == nil || !strings.Contains(err.Error(), filepath.Join(root, "acme", "datasources.yaml")) {
		t.Errorf("err = %v", err)
	}
	if _, err := config.LoadWorkspaceFiles(lookupOf(nil), root, "../etc"); err == nil {
		t.Error("a slug that leaves the folder was accepted")
	}
}

func TestAWorkspaceFileThatNamesAMissingFileIsRefusedNotTakenAsAbsent(t *testing.T) {
	t.Parallel()
	for name, body := range map[string]string{
		"service-accounts.yaml": "serviceAccounts:\n  - {name: acme-ci, role: editor, keyFile: /nowhere/key}\n",
		"mcp-sources.yaml":      "mcpSources:\n  - {uid: acme-code, url: 'https://code.acme.example/mcp', secretHeader: Authorization, secretFile: /nowhere/key}\n",
		"datasources.yaml":      "datasources:\n  - {uid: acme-prom, type: prometheus, prometheus: {url: 'http://acme-prom:9090', bearerTokenFile: /nowhere/key}}\n",
		"model-providers.yaml":  "modelProviders:\n  - {uid: a, kind: anthropic, label: A, secretFile: /nowhere/key}\n",
	} {
		root := t.TempDir()
		workspaceFolder(t, root, "acme", map[string]string{name: body})
		_, err := config.LoadWorkspaceFiles(lookupOf(nil), root, "acme")
		if err == nil || !strings.Contains(err.Error(), filepath.Join(root, "acme", name)) || !strings.Contains(err.Error(), "/nowhere/key") {
			t.Errorf("%s: err = %v, want both paths", name, err)
		}
	}

	root := t.TempDir()
	workspaceFolder(t, root, "acme", nil)
	if err := os.Symlink("/nowhere/accounts", filepath.Join(root, "acme", "service-accounts.yaml")); err != nil {
		t.Fatal(err)
	}
	if _, err := config.LoadWorkspaceFiles(lookupOf(nil), root, "acme"); err == nil {
		t.Error("a link to a file that is not mounted was taken as an absent file")
	}
	if _, err := config.LoadWorkspaceFiles(lookupOf(nil), filepath.Join(root, "unmounted"), "acme"); err == nil {
		t.Error("a provisioning folder that is not mounted was taken as an empty one")
	}
}
