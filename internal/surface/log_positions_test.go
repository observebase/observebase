package surface

import (
	"io/fs"
	"os"
	"path"
	"regexp"
	"slices"
	"strings"
	"testing"
	"testing/fstest"
)

var (
	counterRead        = regexp.MustCompile(`(?i)\b(pg_current_xact_id|pg_snapshot_xmin|pg_snapshot_xmax)\b`)
	wrappedCounterRead = regexp.MustCompile(`(?i)\blog_position\(\s*(pg_current_xact_id|pg_snapshot_xmin|pg_snapshot_xmax)\b`)
)

func filesReadingTheRawCounter(root fs.FS) ([]string, error) {
	var found []string
	for _, tree := range []string{"internal", "ee", "pkg", "cmd"} {
		if _, err := fs.Stat(root, tree); err != nil {
			if tree == "ee" && os.IsNotExist(err) {
				continue
			}
			return nil, err
		}
		err := fs.WalkDir(root, tree, func(name string, entry fs.DirEntry, err error) error {
			if err != nil {
				return err
			}
			if entry.IsDir() {
				if slices.Contains([]string{"dbsqlc", "migrations", "node_modules"}, entry.Name()) {
					return fs.SkipDir
				}
				return nil
			}
			if !slices.Contains([]string{".go", ".sql"}, path.Ext(name)) || strings.HasSuffix(name, "_test.go") {
				return nil
			}
			source, err := fs.ReadFile(root, name)
			if err != nil {
				return err
			}
			if counterRead.Match(wrappedCounterRead.ReplaceAll(source, nil)) {
				found = append(found, name)
			}
			return nil
		})
		if err != nil {
			return nil, err
		}
	}
	return found, nil
}

func TestEveryReadOfTheTransactionCounterIsALogPosition(t *testing.T) {
	t.Parallel()
	found, err := filesReadingTheRawCounter(os.DirFS("../.."))
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range found {
		t.Errorf("%s reads the raw transaction counter, which hides new events after a backup is restored; wrap it, as in log_position(pg_snapshot_xmin(pg_current_snapshot()))", name)
	}
}

func TestAnUnwrappedReadOfTheTransactionCounterIsFound(t *testing.T) {
	t.Parallel()
	file := func(source string) *fstest.MapFile { return &fstest.MapFile{Data: []byte(source)} }
	const raw = "xid < pg_snapshot_xmin(pg_current_snapshot())"
	const wrapped = "xid < log_position(pg_snapshot_xmin(pg_current_snapshot()))"
	root := fstest.MapFS{
		"internal/raw.go":                file(raw),
		"internal/both.sql":              file(wrapped + " AND " + raw),
		"internal/wrapped.sql":           file(wrapped),
		"internal/lines.sql":             file("log_position(\n  pg_current_xact_id())"),
		"internal/raw_test.go":           file(raw),
		"internal/db/dbsqlc/raw.sql.go":  file(raw),
		"internal/db/migrations/raw.sql": file(raw),
		"ee/audit/record.go":             file("SELECT PG_SNAPSHOT_XMAX(pg_current_snapshot()) <= $1"),
		"pkg/shifted.go":                 file("log_position(1 + pg_current_xact_id())"),
		"cmd/other.go":                   file("old_log_position(pg_current_xact_id())"),
	}
	want := []string{"internal/both.sql", "internal/raw.go", "ee/audit/record.go", "pkg/shifted.go", "cmd/other.go"}
	if got, err := filesReadingTheRawCounter(root); err != nil || !slices.Equal(got, want) {
		t.Errorf("found %v, %v, want %v", got, err, want)
	}
	for name := range root {
		if strings.HasPrefix(name, "ee/") {
			delete(root, name)
		}
	}
	if _, err := filesReadingTheRawCounter(root); err != nil {
		t.Errorf("without ee: %v", err)
	}
}
