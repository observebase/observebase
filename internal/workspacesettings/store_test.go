package workspacesettings_test

import (
	"context"
	"errors"
	"os"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/observebase/observebase/internal/config"
	"github.com/observebase/observebase/internal/db/dbtest"
	"github.com/observebase/observebase/internal/logtest"
	"github.com/observebase/observebase/internal/workspace"
	"github.com/observebase/observebase/internal/workspacesettings"
)

func TestMain(m *testing.M) {
	os.Exit(dbtest.Main(m))
}

func loadEnv(t *testing.T, vars map[string]string) config.Config {
	t.Helper()
	base := map[string]string{
		"OBSERVEBASE_DATABASE_URL": "postgres://db/observebase",
		"OBSERVEBASE_PUBLIC_URL":   "http://localhost:8080",
	}
	for k, v := range vars {
		base[k] = v
	}
	cfg, err := config.Load(func(name string) (string, bool) { v, ok := base[name]; return v, ok })
	if err != nil {
		t.Fatal(err)
	}
	return cfg
}

func storeFor(t *testing.T, d *dbtest.Database, cfg config.Config) (*workspacesettings.Store, *logtest.Capture) {
	t.Helper()
	logger, logs := logtest.New()
	return workspacesettings.New(d.DB, logger, cfg.WorkspaceFromEnv), logs
}

func defaultCtx(t *testing.T) context.Context {
	return workspace.With(t.Context(), workspace.Default())
}

func otherWorkspace(t *testing.T, d *dbtest.Database) (context.Context, uuid.UUID) {
	t.Helper()
	w := workspace.Workspace{ID: uuid.New()}
	d.Exec(t, `INSERT INTO workspaces (id, slug, name) VALUES ($1, $2, 'B')`, w.ID, "b-"+w.ID.String()[:8])
	return workspace.With(t.Context(), w), w.ID
}

func storeRow(t *testing.T, d *dbtest.Database, workspaceID any, key, value, source string) {
	t.Helper()
	d.Exec(t, `INSERT INTO workspace_settings (workspace_id, key, value, source) VALUES ($1, $2, $3, $4)`, workspaceID, key, value, source)
}

func TestAnInstanceWithoutSettingsReadsTodaysDefaults(t *testing.T) {
	d := dbtest.New(t)
	cfg := loadEnv(t, nil)
	store, _ := storeFor(t, d, cfg)
	if err := store.SeedFromEnvironment(defaultCtx(t)); err != nil {
		t.Fatal(err)
	}
	got, err := store.For(defaultCtx(t))
	if err != nil {
		t.Fatal(err)
	}
	if got != cfg.Workspace {
		t.Errorf("got %+v, want %+v", got, cfg.Workspace)
	}
}

func TestAnUpgradedInstanceReadsItsEnvironmentValues(t *testing.T) {
	d := dbtest.New(t)
	cfg := loadEnv(t, map[string]string{
		"OBSERVEBASE_ACTIVITY_RETENTION":        "48h",
		"OBSERVEBASE_AGENT_RUN_TIMEOUT":         "20m",
		"OBSERVEBASE_AGENT_RUN_MAX_COST_USD":    "2.5",
		"OBSERVEBASE_AGENT_DAILY_MAX_COST_USD":  "40",
		"OBSERVEBASE_AGENT_RUN_MAX_MODEL_CALLS": "100",
	})
	store, _ := storeFor(t, d, cfg)
	for range 2 {
		if err := store.SeedFromEnvironment(defaultCtx(t)); err != nil {
			t.Fatal(err)
		}
	}
	got, err := store.For(defaultCtx(t))
	if err != nil {
		t.Fatal(err)
	}
	if got != cfg.Workspace {
		t.Errorf("got %+v, want %+v", got, cfg.Workspace)
	}
	if got.AgentDailyMaxCostUSD != 40 || got.ActivityRetention != 48*time.Hour {
		t.Errorf("the environment's values were not read: %+v", got)
	}
}

