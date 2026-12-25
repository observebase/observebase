package specfiles_test

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"reflect"
	"syscall"
	"testing"

	"github.com/observebase/observebase/internal/specfiles"
)

func TestAnyFolderTitleRoundTripsThroughItsDirectoryName(t *testing.T) {
	t.Parallel()
	cases := map[string]string{
		"":           "",
		"Payments":   "Payments",
		"Team/A":     "Team%2FA",
		`C:\ops`:     `C:%5Cops`,
		"100% up":    "100%25 up",
		"%2F":        "%252F",
		".hidden":    "%2Ehidden",
		"..":         "%2E.",
		"a.b":        "a.b",
		"Ops / 50%.": "Ops %2F 50%25.",
	}
	for title, dir := range cases {
		if got := specfiles.DirName(title); got != dir {
			t.Errorf("DirName(%q) = %q, want %q", title, got, dir)
		}
		if got := specfiles.FolderTitle(dir); got != title {
			t.Errorf("FolderTitle(%q) = %q, want %q", dir, got, title)
		}
	}
}

func TestFileNamesAndFoldersFollowTheLayout(t *testing.T) {
	t.Parallel()
	if got := specfiles.FileName("cpu"); got != "cpu.json" {
		t.Errorf("FileName = %q", got)
	}
	for path, folder := range map[string]string{"cpu.json": "", "Team%2FA/cpu.json": "Team/A", "a/b/cpu.json": "a"} {
		if got := specfiles.FolderOf(path); got != folder {
			t.Errorf("FolderOf(%q) = %q, want %q", path, got, folder)
		}
	}
}

func write(t *testing.T, path, body string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o750); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
}

func symlink(t *testing.T, target, link string) {
	t.Helper()
	if err := os.Symlink(target, link); err != nil {
		t.Fatal(err)
	}
}

func TestReadStaysInsideTheDirectory(t *testing.T) {
	t.Parallel()
	outside := t.TempDir()
	write(t, filepath.Join(outside, "secret.json"), "secret")
	dir := t.TempDir()
	write(t, filepath.Join(dir, "Ops", "cpu.json"), "cpu")
	symlink(t, "Ops/cpu.json", filepath.Join(dir, "relative.json"))
	symlink(t, filepath.Join(dir, "Ops", "cpu.json"), filepath.Join(dir, "absolute.json"))
	symlink(t, filepath.Join(outside, "secret.json"), filepath.Join(dir, "escape.json"))
	symlink(t, "../"+filepath.Base(outside)+"/secret.json", filepath.Join(dir, "climb.json"))
	symlink(t, filepath.Join(dir, "nowhere.json"), filepath.Join(dir, "dangling.json"))

	for _, rel := range []string{"Ops/cpu.json", "relative.json", "absolute.json"} {
		got, err := specfiles.Read(dir, rel)
		if err != nil || string(got) != "cpu" {
			t.Errorf("Read(%s) = %q, %v", rel, got, err)
		}
	}
	for _, rel := range []string{"escape.json", "climb.json"} {
		got, err := specfiles.Read(dir, rel)
		if err == nil || err.Error() != rel+": the file links outside the provisioning directory" || got != nil {
			t.Errorf("Read(%s) = %q, %v", rel, got, err)
		}
	}
	for _, rel := range []string{"missing.json", "dangling.json"} {
		if _, err := specfiles.Read(dir, rel); !errors.Is(err, fs.ErrNotExist) {
			t.Errorf("Read(%s) error = %v", rel, err)
		}
	}
	if _, err := specfiles.Read(filepath.Join(dir, "none"), "cpu.json"); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("Read in a missing directory error = %v", err)
	}
	loop := filepath.Join(t.TempDir(), "loop")
	symlink(t, loop, loop)
	if got, err := specfiles.Read(loop, "cpu.json"); err == nil || errors.Is(err, fs.ErrNotExist) || got != nil {
		t.Errorf("Read in a directory that links to itself = %q, %v", got, err)
	}
}

func TestScanListsVisibleJSONFilesWithTheirFolders(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	write(t, filepath.Join(dir, "cpu.json"), "{}")
	write(t, filepath.Join(dir, "notes.txt"), "")
	write(t, filepath.Join(dir, ".draft.json"), "{}")
	write(t, filepath.Join(dir, ".git", "config.json"), "{}")
	write(t, filepath.Join(dir, "Team%2FA", "mem.json"), "{}")
	if err := os.Mkdir(filepath.Join(dir, "folder.json"), 0o750); err != nil {
		t.Fatal(err)
	}
	symlink(t, "cpu.json", filepath.Join(dir, "Team%2FA", "link.json"))
	if err := syscall.Mkfifo(filepath.Join(dir, "pipe.json"), 0o600); err != nil {
		t.Fatal(err)
	}

	got, err := specfiles.Scan(dir)
	want := []specfiles.File{
		{Path: "Team%2FA/link.json", Folder: "Team/A"},
		{Path: "Team%2FA/mem.json", Folder: "Team/A"},
		{Path: "cpu.json", Folder: ""},
	}
	if err != nil || !reflect.DeepEqual(got, want) {
		t.Errorf("Scan = %+v, %v", got, err)
	}
	if _, err := specfiles.Scan(filepath.Join(dir, "none")); !errors.Is(err, fs.ErrNotExist) {
		t.Errorf("Scan of a missing directory error = %v", err)
	}
}

func TestScanMarkdownListsOnlyMarkdownFiles(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	write(t, filepath.Join(dir, "cpu.json"), "{}")
	write(t, filepath.Join(dir, "ops", "pool.md"), "")
	write(t, filepath.Join(dir, "acme", "cache.md"), "")
	got, err := specfiles.ScanMarkdown(dir, "acme")
	if want := []specfiles.File{{Path: "ops/pool.md", Folder: "ops"}}; err != nil || !reflect.DeepEqual(got, want) {
		t.Errorf("ScanMarkdown = %+v, %v", got, err)
	}
}

func TestScanSkipsOnlyTheTopLevelFoldersItIsToldTo(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	for _, rel := range []string{"a.json", "acme/b.json", "acme/datasources.yaml", "Ops/c.json", "Ops/acme/d.json"} {
		path := filepath.Join(dir, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(path), 0o750); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte("{}"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	paths := func(skip ...string) []string {
		files, err := specfiles.Scan(dir, skip...)
		if err != nil {
			t.Fatal(err)
		}
		var out []string
		for _, f := range files {
			out = append(out, f.Path)
		}
		return out
	}
	if got, want := paths(), []string{"Ops/acme/d.json", "Ops/c.json", "a.json", "acme/b.json"}; !reflect.DeepEqual(got, want) {
		t.Errorf("without a skip: %v", got)
	}
	if got, want := paths("acme"), []string{"Ops/acme/d.json", "Ops/c.json", "a.json"}; !reflect.DeepEqual(got, want) {
		t.Errorf("skipping acme: %v, want %v", got, want)
	}
}

func TestAWorkspaceFolderIsOneUnhiddenNameUnderTheRoot(t *testing.T) {
	t.Parallel()
	got, err := specfiles.WorkspaceDir("/srv/provision", "acme")
	if err != nil || got != filepath.Join("/srv/provision", "acme") {
		t.Errorf("got %q, %v", got, err)
	}
	for _, slug := range []string{"", ".", "..", ".hidden", "a/b", `a\b`, "../x", "a\x00b"} {
		if _, err := specfiles.WorkspaceDir("/srv/provision", slug); !errors.Is(err, specfiles.ErrUnsafeSlug) {
			t.Errorf("slug %q was accepted: %v", slug, err)
		}
	}
}
