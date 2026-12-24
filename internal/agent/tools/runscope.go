package tools

import (
	"context"
	"fmt"
	"slices"
	"strings"

	"github.com/observebase/observebase/internal/datasource"
)

const CodeOutOfScopeDatasource = "out_of_scope_datasource"

func (run Run) readsDatasource(uid string) bool {
	return len(run.Datasources) == 0 || slices.Contains(run.Datasources, uid)
}

func datasourceScopeRefusal(ctx context.Context, uid string) (Result, bool) {
	run, ok := RunFrom(ctx)
	if !ok || run.readsDatasource(uid) {
		return Result{}, false
	}
	return toolError(CodeOutOfScopeDatasource, fmt.Sprintf("datasource %q is outside this run's scope: the user limited it to %s; read only those, and say in the answer when the question needs another", clip(uid, maxStepNameBytes), strings.Join(run.Datasources, ", "))), true
}

func inRunScope[T any](ctx context.Context, items []T, uid func(T) string) []T {
	run, ok := RunFrom(ctx)
	if !ok || len(run.Datasources) == 0 {
		return items
	}
	return slices.DeleteFunc(items, func(item T) bool { return !run.readsDatasource(uid(item)) })
}

func statusUID(s datasource.Status) string { return s.UID }

func instanceUID(inst datasource.Instance) string { return inst.UID }
