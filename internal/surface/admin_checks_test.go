package surface

import (
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

var (
	adminFloor    = regexp.MustCompile(`AtLeast\((?:auth\.)?RoleAdmin\)`)
	adminEquality = regexp.MustCompile(`[!=]=\s*auth\.RoleAdmin\b|\bauth\.RoleAdmin\s*[!=]=`)
)

var adminFloorsKept = map[string]int{
	"actionrequests/service.go":     1,
	"agent/tools/folders.go":        1,
	"agent/tools/restricted.go":     1,
	"agent/tools/runfor.go":         1,
	"agentsview/agentsview.go":      2,
	"agentsview/choice.go":          2,
	"agentsview/list.go":            1,
	"agentsview/working.go":         1,
	"agentsview/runwait.go":         1,
	"alerts/verdicts.go":            1,
	"annotations/annotations.go":    1,
	"answers/page.go":               1,
	"app/adapters.go":               1,
	"auth/auditor.go":               1,
	"auth/routes.go":                1,
	"auth/service.go":               1,
	"conversations/agentchat.go":    1,
	"conversations/reactions.go":    1,
	"datasource/access.go":          2,
	"datasourceadmin/access.go":     2,
	"egress/allowlist/http.go":      1,
	"folders/audience.go":           1,
	"folders/http.go":               1,
	"folders/levels.go":             1,
	"folders/sight.go":              1,
	"folders/write.go":              1,
	"grafanaconn/lease.go":          1,
	"grafanaconn/machine.go":        1,
	"prompts/rules.go":              1,
	"revisions/asof.go":             1,
	"revisions/chats.go":            1,
	"revisions/observebase_http.go": 1,
	"revisions/runpage.go":          1,
	"revisions/spend.go":            1,
	"signals/asof.go":               1,
	"studio/a2a.go":                 2,
	"studio/admin.go":               1,
	"studio/runthreads.go":          1,
	"studio/service.go":             4,
	"users/machine.go":              1,
	"webhooks/worker.go":            1,
}

func TestEveryAdminCheckIsAFloorThatWasWeighedAgainstSuperuser(t *testing.T) {
	t.Parallel()
	found := map[string]int{}
	walk(t, "..", func(path string, body []byte) {
		if !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") || strings.Contains(path, "dbsqlc") {
			return
		}
		file := filepath.ToSlash(strings.TrimPrefix(path, ".."+string(filepath.Separator)))
		if match := adminEquality.Find(body); match != nil {
			t.Errorf("%s compares a role with RoleAdmin (%s): use AtLeast, so a Superuser passes every Admin check", file, match)
		}
		if n := len(adminFloor.FindAll(body, -1)); n > 0 {
			found[file] = n
		}
	})
	for file, n := range found {
		if kept := adminFloorsKept[file]; n != kept {
			t.Errorf("%s has %d Admin floor checks, %d are listed: decide for each new one whether an Admin keeps it or it reads someone's private chat, run, build or answer and needs Principal.Superuser, then list it", file, n, kept)
		}
	}
	for file, kept := range adminFloorsKept {
		if found[file] == 0 {
			t.Errorf("%s is listed with %d Admin floor checks and has none: drop it from the list", file, kept)
		}
	}
}
