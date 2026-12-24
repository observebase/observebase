package surface

import (
	"os"
	"regexp"
	"slices"
	"strings"
	"testing"
)

func queriesIn(t *testing.T, file string) map[string]string {
	t.Helper()
	queries := map[string]string{}
	for _, query := range strings.Split(read(t, os.DirFS("../db/queries"), file), "-- name: ")[1:] {
		name, text, _ := strings.Cut(query, " ")
		queries[name] = text
	}
	return queries
}

func TestEveryActivityScanReadsTheHorizonInItsOwnSnapshot(t *testing.T) {
	t.Parallel()
	var scans []string
	for _, file := range []string{"activity.sql", "inbox.sql"} {
		for name, text := range queriesIn(t, file) {
			if !strings.Contains(text, "FROM activity a\n") {
				continue
			}
			scans = append(scans, name)
			if !strings.Contains(text, "a.xid < log_position(pg_snapshot_xmin(pg_current_snapshot()))") {
				t.Errorf("%s scans the activity log without the horizon in the same statement, so it can skip a row that commits late", name)
			}
		}
	}
	slices.Sort(scans)
	if want := []string{"ActivityFoldersBetween", "ActivityHead", "InboxUnreadCount", "ListActivity", "ListActivityAfter", "ListInbox"}; !slices.Equal(scans, want) {
		t.Errorf("the scans are %v, want %v", scans, want)
	}
}

func TestAnActivityInsertLocksNoOwnerRow(t *testing.T) {
	t.Parallel()
	text := queriesIn(t, "activity.sql")["InsertActivity"]
	if text == "" || regexp.MustCompile(`(?i)\bFOR\s+(NO\s+KEY\s+UPDATE|UPDATE|SHARE|KEY\s+SHARE)\b`).MatchString(text) {
		t.Error("a row lock on the owner deadlocks with a delete, which holds that row and cascades into rows an appender holds")
	}
}

func TestEverySearchVectorIsSpelledAsItsIndex(t *testing.T) {
	t.Parallel()
	vector := regexp.MustCompile(`\w+_search_vector\([^()]*\)`)
	alias := regexp.MustCompile(`\b\w+\.`)
	indexed := map[string]bool{}
	for _, m := range regexp.MustCompile(`CREATE INDEX .* USING gin \((\w+_search_vector\([^()]*\))\)`).FindAllStringSubmatch(read(t, os.DirFS("../db/migrations"), "00001_baseline.sql"), -1) {
		indexed[m[1]] = true
	}
	for _, file := range []string{"search.sql", "existing.sql"} {
		used := vector.FindAllString(read(t, os.DirFS("../db/queries"), file), -1)
		if len(used) == 0 {
			t.Errorf("%s uses no search vector", file)
		}
		for _, call := range used {
			if !indexed[alias.ReplaceAllString(call, "")] {
				t.Errorf("%s: %s is not spelled as an index expression, so the search reads the whole table", file, call)
			}
		}
	}
}
