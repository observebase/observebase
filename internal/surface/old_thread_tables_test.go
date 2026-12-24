package surface

import (
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

const droppedConversationTable = `(?:public\.)?"?(?:threads|thread_messages|thread_id_map|thread_mentions|thread_reads|chats|chat_queued_turns|evidence_pins|agent_requests|agent_request_builds)\b"?`

var (
	droppedTableUse = regexp.MustCompile(`(?is)\b(?:from|join|update|into|using)\s+` + droppedConversationTable + `|\bfrom\s[^;]{0,300}?,\s*` + droppedConversationTable)
	rawGoString     = regexp.MustCompile("(?s)`[^`]*`")
)

func TestNothingReadsOrWritesTheDroppedConversationTables(t *testing.T) {
	t.Parallel()
	check := func(where, sql string) {
		for _, match := range droppedTableUse.FindAllString(sql, -1) {
			t.Errorf("%s uses %q, but those tables are dropped: a thread is a message and its conversation, a chat is its private conversation and a run is a runs row", where, strings.Join(strings.Fields(match), " "))
		}
	}
	walk(t, filepath.Join("..", "db", "queries"), func(path string, body []byte) {
		check(path, string(body))
	})
	walk(t, filepath.Join("..", "db", "migrations"), func(path string, body []byte) {
		check(path, string(body))
	})
	for _, root := range []string{filepath.Join("..", "..", "cmd"), filepath.Join("..", "..", "pkg"), ".."} {
		walk(t, root, func(path string, body []byte) {
			if !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") || strings.Contains(path, "dbsqlc") || strings.Contains(path, filepath.Join("db", "dbtest")) {
				return
			}
			for _, literal := range rawGoString.FindAllString(string(body), -1) {
				check(path, literal)
			}
		})
	}
}

func walk(t *testing.T, root string, visit func(path string, body []byte)) {
	t.Helper()
	fsys := os.DirFS(root)
	err := fs.WalkDir(fsys, ".", func(path string, entry fs.DirEntry, err error) error {
		if err != nil || entry.IsDir() {
			return err
		}
		body, err := fs.ReadFile(fsys, path)
		if err != nil {
			return err
		}
		visit(filepath.Join(root, path), body)
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}
