package server

import (
	"net/http"
	"strings"
	"testing"

	"github.com/observebase/observebase/api"
)

func TestEveryWorkspaceOperationDocumentsNotFound(t *testing.T) {
	t.Parallel()
	doc, err := api.Load(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	for path, item := range doc.Paths.Map() {
		for method, op := range item.Operations() {
			scope, marked := op.Extensions[scopeExtension]
			if marked && scope != installScopeValue {
				t.Errorf("%s %s: %s is %v, want %q", method, path, scopeExtension, scope, installScopeValue)
			}
			if strings.HasPrefix(path, "/auth/") && !installScope(op) {
				t.Errorf("%s %s: a sign-in operation is not marked %s: %s", method, path, scopeExtension, installScopeValue)
			}
			if !installScope(op) && op.Responses.Status(http.StatusNotFound) == nil {
				t.Errorf("%s %s answers 404 under a workspace's base and must document it", method, path)
			}
		}
	}
}
