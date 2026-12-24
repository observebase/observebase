package audit_test

import (
	"bytes"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/observebase/observebase/ee/audit"
)

func TestTheCommandReadsItsSettingsFromTheSettingsFile(t *testing.T) {
	t.Parallel()
	folder := t.TempDir()
	write := func(name, content string) string {
		path := filepath.Join(folder, name)
		if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
			t.Fatal(err)
		}
		return path
	}
	key := write("public.pem", string(newKeyPair(t).public))
	both := write("both.yaml", fmt.Sprintf("database:\n  url: postgres://observebase:hunter2@127.0.0.1:1/observebase\neeAuditKeyFile: %s\n", key))
	onlyKey := write("only-key.yaml", fmt.Sprintf("eeAuditKeyFile: %s\n", key))
	for _, c := range []struct {
		name string
		vars map[string]string
		want string
	}{
		{"both in the file", map[string]string{"OBSERVEBASE_CONFIG_FILE": both}, "cannot connect to the database"},
		{"a variable over the file", map[string]string{"OBSERVEBASE_CONFIG_FILE": both, audit.KeyFileSetting: key + ".gone"}, audit.KeyFileSetting + ": the key file cannot be read"},
		{"no database anywhere", map[string]string{"OBSERVEBASE_CONFIG_FILE": onlyKey}, "set OBSERVEBASE_DATABASE_URL"},
		{"no such file", map[string]string{"OBSERVEBASE_CONFIG_FILE": both + ".gone"}, "OBSERVEBASE_CONFIG_FILE: cannot read the file"},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			var out bytes.Buffer
			code := audit.Command(t.Context(), []string{"verify"}, func(name string) (string, bool) { v, ok := c.vars[name]; return v, ok }, &out, &out)
			if code != 1 || !strings.Contains(out.String(), c.want) || strings.Contains(out.String(), "hunter2") {
				t.Errorf("exit %d, %s; want 1 and %q", code, &out, c.want)
			}
		})
	}
}
