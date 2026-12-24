package workspacesettings_test

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/observebase/observebase/internal/config"
	"github.com/observebase/observebase/internal/db/dbtest"
	"github.com/observebase/observebase/internal/workspacesettings"
)

func text(v string) *string { return &v }

func change(ctx context.Context, store *workspacesettings.Store, changes []workspacesettings.Change) (workspacesettings.Changed, error) {
	applied, err := store.Apply(ctx, changes, nil)
	return applied.Settings, err
}

func changeLimits(ctx context.Context, store *workspacesettings.Store, changes []workspacesettings.Change) (workspacesettings.Changed, error) {
	applied, err := store.Apply(ctx, nil, changes)
	return applied.Limits, err
}

func TestAChangeInOneWorkspaceLeavesTheOtherAlone(t *testing.T) {
	d := dbtest.New(t)
	store, _ := storeFor(t, d, loadEnv(t, nil))
	a := defaultCtx(t)
	b, _ := otherWorkspace(t, d)
	done, err := change(a, store, []workspacesettings.Change{
		{Key: config.KeyAgentDailyMaxCostUSD, Value: text("12.5")},
		{Key: config.KeyActivityRetention, Value: text("48h")},
	})
	if err != nil {
		t.Fatal(err)
	}
	if len(done.Set) != 2 {
		t.Errorf("changed = %v", done.Set)
	}
	if _, err := changeLimits(a, store, []workspacesettings.Change{{Key: config.KeyLimitDatasources, Value: text("5")}}); err != nil {
		t.Fatal(err)
	}
	gotA, _ := store.For(a)
	gotB, err := store.For(b)
	if err != nil {
		t.Fatal(err)
	}
	if gotA.AgentDailyMaxCostUSD != 12.5 || gotA.ActivityRetention != 48*time.Hour || gotA.Limits.Datasources != 5 {
		t.Errorf("workspace A did not take its change: %+v", gotA)
	}
	if gotB != config.DefaultWorkspaceSettings() {
		t.Errorf("workspace B changed: %+v", gotB)
	}
	entries, err := store.Entries(b)
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range entries {
		if e.Source != workspacesettings.SourceDefault || e.Value != e.Default {
			t.Errorf("workspace B entry %s = %q from %s", e.Key, e.Value, e.Source)
		}
	}
}

func TestASettingFromTheEnvironmentIsRefusedWithItsVariable(t *testing.T) {
	d := dbtest.New(t)
	store, _ := storeFor(t, d, loadEnv(t, map[string]string{"OBSERVEBASE_AGENT_DAILY_MAX_COST_USD": "40"}))
	ctx := defaultCtx(t)
	if err := store.SeedFromEnvironment(ctx); err != nil {
		t.Fatal(err)
	}
	_, err := change(ctx, store, []workspacesettings.Change{
		{Key: config.KeyAgentRunTimeout, Value: text("30m")},
		{Key: config.KeyAgentDailyMaxCostUSD, Value: text("5")},
	})
	var refused *workspacesettings.SetByEnvironmentError
	if !errors.As(err, &refused) || refused.Environment != "OBSERVEBASE_AGENT_DAILY_MAX_COST_USD" {
		t.Fatalf("err = %v", err)
	}
	if !strings.Contains(err.Error(), "OBSERVEBASE_AGENT_DAILY_MAX_COST_USD") {
		t.Errorf("the reason does not name the variable: %v", err)
	}
	got, _ := store.For(ctx)
	if got.AgentDailyMaxCostUSD != 40 || got.AgentRunTimeout == 30*time.Minute {
		t.Errorf("a refused request changed something: %+v", got)
	}
	if _, err := change(ctx, store, []workspacesettings.Change{{Key: config.KeyAgentDailyMaxCostUSD}}); err == nil {
		t.Error("a reset of an environment setting was accepted")
	}
}

func TestAnEnvironmentSettingOnlyBindsTheFirstWorkspace(t *testing.T) {
	d := dbtest.New(t)
	store, _ := storeFor(t, d, loadEnv(t, map[string]string{"OBSERVEBASE_AGENT_DAILY_MAX_COST_USD": "40"}))
	if err := store.SeedFromEnvironment(defaultCtx(t)); err != nil {
		t.Fatal(err)
	}
	other, _ := otherWorkspace(t, d)
	if _, err := change(other, store, []workspacesettings.Change{{Key: config.KeyAgentDailyMaxCostUSD, Value: text("9")}}); err != nil {
		t.Fatalf("another workspace was refused: %v", err)
	}
	got, _ := store.For(other)
	if got.AgentDailyMaxCostUSD != 9 {
		t.Errorf("got %v", got.AgentDailyMaxCostUSD)
	}
}

func TestAResetReturnsASettingToItsDefault(t *testing.T) {
	d := dbtest.New(t)
	store, _ := storeFor(t, d, loadEnv(t, nil))
	ctx := defaultCtx(t)
	if _, err := change(ctx, store, []workspacesettings.Change{{Key: config.KeyAgentRunMaxModelCalls, Value: text("30")}}); err != nil {
		t.Fatal(err)
	}
	done, err := change(ctx, store, []workspacesettings.Change{{Key: config.KeyAgentRunMaxModelCalls}})
	if err != nil || len(done.Reset) != 1 {
		t.Fatalf("done = %+v, err = %v", done, err)
	}
	if got, _ := store.For(ctx); got != config.DefaultWorkspaceSettings() {
		t.Errorf("got %+v", got)
	}
}

