package workspacesettings_test

import (
	"slices"
	"testing"

	"github.com/observebase/observebase/internal/config"
	"github.com/observebase/observebase/internal/workspacesettings"
)

func TestOnlyAReservedKeyIsReservedAndNoSettingIsOne(t *testing.T) {
	for _, key := range []string{workspacesettings.EnvironmentModelListKey, workspacesettings.StarterImportKey} {
		if !workspacesettings.IsReservedKey(key) {
			t.Errorf("the key %s is not reserved", key)
		}
	}
	if workspacesettings.IsReservedKey("model_list.other") || workspacesettings.IsReservedKey("starter_other") || workspacesettings.IsReservedKey("") {
		t.Error("a key that is not reserved reads as reserved")
	}
	for _, info := range config.WorkspaceSettingInfos() {
		if workspacesettings.IsReservedKey(info.Key) {
			t.Errorf("the setting %s is reserved", info.Key)
		}
	}
	for _, key := range config.WorkspaceLimitKeys() {
		if workspacesettings.IsReservedKey(key) {
			t.Errorf("the limit %s is reserved", key)
		}
	}
}

func TestTheReservedKeysAreACopy(t *testing.T) {
	keys := workspacesettings.ReservedKeys()
	keys[0] = "changed"
	if !slices.Contains(workspacesettings.ReservedKeys(), workspacesettings.EnvironmentModelListKey) {
		t.Error("a caller changed the reserved keys")
	}
}
