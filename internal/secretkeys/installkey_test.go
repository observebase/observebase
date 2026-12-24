package secretkeys

import (
	"encoding/hex"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/google/uuid"

	"github.com/observebase/observebase/internal/db/dbtest"
	"github.com/observebase/observebase/internal/logtest"
	"github.com/observebase/observebase/internal/sealed"
)

var someID = uuidOf(uuid.New())

func keptKey(t *testing.T, dir string) string {
	t.Helper()
	raw, err := fs.ReadFile(os.DirFS(dir), "secret-key")
	if err != nil {
		t.Fatal(err)
	}
	return string(raw)
}

func openIn(t *testing.T, d *dbtest.Database, configured sealed.Key, dir string) (*Keyring, *logtest.Capture, error) {
	t.Helper()
	logger, logs := logtest.New()
	ring, err := Open(defaultCtx(t), d.DB, configured, dir, logger)
	return ring, logs, err
}

func refusedOpen(t *testing.T, d *dbtest.Database, dir string, want ...string) {
	t.Helper()
	ring, _, err := openIn(t, d, nil, dir)
	var refused *InstallKeyError
	if ring != nil || !errors.As(err, &refused) {
		t.Fatalf("Open = %v, %v; want it refused", ring, err)
	}
	for _, part := range want {
		if !strings.Contains(refused.Error(), part) {
			t.Errorf("refusal %q does not say %q", refused, part)
		}
	}
}

func activeKeys(t *testing.T, d *dbtest.Database) string {
	t.Helper()
	var n string
	if err := d.SQLDB(t).QueryRowContext(t.Context(), `SELECT string_agg(version || state, ',' ORDER BY version) FROM workspace_secret_keys`).Scan(&n); err != nil {
		t.Fatal(err)
	}
	return n
}

func TestTheFirstStartKeepsAKeyThatLaterStartsReuse(t *testing.T) {
	t.Parallel()
	d := dbtest.New(t)
	dir := filepath.Join(t.TempDir(), "made", "here")
	path := filepath.Join(dir, "secret-key")
	ring, logs, err := openIn(t, d, nil, dir)
	if err != nil {
		t.Fatal(err)
	}
	raw := keptKey(t, dir)
	written := strings.TrimSpace(raw)
	if key, err := hex.DecodeString(written); err != nil || len(key) != 32 {
		t.Errorf("the file holds %d bytes, %v", len(key), err)
	}
	for name, want := range map[string]fs.FileMode{path: 0o600, dir: 0o700} {
		if info, err := os.Stat(name); err != nil || info.Mode().Perm() != want {
			t.Errorf("%s = %v, %v; want mode %o", name, info.Mode(), err, want)
		}
	}
	if !strings.Contains(logs.String(), path) {
		t.Errorf("the log does not name the file: %s", logs)
	}
	logs.AssertAbsent(t, written)

	box, err := ring.Seal(defaultCtx(t), sealed.PurposeDatasourceSecrets, someID, []byte("hunter2"))
	if err != nil {
		t.Fatal(err)
	}
	again, _, err := openIn(t, d, nil, dir)
	if err != nil {
		t.Fatal(err)
	}
	if plain, err := again.Open(defaultCtx(t), sealed.PurposeDatasourceSecrets, someID, box); err != nil || string(plain) != "hunter2" {
		t.Errorf("after a restart = %q, %v", plain, err)
	}
	if keptKey(t, dir) != raw {
		t.Error("a restart changed the key file")
	}
	if keys := activeKeys(t, d); keys != "1active" {
		t.Errorf("workspace keys = %s", keys)
	}
}

func TestAMissingOrDifferentKeyIsNeverReplaced(t *testing.T) {
	t.Parallel()
	d := dbtest.New(t)
	dir := t.TempDir()
	if _, _, err := openIn(t, d, nil, dir); err != nil {
		t.Fatal(err)
	}
	empty := t.TempDir()
	refusedOpen(t, d, empty, filepath.Join(empty, "secret-key"), "OBSERVEBASE_SECRET_KEY", "OBSERVEBASE_DATA_DIR")
	if _, err := os.Stat(filepath.Join(empty, "secret-key")); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("the refused server left a key behind: %v", err)
	}

	other := t.TempDir()
	if _, _, err := openIn(t, dbtest.New(t), nil, other); err != nil {
		t.Fatal(err)
	}
	refusedOpen(t, d, other, "sealed with another key", filepath.Join(other, "secret-key"))
	if keys := activeKeys(t, d); keys != "1active" {
		t.Errorf("the refused servers changed the workspace keys: %s", keys)
	}
	if _, _, err := openIn(t, d, nil, dir); err != nil {
		t.Errorf("the first server no longer starts: %v", err)
	}
}