func TestABadValueOrKeyChangesNothing(t *testing.T) {
	d := dbtest.New(t)
	store, _ := storeFor(t, d, loadEnv(t, nil))
	ctx := defaultCtx(t)
	cases := []struct {
		name    string
		changes []workspacesettings.Change
		target  any
	}{
		{"a value that does not parse", []workspacesettings.Change{{Key: config.KeyAgentRunMaxCostUSD, Value: text("many")}}, new(*workspacesettings.InvalidValueError)},
		{"a retention below its floor", []workspacesettings.Change{{Key: config.KeyActivityRetention, Value: text("1s")}}, new(*workspacesettings.InvalidValueError)},
		{"an unknown key", []workspacesettings.Change{{Key: "no_such", Value: text("1")}}, new(*workspacesettings.UnknownSettingError)},
		{"a limit key through the settings door", []workspacesettings.Change{{Key: config.KeyLimitDatasources, Value: text("1")}}, new(*workspacesettings.UnknownSettingError)},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			changes := append([]workspacesettings.Change{{Key: config.KeyAgentRunMaxModelCalls, Value: text("30")}}, tc.changes...)
			if _, err := change(ctx, store, changes); err == nil || !errors.As(err, tc.target) {
				t.Fatalf("err = %v", err)
			}
			if got, _ := store.For(ctx); got != config.DefaultWorkspaceSettings() {
				t.Errorf("the good change of a failed request stayed: %+v", got)
			}
		})
	}
	if _, err := change(ctx, store, nil); !errors.Is(err, workspacesettings.ErrNothingToChange) {
		t.Errorf("an empty change: %v", err)
	}
}

func TestTheDailySpendLimitCapsAndRefuses(t *testing.T) {
	d := dbtest.New(t)
	store, _ := storeFor(t, d, loadEnv(t, nil))
	ctx := defaultCtx(t)
	other, _ := otherWorkspace(t, d)
	if _, err := changeLimits(ctx, store, []workspacesettings.Change{{Key: config.KeyLimitDailySpendUSD, Value: text("100")}}); err != nil {
		t.Fatal(err)
	}
	got, _ := store.For(ctx)
	if got.AgentDailyMaxCostUSD != 100 {
		t.Errorf("an unset daily spend was not held to the limit: %v", got.AgentDailyMaxCostUSD)
	}
	if other, _ := store.For(other); other.AgentDailyMaxCostUSD != 0 {
		t.Errorf("the limit reached another workspace: %v", other.AgentDailyMaxCostUSD)
	}
	if _, err := change(ctx, store, []workspacesettings.Change{{Key: config.KeyAgentDailyMaxCostUSD, Value: text("150")}}); !errors.Is(err, workspacesettings.ErrDailySpendOverCap) {
		t.Fatalf("over the limit: %v", err)
	}
	if _, err := change(ctx, store, []workspacesettings.Change{{Key: config.KeyAgentDailyMaxCostUSD, Value: text("60")}}); err != nil {
		t.Fatal(err)
	}
	if _, err := changeLimits(ctx, store, []workspacesettings.Change{{Key: config.KeyLimitDailySpendUSD, Value: text("20")}}); err != nil {
		t.Fatal(err)
	}
	if got, _ := store.For(ctx); got.AgentDailyMaxCostUSD != 20 {
		t.Errorf("a lowered limit did not cap the setting: %v", got.AgentDailyMaxCostUSD)
	}
	if _, err := changeLimits(ctx, store, []workspacesettings.Change{{Key: config.KeyLimitDailySpendUSD}}); err != nil {
		t.Fatal(err)
	}
	if got, _ := store.For(ctx); got.AgentDailyMaxCostUSD != 60 {
		t.Errorf("removing the limit did not return the setting: %v", got.AgentDailyMaxCostUSD)
	}
}

func TestARenameChangesOnlyItsOwnWorkspace(t *testing.T) {
	d := dbtest.New(t)
	store, _ := storeFor(t, d, loadEnv(t, nil))
	a := defaultCtx(t)
	b, _ := otherWorkspace(t, d)
	if _, err := store.Rename(a, "  Platform  "); err != nil {
		t.Fatal(err)
	}
	slug, name, err := store.Name(a)
	if err != nil || name != "Platform" || slug != "default" {
		t.Errorf("A = %q %q %v", slug, name, err)
	}
	if _, name, _ := store.Name(b); name != "B" {
		t.Errorf("B was renamed to %q", name)
	}
	for _, bad := range []string{"", "   ", "two\nlines", strings.Repeat("x", workspacesettings.MaxNameRunes+1)} {
		if _, err := store.Rename(a, bad); !errors.Is(err, workspacesettings.ErrNameInvalid) {
			t.Errorf("Rename(%q) = %v", bad, err)
		}
	}
	if _, err := store.Rename(a, strings.Repeat("é", workspacesettings.MaxNameRunes)); err != nil {
		t.Errorf("a name of the largest size was refused: %v", err)
	}
}

func TestALoweredLimitDoesNotBlockAnUnrelatedChange(t *testing.T) {
	d := dbtest.New(t)
	store, _ := storeFor(t, d, loadEnv(t, nil))
	ctx := defaultCtx(t)
	if _, err := change(ctx, store, []workspacesettings.Change{{Key: config.KeyAgentDailyMaxCostUSD, Value: text("60")}}); err != nil {
		t.Fatal(err)
	}
	if _, err := changeLimits(ctx, store, []workspacesettings.Change{{Key: config.KeyLimitDailySpendUSD, Value: text("20")}}); err != nil {
		t.Fatal(err)
	}
	if _, err := change(ctx, store, []workspacesettings.Change{{Key: config.KeyAgentRunMaxModelCalls, Value: text("30")}}); err != nil {
		t.Errorf("a change that leaves the daily spend alone = %v", err)
	}
}
