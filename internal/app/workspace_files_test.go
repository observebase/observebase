package app

import (
	"errors"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"

	"github.com/google/uuid"

	"github.com/observebase/observebase/internal/audit"
	"github.com/observebase/observebase/internal/auth"
	"github.com/observebase/observebase/internal/config"
	"github.com/observebase/observebase/internal/datasource"
	"github.com/observebase/observebase/internal/datasource/provision"
	"github.com/observebase/observebase/internal/db/dbtest"
	"github.com/observebase/observebase/internal/folders"
	"github.com/observebase/observebase/internal/inboundmcp"
	"github.com/observebase/observebase/internal/knowledge"
	"github.com/observebase/observebase/internal/llm/catalogue"
	"github.com/observebase/observebase/internal/logtest"
	"github.com/observebase/observebase/internal/modelproviders"
	dashprovision "github.com/observebase/observebase/internal/provision"
	"github.com/observebase/observebase/internal/queryproxy"
	"github.com/observebase/observebase/internal/sealed"
	"github.com/observebase/observebase/internal/secretkeys"
	"github.com/observebase/observebase/internal/workspace"
	"github.com/observebase/observebase/internal/workspacesettings"
)

func writeWorkspaceFile(t *testing.T, dir, name, body string) {
	t.Helper()
	if err := os.MkdirAll(dir, 0o750); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, name), []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
}

func namesIn(t *testing.T, d *dbtest.Database, query string, workspaceID uuid.UUID) []string {
	t.Helper()
	rows, err := d.SQLDB(t).QueryContext(t.Context(), query, workspaceID)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = rows.Close() }()
	var out []string
	for rows.Next() {
		var name string
		if err := rows.Scan(&name); err != nil {
			t.Fatal(err)
		}
		out = append(out, name)
	}
	slices.Sort(out)
	return out
}