func TestAConfiguredKeyLeavesTheDataFolderAlone(t *testing.T) {
	t.Parallel()
	dir := filepath.Join(t.TempDir(), "unused")
	if _, _, err := openIn(t, dbtest.New(t), installKey, dir); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(dir); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("the data folder was touched: %v", err)
	}
}

func TestServersStartedTogetherAgreeOnOneKey(t *testing.T) {
	t.Parallel()
	d := dbtest.New(t)
	shared := t.TempDir()
	dirs := []string{shared, shared, shared, t.TempDir(), t.TempDir()}
	errs := make([]error, len(dirs))
	var wg sync.WaitGroup
	for i, dir := range dirs {
		wg.Go(func() { _, _, errs[i] = openIn(t, d, nil, dir) })
	}
	wg.Wait()
	started := map[string]bool{}
	for i, err := range errs {
		var refused *InstallKeyError
		if err == nil {
			started[dirs[i]] = true
		} else if !errors.As(err, &refused) {
			t.Errorf("server %d: %v", i, err)
		}
	}
	if keys := activeKeys(t, d); len(started) != 1 || keys != "1active" {
		t.Errorf("%d folders hold a key in use and the workspace keys are %s, want one of each", len(started), keys)
	}
}

func TestAKeyFileThatCannotBeTrustedIsRefused(t *testing.T) {
	t.Parallel()
	d := dbtest.New(t)
	good := strings.Repeat("ab", 32)
	for _, tc := range []struct {
		name, content string
		mode          fs.FileMode
		want          string
	}{
		{"readable by everyone", good, 0o644, "chmod 600"},
		{"cut short", good[:20], 0o600, "at least 32 bytes"},
		{"empty", "", 0o600, "at least 32 bytes"},
		{"not hex", strings.Repeat("zz", 32), 0o600, "at least 32 bytes"},
	} {
		dir := t.TempDir()
		path := filepath.Join(dir, "secret-key")
		if err := os.WriteFile(path, []byte(tc.content), tc.mode); err != nil {
			t.Fatal(err)
		}
		refusedOpen(t, d, dir, tc.want, path)
		if keptKey(t, dir) != tc.content {
			t.Errorf("%s: the file was rewritten", tc.name)
		}
	}

	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "secret-key"), []byte(good+"\n"), 0o640); err != nil { //nolint:gosec // a group-readable key is the case under test
		t.Fatal(err)
	}
	if _, _, err := openIn(t, d, nil, dir); err != nil {
		t.Errorf("a key its group can read, as a mounted volume leaves it: %v", err)
	}
}

func TestAFolderThatCannotKeepAKeyStopsTheStart(t *testing.T) {
	t.Parallel()
	d := dbtest.New(t)
	locked := t.TempDir()
	if err := os.Chmod(locked, 0o500); err != nil { //nolint:gosec // a folder nobody can write to is the case under test
		t.Fatal(err)
	}
	refusedOpen(t, d, locked, "OBSERVEBASE_DATA_DIR", "OBSERVEBASE_SECRET_KEY")
	file := filepath.Join(t.TempDir(), "file")
	if err := os.WriteFile(file, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	refusedOpen(t, d, file, "secret key")
	folder := t.TempDir()
	if err := os.Mkdir(filepath.Join(folder, "secret-key"), 0o700); err != nil {
		t.Fatal(err)
	}
	refusedOpen(t, d, folder, "cannot be read")
}

func TestOpenReportsADatabaseFailure(t *testing.T) {
	t.Parallel()
	d := dbtest.New(t)
	d.Exec(t, `ALTER TABLE workspace_secret_keys RENAME TO gone`)
	dir := t.TempDir()
	var refused *InstallKeyError
	if _, _, err := openIn(t, d, nil, dir); err == nil || errors.As(err, &refused) {
		t.Errorf("err = %v, want the database's own failure", err)
	}
	if left, _ := os.ReadDir(dir); len(left) != 0 {
		t.Errorf("a key was kept without a database to tie it to: %v", left)
	}
}
