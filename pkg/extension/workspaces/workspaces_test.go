package workspaces_test

import (
	"testing"

	"github.com/observebase/observebase/pkg/extension/workspaces"
)

func TestAContextNamesTheWorkspaceItIsIn(t *testing.T) {
	t.Parallel()
	if id, ok := workspaces.IDFrom(t.Context()); ok {
		t.Errorf("a context in no workspace names %s", id)
	}
	if id, ok := workspaces.IDFrom(workspaces.In(t.Context(), workspaces.First)); !ok || id != workspaces.First {
		t.Errorf("IDFrom = %s, %t, want %s", id, ok, workspaces.First)
	}
}