func provisioningEnv(t *testing.T) (*dbtest.Database, workspace.Workspace, *workspaceFiles, config.Config, *auth.Service, *secretkeys.Keyring) {
	t.Helper()
	d := dbtest.New(t)
	logger, _ := logtest.New()
	audit.Install(audit.New(audit.Config{DB: d.DB}))
	t.Cleanup(func() { audit.Install(nil) })
	acme := workspace.Workspace{ID: uuid.New()}
	d.Exec(t, `INSERT INTO workspaces (id, slug, name) VALUES ($1, 'acme', 'Acme')`, acme.ID)
	root := t.TempDir()
	keyFile := filepath.Join(t.TempDir(), "key")
	if err := os.WriteFile(keyFile, []byte("obk_AcmeAcmeAcmeAcmeAcmeAcmeAcmeAcmeAcmeAcmeAcm\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	writeWorkspaceFile(t, filepath.Join(root, "acme"), "datasources.yaml", "datasources:\n  - {uid: acme-prom, type: prometheus, prometheus: {url: 'http://acme-prom:9090'}}\n")
	writeWorkspaceFile(t, filepath.Join(root, "acme"), "service-accounts.yaml", "serviceAccounts:\n  - {name: acme-ci, role: editor, keyFile: "+keyFile+"}\n")
	writeWorkspaceFile(t, filepath.Join(root, "acme"), "model-providers.yaml", "modelProviders:\n  - {uid: acme-main, kind: openai, label: Acme, models: [gpt], secretFile: "+keyFile+"}\n")
	writeWorkspaceFile(t, filepath.Join(root, "acme"), "mcp-sources.yaml", "mcpSources:\n  - {uid: acme-code, url: 'https://code.acme.example/mcp'}\n")
	cfg := config.Config{
		BuiltinAgent:   true,
		ProvisionDir:   root,
		Datasources:    []config.Datasource{{UID: "first-loki", Type: "loki", Loki: &config.LokiDatasource{HTTPConnection: config.HTTPConnection{URL: "http://first-loki:3100"}}}},
		MCPSources:     []config.MCPSource{{UID: "first-code", URL: "https://code.first.example/mcp"}},
		ModelProviders: []config.ModelProvider{{UID: "first-main", Kind: "openai", Label: "First", Models: []string{"gpt"}, Key: datasource.NewSecret("sk-first")}},
	}
	public, _ := url.Parse("http://observebase.test")
	authService, err := auth.New(auth.Config{PublicURL: public, IssuerURL: "http://idp.test"}, d.Queries(), logger)
	if err != nil {
		t.Fatal(err)
	}
	ring := secretkeys.New(d.DB, sealed.Key("0123456789abcdef0123456789abcdef"), logger)
	for _, w := range []workspace.Workspace{workspace.Default(), acme} {
		if err := ring.Ensure(workspace.With(t.Context(), w)); err != nil {
			t.Fatal(err)
		}
	}
	files, err := loadWorkspaceFiles(t.Context(), d.DB, workspace.NewServed(workspace.Default(), acme), cfg, func(string) (string, bool) { return "", false })
	if err != nil {
		t.Fatal(err)
	}
	return d, acme, &files, cfg, authService, ring
}

func providersOf(d *dbtest.Database, ring *secretkeys.Keyring) *modelproviders.Service {
	logger, _ := logtest.New()
	env := catalogue.Input{Provider: "anthropic", Models: []string{"claude-sonnet-5-5"}}
	return modelproviders.New(modelproviders.Deps{DB: d.DB, Key: ring, Domains: outboundDomains(d.DB, config.Config{}, logger), Env: env, Logger: logger})
}

func TestEachServedWorkspaceProvisionsFromItsOwnFolder(t *testing.T) {
	d, acme, files, cfg, authService, ring := provisioningEnv(t)
	logger, _ := logtest.New()
	if got := files.files[acme.ID]; len(got.Datasources) != 1 || got.Datasources[0].UID != "acme-prom" || len(got.ServiceAccounts) != 1 || len(got.MCPSources) != 1 || len(got.ModelProviders) != 1 {
		t.Fatalf("acme files = %+v", got)
	}
	if got := files.files[workspace.Default().ID]; len(got.Datasources) != 1 || got.Datasources[0].UID != "first-loki" || got.Dir != cfg.ProvisionDir {
		t.Fatalf("first workspace files = %+v", got)
	}
	if err := files.reconcile(t.Context(), d.DB, authService, ring, providersOf(d, ring), logger); err != nil {
		t.Fatal(err)
	}
	accounts := `SELECT name FROM service_accounts WHERE workspace_id = $1`
	if got := namesIn(t, d, accounts, acme.ID); !slices.Equal(got, []string{"acme-ci"}) {
		t.Errorf("acme service accounts = %v", got)
	}
	if got := namesIn(t, d, accounts, workspace.Default().ID); len(got) != 0 {
		t.Errorf("the first workspace received %v", got)
	}
	sources := `SELECT uid FROM datasources WHERE kind = 'tools' AND workspace_id = $1`
	if got := namesIn(t, d, sources, acme.ID); !slices.Equal(got, []string{"acme-code"}) {
		t.Errorf("acme MCP sources = %v", got)
	}
	if got := namesIn(t, d, sources, workspace.Default().ID); !slices.Equal(got, []string{"first-code"}) {
		t.Errorf("the first workspace MCP sources = %v", got)
	}
	providerRows := `SELECT uid FROM model_providers WHERE workspace_id = $1 AND provisioned`
	if got := namesIn(t, d, providerRows, acme.ID); !slices.Equal(got, []string{modelproviders.ProvisionedUID("acme-main")}) {
		t.Errorf("acme model providers = %v", got)
	}
	if got := namesIn(t, d, providerRows, workspace.Default().ID); !slices.Equal(got, []string{modelproviders.ProvisionedUID("first-main")}) {
		t.Errorf("the first workspace model providers = %v", got)
	}
	registry, err := provision.Build(logger, cfg.Datasources, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = registry.Close() })
	if err := files.addDatasources(t.Context(), registry, nil, queryproxy.NewSlots(nil, func(total int) int { return total }), logger); err != nil {
		t.Fatal(err)
	}
	uids := func(w workspace.Workspace) []string {
		var out []string
		for _, in := range registry.Visible(datasource.WithAccess(workspace.With(t.Context(), w), datasource.Access{System: true})) {
			out = append(out, in.UID)
		}
		slices.Sort(out)
		return out
	}
	if got := uids(acme); !slices.Equal(got, []string{"acme-prom", "first-loki"}) {
		t.Errorf("acme datasources = %v", got)
	}
	if got := uids(workspace.Default()); !slices.Equal(got, []string{"first-loki"}) {
		t.Errorf("the first workspace datasources = %v", got)
	}
}

func TestAnInstallWithOneWorkspaceReadsOnlyItsTopLevelFiles(t *testing.T) {
	d, _, _, cfg, authService, ring := provisioningEnv(t)
	logger, _ := logtest.New()
	files, err := loadWorkspaceFiles(t.Context(), d.DB, workspace.NewServed(workspace.Default()), cfg, func(string) (string, bool) { return "", false })
	if err != nil {
		t.Fatal(err)
	}
	if len(files.files) != 1 || len(files.others()) != 0 || len(files.targets) != 1 || files.targets[0].Dir != cfg.ProvisionDir {
		t.Fatalf("files = %+v", files)
	}
	if err := files.reconcile(t.Context(), d.DB, authService, ring, providersOf(d, ring), logger); err != nil {
		t.Fatal(err)
	}
	var total int
	if err := d.SQLDB(t).QueryRowContext(t.Context(), `SELECT count(*) FROM service_accounts WHERE provisioned`).Scan(&total); err != nil || total != 0 {
		t.Errorf("provisioned accounts = %d, %v", total, err)
	}
}

func TestAdmittingAWorkspaceAgainAfterAFailureFinishesWhatTheFirstTryStarted(t *testing.T) {
	d, acme, _, cfg, authService, ring := provisioningEnv(t)
	logger, _ := logtest.New()
	registry, err := provision.Build(logger, cfg.Datasources, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = registry.Close() })
	provisioner := dashprovision.NewSet(logger, nil, knowledge.New(d.DB, folders.NewAccess(d.DB)), nil, d.DB, []dashprovision.Target{{Workspace: workspace.Default(), Dir: cfg.ProvisionDir}}, nil)
	a := admission{
		db: d.DB, cfg: cfg, lookup: func(string) (string, bool) { return "", false }, auth: authService, keyring: ring,
		registry: registry, slots: queryproxy.NewSlots(nil, func(total int) int { return total }), provisioner: provisioner,
		mcpSources: inboundmcp.New(inboundmcp.Deps{DB: d.DB, Key: ring}), providers: providersOf(d, ring),
		settings: workspacesettings.New(d.DB, logger, map[string]string{"run_limit": "5"}), logger: logger,
	}
	for range 2 {
		if err := a.admit(t.Context(), acme, "acme"); err != nil {
			t.Fatalf("admit = %v", err)
		}
	}
	if got := namesIn(t, d, `SELECT name FROM service_accounts WHERE workspace_id = $1`, acme.ID); !slices.Equal(got, []string{"acme-ci"}) {
		t.Errorf("acme service accounts = %v", got)
	}
	if got := namesIn(t, d, `SELECT key || '=' || value || ':' || source FROM workspace_settings WHERE workspace_id = $1`, acme.ID); !slices.Equal(got, []string{"run_limit=5:environment"}) {
		t.Errorf("acme settings = %v, want the environment's", got)
	}
	if got := namesIn(t, d, `SELECT uid FROM model_providers WHERE workspace_id = $1 AND provisioned`, acme.ID); !slices.Equal(got, []string{modelproviders.ProvisionedUID("acme-main")}) {
		t.Errorf("acme model providers = %v", got)
	}
	if got := namesIn(t, d, `SELECT version::text FROM workspace_secret_keys WHERE workspace_id = $1`, acme.ID); len(got) != 1 {
		t.Errorf("acme secret keys = %v", got)
	}
	in, err := registry.Describe(datasource.WithAccess(workspace.With(t.Context(), acme), datasource.Access{System: true}), "acme-prom")
	if err != nil || in.Source != datasource.SourceFile {
		t.Errorf("acme datasource = %+v, %v", in, err)
	}
	if report, err := provisioner.Report(workspace.With(t.Context(), acme)); err != nil || report.Dir != filepath.Join(cfg.ProvisionDir, "acme") {
		t.Errorf("acme provisioning = %q, %v", report.Dir, err)
	}
}