func TestASettingOfOneWorkspaceLeavesTheOtherAlone(t *testing.T) {
	d := dbtest.New(t)
	store, _ := storeFor(t, d, loadEnv(t, nil))
	a := defaultCtx(t)
	b, _ := otherWorkspace(t, d)
	storeRow(t, d, workspace.DefaultID, config.KeyAgentDailyMaxCostUSD, "7.5", "workspace")
	gotA, err := store.For(a)
	if err != nil {
		t.Fatal(err)
	}
	gotB, err := store.For(b)
	if err != nil {
		t.Fatal(err)
	}
	if gotA.AgentDailyMaxCostUSD != 7.5 {
		t.Errorf("workspace A daily limit = %v, want 7.5", gotA.AgentDailyMaxCostUSD)
	}
	if gotB != config.DefaultWorkspaceSettings() {
		t.Errorf("workspace B changed: %+v", gotB)
	}
}

func TestTheEnvironmentOfTheFirstWorkspaceIsNotAnotherWorkspacesDefault(t *testing.T) {
	d := dbtest.New(t)
	cfg := loadEnv(t, map[string]string{"OBSERVEBASE_AGENT_DAILY_MAX_COST_USD": "40"})
	store, _ := storeFor(t, d, cfg)
	if err := store.SeedFromEnvironment(defaultCtx(t)); err != nil {
		t.Fatal(err)
	}
	other, _ := otherWorkspace(t, d)
	got, err := store.For(other)
	if err != nil {
		t.Fatal(err)
	}
	if got.AgentDailyMaxCostUSD != 0 {
		t.Errorf("a later workspace read the first one's environment value: %v", got.AgentDailyMaxCostUSD)
	}
}

