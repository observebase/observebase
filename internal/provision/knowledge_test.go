package provision_test

import (
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const poolRunbook = "---\nkind: runbook\ntitle: Pool is full\nservices: [checkout]\n---\n\nRaise the limit.\n"

func (e *env) entries(t *testing.T, where string) int {
	t.Helper()
	var n int
	if err := e.db.SQLDB(t).QueryRowContext(t.Context(), `SELECT count(*) FROM knowledge WHERE `+where).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

func (e *env) runNow(t *testing.T) string {
	t.Helper()
	rec := e.do(t, admin, http.MethodPost, "/run", nil)
	if rec.Code != http.StatusOK {
		t.Fatalf("run: %d %s", rec.Code, rec.Body)
	}
	return rec.Body.String()
}

func TestMarkdownFilesBecomeKnowledge(t *testing.T) {
	e := newEnv(t)
	e.write(t, "ops/pool.md", poolRunbook)
	e.write(t, "ops/cache.md", "---\r\nkind: lesson\r\n---\r\n# Cache stampede\r\n\r\nWarm it.\r\n")
	e.write(t, "ops/README.md", "# How we work\n")
	e.write(t, "ops/other.md", "---\nkind: note\n---\nNot ours.\n")
	e.runNow(t)
	if n := e.entries(t, `title = 'Pool is full' AND kind = 'runbook' AND body = 'Raise the limit.' AND services = '{checkout}' AND source_path = 'ops/pool.md'`); n != 1 {
		t.Errorf("the runbook was not loaded")
	}
	if n := e.entries(t, `title = 'Cache stampede' AND kind = 'lesson' AND body = 'Warm it.'`); n != 1 {
		t.Errorf("the lesson was not loaded")
	}
	if n := e.entries(t, `true`); n != 2 {
		t.Errorf("%d entries, want 2", n)
	}

	e.write(t, "ops/pool.md", strings.Replace(poolRunbook, "Raise", "Double", 1))
	if err := os.Remove(filepath.Join(e.dir, "ops", "cache.md")); err != nil {
		t.Fatal(err)
	}
	e.runNow(t)
	if n := e.entries(t, `version = 2 AND body = 'Double the limit.' AND NOT source_gone`); n != 1 {
		t.Errorf("the changed file did not change its entry")
	}
	if n := e.entries(t, `title = 'Cache stampede' AND source_gone`); n != 1 {
		t.Errorf("the entry of a removed file is not marked")
	}
	var noted int
	if err := e.db.SQLDB(t).QueryRowContext(t.Context(), `SELECT count(*) FROM activity WHERE type = 'knowledge.updated' AND data->'changed' = '["source"]'`).Scan(&noted); err != nil || noted != 1 {
		t.Errorf("a removed file left %d events, %v", noted, err)
	}
}

func TestABrokenKnowledgeFileIsReportedAndKeepsItsEntry(t *testing.T) {
	e := newEnv(t)
	e.write(t, "pool.md", poolRunbook)
	e.runNow(t)
	for _, end := range []string{"\n", ""} {
		e.write(t, "pool.md", "---\nkind: runbook\ntitle: Pool is full\n---"+end)
		if got := e.runNow(t); !strings.Contains(got, `"path":"pool.md"`) || !strings.Contains(got, "body must not be empty") {
			t.Errorf("report of a file that ends with %q = %s", end, got)
		}
	}
	e.write(t, "pool.md", "---\nkind: [\n---\ntext\n")
	if got := e.runNow(t); !strings.Contains(got, "front matter is not valid YAML") {
		t.Errorf("report = %s", got)
	}
	if n := e.entries(t, `version = 1 AND NOT source_gone`); n != 1 {
		t.Errorf("a broken file changed its entry")
	}
	e.write(t, "pool.md", poolRunbook)
	if got := e.runNow(t); !strings.Contains(got, `"errors":[]`) {
		t.Errorf("a repaired file is still reported: %s", got)
	}
}