func TestABadModelProviderEntryStopsTheStartNamingItsFile(t *testing.T) {
	d, acme, files, _, authService, ring := provisioningEnv(t)
	logger, _ := logtest.New()
	bad := files.files[acme.ID]
	bad.ModelProviders = []config.ModelProvider{{UID: "acme-main", Kind: "gemini", Label: "Acme", Models: []string{"m"}, Key: datasource.NewSecret("sk-never-shown")}}
	files.files[acme.ID] = bad
	err := files.reconcile(t.Context(), d.DB, authService, ring, providersOf(d, ring), logger)
	var exit *exitError
	if !errors.As(err, &exit) || exit.code != "model_providers_failed" {
		t.Fatalf("err = %v", err)
	}
	for _, want := range []string{bad.ModelProvidersFile, `model provider "acme-main"`, "kind: must be one of"} {
		if !strings.Contains(exit.detail, want) {
			t.Errorf("detail %q lacks %q", exit.detail, want)
		}
	}
	if strings.Contains(exit.detail, "sk-never-shown") {
		t.Errorf("detail carries the key: %s", exit.detail)
	}
}

func TestAWorkspaceModelProvidersFileIsSkippedWithTheBuiltInAgentOff(t *testing.T) {
	d, acme, files, _, authService, ring := provisioningEnv(t)
	logger, logs := logtest.New()
	files.builtinAgent = false
	bad := files.files[acme.ID]
	bad.ModelProviders = []config.ModelProvider{{UID: "acme-main", Kind: "gemini", Label: "Acme", Models: []string{"m"}}}
	files.files[acme.ID] = bad
	if err := files.reconcile(t.Context(), d.DB, authService, ring, providersOf(d, ring), logger); err != nil {
		t.Fatal(err)
	}
	for _, id := range []uuid.UUID{acme.ID, workspace.Default().ID} {
		if got := namesIn(t, d, `SELECT uid FROM model_providers WHERE workspace_id = $1 AND provisioned`, id); len(got) != 0 {
			t.Errorf("provisioned providers of %s = %v", id, got)
		}
	}
	if got := namesIn(t, d, `SELECT name FROM service_accounts WHERE workspace_id = $1`, acme.ID); !slices.Equal(got, []string{"acme-ci"}) {
		t.Errorf("acme service accounts = %v, want the other files still provisioned", got)
	}
	warned := 0
	for _, record := range logs.Records(t) {
		if record["level"] == "WARN" && record["file"] == bad.ModelProvidersFile {
			warned++
		}
	}
	if warned != 1 {
		t.Errorf("%d warnings for the skipped file in %s", warned, logs.String())
	}
}