func TestAnEnvironmentValueReplacesAStoredOneAndAVariableTakenAwayLeavesTheDefault(t *testing.T) {
	d := dbtest.New(t)
	ctx := defaultCtx(t)
	storeRow(t, d, workspace.DefaultID, config.KeyAgentRunMaxModelCalls, "50", "workspace")
	storeRow(t, d, workspace.DefaultID, config.KeyActivityRetention, "96h", "workspace")
	with := loadEnv(t, map[string]string{"OBSERVEBASE_AGENT_RUN_MAX_MODEL_CALLS": "200", "OBSERVEBASE_AGENT_RUN_MAX_COST_USD": "3"})
	store, _ := storeFor(t, d, with)
	if err := store.SeedFromEnvironment(ctx); err != nil {
		t.Fatal(err)
	}
	got, err := store.For(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if got.AgentRunMaxModelCalls != 200 || got.AgentRunMaxCostUSD != 3 || got.ActivityRetention != 96*time.Hour {
		t.Errorf("after the first start: %+v", got)
	}
	without := loadEnv(t, map[string]string{"OBSERVEBASE_AGENT_RUN_MAX_MODEL_CALLS": "200"})
	store, _ = storeFor(t, d, without)
	if err := store.SeedFromEnvironment(ctx); err != nil {
		t.Fatal(err)
	}
	if got, _ = store.For(ctx); got.AgentRunMaxCostUSD != 0 || got.AgentRunMaxModelCalls != 200 || got.ActivityRetention != 96*time.Hour {
		t.Errorf("after the variable was removed: %+v", got)
	}
}

func TestAStoredKeyThisServerDoesNotKnowIsIgnored(t *testing.T) {
	d := dbtest.New(t)
	store, _ := storeFor(t, d, loadEnv(t, nil))
	storeRow(t, d, workspace.DefaultID, "from_a_newer_server", "1", "workspace")
	got, err := store.For(defaultCtx(t))
	if err != nil {
		t.Fatal(err)
	}
	if got != config.DefaultWorkspaceSettings() {
		t.Errorf("got %+v", got)
	}
}

func TestAStoredValueThatDoesNotParseFallsBackAndIsLoggedWithoutItsValue(t *testing.T) {
	d := dbtest.New(t)
	other, otherID := otherWorkspace(t, d)
	storeRow(t, d, workspace.DefaultID, config.KeyAgentRunMaxModelCalls, "many-secret", "workspace")
	storeRow(t, d, workspace.DefaultID, config.KeyAgentRunMaxCostUSD, "4", "workspace")
	storeRow(t, d, otherID, config.KeyAgentRunMaxModelCalls, "many-secret", "workspace")

	plain, logs := storeFor(t, d, loadEnv(t, nil))
	got, err := plain.For(defaultCtx(t))
	if err != nil {
		t.Fatal(err)
	}
	if got.AgentRunMaxModelCalls != 0 || got.AgentRunMaxCostUSD != 4 {
		t.Errorf("without an environment value: %+v", got)
	}
	record := logs.Find(t, "stored workspace setting ignored")
	if record["setting"] != config.KeyAgentRunMaxModelCalls || record["level"] != "WARN" {
		t.Errorf("log record = %v", record)
	}
	logs.AssertAbsent(t, "many-secret")

	given, _ := storeFor(t, d, loadEnv(t, map[string]string{"OBSERVEBASE_AGENT_RUN_MAX_MODEL_CALLS": "40"}))
	if got, _ = given.For(defaultCtx(t)); got.AgentRunMaxModelCalls != 40 {
		t.Errorf("the first workspace did not fall back to its environment value: %+v", got)
	}
	if got, _ = given.For(other); got.AgentRunMaxModelCalls != 0 {
		t.Errorf("another workspace fell back to the first one's environment value: %+v", got)
	}
}

func TestEveryWorkspaceSettingIsReadFromItsStoredRow(t *testing.T) {
	d := dbtest.New(t)
	store, _ := storeFor(t, d, loadEnv(t, nil))
	for key, value := range map[string]string{
		config.KeyActivityRetention: "30h", config.KeyAgentRunTimeout: "2m", config.KeyAgentRunMaxCostUSD: "1.5",
		config.KeyAgentDailyMaxCostUSD: "9", config.KeyAgentRunMaxModelCalls: "25", config.KeyTrashRetention: "48h",
	} {
		storeRow(t, d, workspace.DefaultID, key, value, "workspace")
	}
	want := config.WorkspaceSettings{ActivityRetention: 30 * time.Hour, TrashRetention: 48 * time.Hour, AgentRunTimeout: 2 * time.Minute, AgentRunMaxCostUSD: 1.5, AgentDailyMaxCostUSD: 9, AgentRunMaxModelCalls: 25, BuiltinAgent: true, PrivateChatResponders: config.PrivateChatResponders{ConnectedAgents: true, ServiceAccounts: true, A2AAgents: true}, Features: config.DefaultWorkspaceSettings().Features}
	got, err := store.For(defaultCtx(t))
	if err != nil || got != want {
		t.Errorf("got %+v, %v; want %+v", got, err, want)
	}
}

func TestAnInternalKeyIsNeitherListedReadNorChangedThroughSettings(t *testing.T) {
	d := dbtest.New(t)
	store, _ := storeFor(t, d, loadEnv(t, nil))
	storeRow(t, d, workspace.DefaultID, workspacesettings.EnvironmentModelListKey, `{"failure": "down"}`, "workspace")
	ctx := defaultCtx(t)
	entries, err := store.Entries(ctx)
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range entries {
		if workspacesettings.IsReservedKey(e.Key) {
			t.Errorf("the settings list shows %s", e.Key)
		}
	}
	if got, err := store.For(ctx); err != nil || got != config.DefaultWorkspaceSettings() {
		t.Errorf("settings = %+v, %v", got, err)
	}
	value := "{}"
	for _, c := range []workspacesettings.Change{{Key: workspacesettings.EnvironmentModelListKey, Value: &value}, {Key: workspacesettings.EnvironmentModelListKey}} {
		var unknown *workspacesettings.UnknownSettingError
		if _, err := store.Apply(ctx, []workspacesettings.Change{c}, nil); !errors.As(err, &unknown) {
			t.Errorf("changing %s = %v, want an unknown setting", c.Key, err)
		}
	}
	var stored string
	if err := d.SQLDB(t).QueryRowContext(t.Context(), `SELECT value FROM workspace_settings WHERE key = $1`, workspacesettings.EnvironmentModelListKey).Scan(&stored); err != nil || stored != `{"failure": "down"}` {
		t.Errorf("the stored list is %q (%v)", stored, err)
	}
}
