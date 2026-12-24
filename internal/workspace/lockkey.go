package workspace

import "context"

func Qualify(workspaceID, name string) string {
	return workspaceID + ":" + name
}

func LockKey(ctx context.Context, name string) string {
	return Qualify(Field(ctx), name)
}

func LockKeys(ctx context.Context, names []string) []string {
	keys := make([]string, len(names))
	for i, name := range names {
		keys[i] = Qualify(Field(ctx), name)
	}
	return keys
}
