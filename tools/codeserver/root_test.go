package main

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
)

func write(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o750); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
}

func sparse(t *testing.T, path string, size int64) {
	t.Helper()
	write(t, path, "")
	if err := os.Truncate(path, size); err != nil {
		t.Fatal(err)
	}
}

func link(t *testing.T, target, name string) {
	t.Helper()
	if err := os.Symlink(target, name); err != nil {
		t.Fatal(err)
	}
}

func tree(t *testing.T) (*Code, string) {
	t.Helper()
	base := t.TempDir()
	dir := filepath.Join(base, "root")
	write(t, filepath.Join(base, "outside", "secret.txt"), "TOPSECRET\n")
	write(t, filepath.Join(dir, "README.md"), "hello\nworld\n")
	write(t, filepath.Join(dir, "src", "main.go"), "package main\n\nfunc main() {}\n")
	write(t, filepath.Join(dir, "src", "sub", "deep.txt"), "deep hello\n")
	write(t, filepath.Join(dir, ".git", "config"), "hello token\n")
	link(t, "src", filepath.Join(dir, "link_in"))
	link(t, "README.md", filepath.Join(dir, "file_link"))
	link(t, "..", filepath.Join(dir, "src", "sub", "up"))
	link(t, filepath.Join(base, "outside"), filepath.Join(dir, "abs_out"))
	link(t, "../outside", filepath.Join(dir, "out_link"))
	link(t, "../outside/secret.txt", filepath.Join(dir, "out_file"))
	link(t, "nope", filepath.Join(dir, "dangling"))
	root, err := NewRoot(dir)
	if err != nil {
		t.Fatal(err)
	}
	return &Code{root: root}, dir
}

func TestEscapesAreRefused(t *testing.T) {
	t.Parallel()
	code, dir := tree(t)
	ctx := context.Background()
	cases := []struct {
		path string
		want error
	}{
		{"../outside/secret.txt", errOutside},
		{"src/../../outside/secret.txt", errOutside},
		{"..", errOutside},
		{"/etc/passwd", errAbsolute},
		{filepath.Join(dir, "README.md"), errAbsolute},
		{"out_file", errOutside},
		{"out_link/secret.txt", errOutside},
		{"abs_out/secret.txt", errOutside},
		{"src/sub/up/../../../outside/secret.txt", errNotFound},
		{"README.md\x00", errInvalid},
		{".git/config", errNotFound},
		{"src/.git", errNotFound},
	}
	for _, c := range cases {
		if _, err := code.ReadFile(ctx, c.path, 1, 10); !errors.Is(err, c.want) {
			t.Errorf("ReadFile(%q) err = %v, want %v", c.path, err, c.want)
		}
		if _, err := code.Grep(ctx, "TOPSECRET|token", c.path, ""); !errors.Is(err, c.want) {
			t.Errorf("Grep(%q) err = %v, want %v", c.path, err, c.want)
		}
	}
	for _, p := range []string{"out_link", "abs_out", "../outside", "/tmp"} {
		if _, err := code.ListDir(ctx, p); err == nil {
			t.Errorf("ListDir(%q) served a directory outside the root", p)
		}
	}
	out, err := code.Grep(ctx, "TOPSECRET|token", ".", "")
	if err != nil || out != "no matches" {
		t.Errorf("Grep over the root = %q, %v", out, err)
	}
	listing, err := code.ListDir(ctx, ".")
	if err != nil || !strings.Contains(listing, "out_link\n") || strings.Contains(listing, "out_link/") {
		t.Errorf("a symlink out of the root is listed as a directory: %q", listing)
	}
}

