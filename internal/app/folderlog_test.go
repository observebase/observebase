package app

import (
	"net/http"
	"strings"
	"testing"

	"github.com/observebase/observebase/internal/db/dbtest"
	"github.com/observebase/observebase/internal/workspace"
	"github.com/observebase/observebase/pkg/extension"
)

func TestTheServerShowsANewFolderInTheActivityLog(t *testing.T) {
	p := runPathServer(t, extension.Set{}, func(*dbtest.Database) {})
	user := p.user("pat@example.com", workspace.Default())
	if status, got, _ := p.send(sent{method: http.MethodPost, path: "/api/v1/folders", cookie: user, body: `{"title":"Payments"}`}); status != http.StatusCreated {
		t.Fatalf("create a folder = %d %s", status, got)
	}
	eventually(t, "the new folder in the activity log", nil, func() bool {
		status, got, _ := p.send(sent{path: "/api/v1/activity?type=folder.created", cookie: user})
		return status == http.StatusOK && strings.Contains(got, `"title":"Payments"`)
	})
}