func TestAFileProviderWithAnAddressIsCheckedAgainstTheOutboundDomainsAtTheStart(t *testing.T) {
	d, _, _, cfg, authService, _ := provisioningEnv(t)
	logger, _ := logtest.New()
	cfg.SecretKey = datasource.NewSecret("0123456789abcdef0123456789abcdef")
	cfg.ModelProviders = []config.ModelProvider{{UID: "vllm", Kind: modelproviders.KindOpenAICompatible, Label: "vLLM", BaseURL: "http://vllm.example.com:8000/v1", Models: []string{"llama"}}}
	start := func() error {
		_, _, err := reconcileStartup(t.Context(), d.DB, authService, workspace.NewServed(workspace.Default()), cfg, logger)
		return err
	}
	if err := start(); err != nil {
		t.Fatalf("an open allowlist = %v", err)
	}
	cfg.OutboundDomainsLocked = true
	var exit *exitError
	if err := start(); !errors.As(err, &exit) || exit.code != "model_providers_failed" || !strings.Contains(exit.detail, "vllm.example.com") {
		t.Errorf("a locked allowlist without the domain = %v", err)
	}
}

func TestAStartWithoutProvisioningFilesDeletesWhatTheyMadeInThatWorkspaceOnly(t *testing.T) {
	d, acme, files, cfg, authService, ring := provisioningEnv(t)
	logger, _ := logtest.New()
	if err := files.reconcile(t.Context(), d.DB, authService, ring, providersOf(d, ring), logger); err != nil {
		t.Fatal(err)
	}
	d.Exec(t, `INSERT INTO service_accounts (workspace_id, name, provisioned) VALUES ($1, 'from-file', true)`, workspace.Default().ID)

	cfg.SecretKey = datasource.NewSecret("0123456789abcdef0123456789abcdef")
	cfg.ProvisionDir, cfg.Datasources, cfg.ServiceAccounts, cfg.MCPSources, cfg.ModelProviders = "", nil, nil, nil, nil
	if _, _, err := reconcileStartup(t.Context(), d.DB, authService, workspace.NewServed(workspace.Default()), cfg, logger); err != nil {
		t.Fatal(err)
	}
	made := `SELECT name FROM service_accounts WHERE workspace_id = $1 AND provisioned UNION ALL SELECT uid FROM model_providers WHERE workspace_id = $1 AND provisioned`
	if got := namesIn(t, d, made, workspace.Default().ID); len(got) != 0 {
		t.Errorf("the first workspace kept %v", got)
	}
	if got := namesIn(t, d, made, acme.ID); len(got) != 2 {
		t.Errorf("acme has %v", got)
	}
	deleted := `SELECT action || ' ' || target_name FROM audit_events WHERE workspace_id = $1 AND action = 'service_account.delete'`
	if got := namesIn(t, d, deleted, workspace.Default().ID); !slices.Equal(got, []string{"service_account.delete from-file"}) {
		t.Errorf("audited deletes = %v", got)
	}
}