func TestSymlinksInsideTheRoot(t *testing.T) {
	t.Parallel()
	code, _ := tree(t)
	ctx := context.Background()
	got, err := code.ReadFile(ctx, "file_link", 1, 10)
	if want := "     1\thello\n     2\tworld\n"; err != nil || got != want {
		t.Errorf("ReadFile(file_link) = %q, %v", got, err)
	}
	if got, err := code.ListDir(ctx, "link_in"); err != nil || got != "main.go\nsub/\n" {
		t.Errorf("ListDir(link_in) = %q, %v", got, err)
	}
	if got, err := code.ReadFile(ctx, "src/sub/up/main.go", 3, 1); err != nil || got != "     3\tfunc main() {}\n" {
		t.Errorf("ReadFile through an upward link = %q, %v", got, err)
	}
	want := "README.md:1: hello\n" +
		"file_link:1: hello\n" +
		"link_in/sub/deep.txt:1: deep hello\n" +
		"src/sub/deep.txt:1: deep hello\n"
	if got, err := code.Grep(ctx, "hello", ".", ""); err != nil || got != want {
		t.Errorf("Grep through links =\n%s\nwant\n%s(%v)", got, want, err)
	}
	listing, _ := code.ListDir(ctx, ".")
	if want := "README.md\nabs_out\ndangling\nfile_link\nlink_in/\nout_file\nout_link\nsrc/\n"; !strings.HasSuffix(listing, want) {
		t.Errorf("root listing = %q", listing)
	}
}

func TestRootRefusalsNameTheProblem(t *testing.T) {
	t.Parallel()
	code, dir := tree(t)
	if err := syscall.Mkfifo(filepath.Join(dir, "pipe"), 0o600); err != nil {
		t.Fatal(err)
	}
	link(t, "loop_b", filepath.Join(dir, "loop_a"))
	link(t, "loop_a", filepath.Join(dir, "loop_b"))
	ctx := context.Background()
	cases := []struct {
		call func() error
		want string
	}{
		{func() error { _, err := code.ReadFile(ctx, "src", 1, 1); return err }, "is a directory; use list_dir"},
		{func() error { _, err := code.ReadFile(ctx, "pipe", 1, 1); return err }, "not a regular file"},
		{func() error { _, err := code.ListDir(ctx, "README.md"); return err }, "not a directory"},
		{func() error { _, err := code.ReadFile(ctx, "README.md/x", 1, 1); return err }, "not a directory"},
		{func() error { _, err := code.ReadFile(ctx, "loop_a", 1, 1); return err }, "path is not valid"},
		{func() error { _, err := code.root.Lstat("../x"); return err }, "path is outside the root"},
		{func() error { _, err := code.root.Lstat("/x"); return err }, "path must be relative to the root"},
		{func() error { _, err := code.root.Stat("a\x00"); return err }, "path is not valid"},
		{func() error { _, err := code.root.ReadDir("/"); return err }, "path must be relative to the root"},
		{func() error { _, _, err := code.root.OpenRegular("/"); return err }, "path must be relative to the root"},
	}
	for i, c := range cases {
		if err := c.call(); err == nil || err.Error() != c.want {
			t.Errorf("case %d: err = %v, want %q", i, err, c.want)
		}
	}
	if got, err := code.Grep(ctx, "x", "pipe", ""); err != nil || got != "no matches" {
		t.Errorf("Grep(pipe) = %q, %v", got, err)
	}
	if info, err := code.root.Lstat("dangling"); err != nil || info.Mode()&os.ModeSymlink == 0 {
		t.Errorf("Lstat(dangling) = %v, %v", info, err)
	}
	if _, err := NewRoot(filepath.Join(dir, "missing")); err == nil || !strings.HasPrefix(err.Error(), "open root: ") {
		t.Errorf("NewRoot(missing) err = %v", err)
	}
	if err := fsRefusal(os.ErrPermission); !errors.Is(err, errDenied) {
		t.Errorf("permission err = %v", err)
	}
	other := errors.New("io")
	if err := fsRefusal(other); !errors.Is(err, other) {
		t.Errorf("other err = %v", err)
	}
}

func TestARelativeRootIsRefusedWhenTheWorkingDirectoryIsGone(t *testing.T) {
	gone := filepath.Join(t.TempDir(), "gone")
	if err := os.Mkdir(gone, 0o750); err != nil {
		t.Fatal(err)
	}
	t.Chdir(gone)
	if err := os.Remove(gone); err != nil {
		t.Fatal(err)
	}
	_, err := NewRoot("src")
	if err == nil || !strings.HasPrefix(err.Error(), "resolve root: ") && !strings.HasPrefix(err.Error(), "open root: ") {
		t.Errorf("NewRoot = %v", err)
	}
}
