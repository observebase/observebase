package workspacesettings

import "slices"

const (
	EnvironmentModelListKey = "model_list.environment"
	StarterImportKey        = "starter_import"
	DefaultModelKey         = "default_model"
)

var reservedKeys = []string{EnvironmentModelListKey, StarterImportKey, DefaultModelKey}

func ReservedKeys() []string { return slices.Clone(reservedKeys) }

func IsReservedKey(key string) bool { return slices.Contains(reservedKeys, key) }
