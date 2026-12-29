package db_test

import (
	"io/fs"
	"os"
	"regexp"
	"slices"
	"strings"
	"testing"
)

var readsTheTrash = map[string]string{
	"LockRunsOfDeletedDashboards": "a trashed dashboard can come back, so its runs go on",
	"SetChatSubjectDashboard":     "a trashed dashboard can come back to its chat",
	"NextRCARevision":             "numbers revisions across the trash so a number is never reused",
	"ShareRunTargets":             "locks a run's subjects, trashed or not, before a write",
	"ObservationIsAdminsOnly":     "a run keeps the confinement of its observation, trashed or not",
	"GetRunWrites":                "confinement fails closed: a trashed subject's folder still confines a run",
	"InsertActivity":              "an entry keeps the folder of a subject it records, trashed or not",
	"DeleteFolderIfEmpty":         "the trash keeps its folder from being deleted",
	"FolderHasContents":           "the trash keeps its folder from being deleted",
	"InsertImport":                "a trashed dashboard keeps its Grafana uid",
	"DashboardFolderFacts":        "reads the live dashboard or the trashed one, as its caller asks",
	"LockTrashedDashboard":        "reads the trash",
	"ExpiredTrashedDashboards":    "reads the trash",
	"TrashedObservation":          "reads the trash",
	"LockTrashedObservation":      "reads the trash",
	"ExpiredTrashedObservations":  "reads the trash",
	"LockTrashedRCA":              "reads the trash",
	"TrashedRCAByRevision":        "reads the trash",
	"TrashedRCA":                  "reads the trash",
	"ExpiredTrashedRCAs":          "reads the trash",
	"ListTrash":                   "reads the trash",
	"CountTrash":                  "reads the trash",
}

var (
	queryName     = regexp.MustCompile(`(?m)^-- name: (\w+)`)
	trashableRead = regexp.MustCompile(`(?i)(DELETE\s+)?\b(?:FROM|JOIN)\s+(dashboards|observations|observation_rcas)\b(?:\s+(?:AS\s+)?(\w+))?`)
	notAnAlias    = map[string]bool{"where": true, "on": true, "join": true, "left": true, "inner": true, "cross": true, "order": true, "group": true, "using": true, "limit": true, "for": true, "union": true, "returning": true, "set": true, "window": true}
)

func TestEveryQueryHidesTheTrashOrIsListed(t *testing.T) {
	t.Parallel()
	queries := os.DirFS("queries")
	files, err := fs.Glob(queries, "*.sql")
	if err != nil || len(files) == 0 {
		t.Fatalf("list queries: %v (%d files)", err, len(files))
	}
	var seen []string
	for _, file := range files {
		raw, err := fs.ReadFile(queries, file)
		if err != nil {
			t.Fatal(err)
		}
		for _, query := range strings.Split(string(raw), "-- name: ")[1:] {
			name := queryName.FindStringSubmatch("-- name: " + query)[1]
			for _, read := range unhiddenTrashReads(query) {
				seen = append(seen, name)
				if _, listed := readsTheTrash[name]; !listed {
					t.Errorf("%s (%s) reads %s without %s.deleted_at IS NULL: read live_%s or list it in readsTheTrash with a reason", name, file, read.table, read.alias, read.table)
				}
			}
		}
	}
	for name := range readsTheTrash {
		if !slices.Contains(seen, name) {
			t.Errorf("readsTheTrash lists %s, which no longer reads a trashed table unfiltered", name)
		}
	}
}

type trashRead struct{ table, alias string }

func unhiddenTrashReads(query string) []trashRead {
	var out []trashRead
	for _, m := range trashableRead.FindAllStringSubmatch(query, -1) {
		if m[1] != "" {
			continue
		}
		alias := m[3]
		if alias == "" || notAnAlias[strings.ToLower(alias)] {
			alias = m[2]
		}
		if !strings.Contains(query, alias+".deleted_at IS NULL") {
			out = append(out, trashRead{table: m[2], alias: alias})
		}
	}
	return out
}

func TestTheTrashGuardCatchesAnUnfilteredRead(t *testing.T) {
	t.Parallel()
	cases := map[string]int{
		"SELECT * FROM dashboards WHERE id = @id;":                                       1,
		"SELECT o.id FROM runs r LEFT JOIN observations o ON o.id = r.observation_id":    1,
		"SELECT d.id FROM dashboards d WHERE d.id = @id AND d.deleted_at IS NULL":        0,
		"SELECT d.id FROM live_dashboards d JOIN live_observation_rcas r ON r.id = d.id": 0,
		"DELETE FROM observations WHERE id = @id":                                        0,
		"SELECT * FROM observation_rcas WHERE observation_rcas.deleted_at IS NULL":       0,
	}
	for query, want := range cases {
		if got := len(unhiddenTrashReads(query)); got != want {
			t.Errorf("unhiddenTrashReads(%q) found %d reads, want %d", query, got, want)
		}
	}
}
