package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func flat(t *testing.T, files map[string]string) (*Code, string) {
	t.Helper()
	dir := t.TempDir()
	for name, content := range files {
		write(t, filepath.Join(dir, name), content)
	}
	root, err := NewRoot(dir)
	if err != nil {
		t.Fatal(err)
	}
	return &Code{root: root}, dir
}

func numbered(n int) string {
	var b strings.Builder
	for i := 1; i <= n; i++ {
		fmt.Fprintf(&b, "line %d\n", i)
	}
	return b.String()
}

func TestReadFileShowsAWindowOfNumberedLines(t *testing.T) {
	t.Parallel()
	long := strings.Repeat("x", maxLineBytes+10)
	code, dir := flat(t, map[string]string{
		"five.txt":   numbered(5),
		"empty.txt":  "",
		"bin.dat":    "abc\x00def",
		"long.txt":   long + "\nshort\r\n" + "bad \xff\n",
		"many.txt":   numbered(maxReadLines + 5),
		"wide.txt":   strings.Repeat(strings.Repeat("w", 4000)+"\n", 20),
		"nonl.txt":   "a\nb",
		"buffer.txt": strings.Repeat("b", 64<<10),
		"over.txt":   strings.Repeat("o", 64<<10+10) + "\nnext\n",
		"sub/x.txt":  "x",
		"other.txt":  "",
	})
	sparse(t, filepath.Join(dir, "huge.txt"), maxReadFile+1)
	ctx := context.Background()
	cases := []struct {
		path          string
		offset, limit int
		want          string
	}{
		{"five.txt", 2, 2, "     2\tline 2\n     3\tline 3\n[cut: line limit reached; continue with offset=4]\n"},
		{"five.txt", 0, 0, "     1\tline 1\n     2\tline 2\n     3\tline 3\n     4\tline 4\n     5\tline 5\n"},
		{"five.txt", 9, 1, "(no lines at offset 9; the file has 5)"},
		{"empty.txt", 1, 10, "(empty file)"},
		{"nonl.txt", 2, 10, "     2\tb\n"},
		{"buffer.txt", 1, 10, "     1\t" + strings.Repeat("b", maxLineBytes) + lineCutMarker + "\n"},
		{"over.txt", 1, 10, "     1\t" + strings.Repeat("o", maxLineBytes) + lineCutMarker + "\n     2\tnext\n"},
		{"long.txt", 1, 3, "     1\t" + strings.Repeat("x", maxLineBytes) + lineCutMarker + "\n     2\tshort\n     3\tbad \ufffd\n"},
	}
	for _, c := range cases {
		if got, err := code.ReadFile(ctx, c.path, c.offset, c.limit); err != nil || got != c.want {
			t.Errorf("ReadFile(%s, %d, %d) = %q, %v", c.path, c.offset, c.limit, got, err)
		}
	}
	got, _ := code.ReadFile(ctx, "many.txt", 1, maxReadLines+100)
	if !strings.HasSuffix(got, fmt.Sprintf("[cut: line limit reached; continue with offset=%d]\n", maxReadLines+1)) {
		t.Errorf("many lines end %q", got[len(got)-60:])
	}
	got, _ = code.ReadFile(ctx, "wide.txt", 1, 100)
	if !strings.HasSuffix(got, "[cut: size limit reached; continue with offset=17]\n") {
		t.Errorf("wide file ends %q", got[len(got)-60:])
	}
	refusals := map[string]string{
		"bin.dat":  "binary file",
		"huge.txt": fmt.Sprintf("file is over %d bytes; find the part you need with grep", maxReadFile),
	}
	for p, want := range refusals {
		if _, err := code.ReadFile(ctx, p, 1, 1); err == nil || err.Error() != want {
			t.Errorf("ReadFile(%s) err = %v", p, err)
		}
	}
	canceled, cancel := context.WithCancel(ctx)
	cancel()
	if _, err := code.ReadFile(canceled, "five.txt", 1, 1); !errors.Is(err, context.Canceled) {
		t.Errorf("canceled read err = %v", err)
	}
}

func TestAMissingPathNamesWhatIsThere(t *testing.T) {
	t.Parallel()
	code, dir := flat(t, map[string]string{
		"src/main.go":   "",
		"src/manual.md": "",
		"src/zeta.go":   "",
		"src/api/a.go":  "",
		"docs/x.md":     "",
		"empty/.keep":   "",
	})
	if err := os.Remove(filepath.Join(dir, "empty", ".keep")); err != nil {
		t.Fatal(err)
	}
	link(t, "gone", filepath.Join(dir, "src", "broken"))
	ctx := context.Background()
	cases := map[string]string{
		"src/mian.go":         `not found: "src/mian.go"; src has: main.go, manual.md, api/, broken, zeta.go`,
		"src/nope/deeper/x":   `not found: "src/nope/deeper/x"; src has: api/, broken, main.go, manual.md, zeta.go`,
		"nothing":             `not found: "nothing"; the root has: docs/, empty/, src/`,
		"empty/x":             `not found: "empty/x"; empty is empty`,
		"src/broken":          `not found: "src/broken"; "broken" in src is a symlink whose target does not exist`,
		"src/broken/x":        `not found: "src/broken/x"; "broken" in src is a symlink whose target does not exist`,
		"./src/../nothing.md": `not found: "nothing.md"; the root has: docs/, empty/, src/`,
	}
	for p, want := range cases {
		_, err := code.ReadFile(ctx, p, 1, 1)
		if err == nil || err.Error() != want || !errors.Is(err, errNotFound) {
			t.Errorf("ReadFile(%q) err = %v\nwant %s", p, err, want)
		}
	}
	canceled, cancel := context.WithCancel(ctx)
	cancel()
	if _, err := code.ListDir(canceled, "nothing"); !errors.Is(err, context.Canceled) {
		t.Errorf("canceled hint err = %v", err)
	}
}

func TestLongListingsAndHintsAreCut(t *testing.T) {
	t.Parallel()
	files := map[string]string{}
	for i := range maxHintScan {
		files[fmt.Sprintf("big/f%04d", i)] = ""
	}
	for i := range maxHintNames + 3 {
		files[fmt.Sprintf("mid/g%02d", i)] = ""
	}
	code, _ := flat(t, files)
	ctx := context.Background()
	got, err := code.ListDir(ctx, "big")
	lines := strings.Split(strings.TrimSuffix(got, "\n"), "\n")
	if err != nil || len(lines) != maxListEntries+1 || lines[maxListEntries] != fmt.Sprintf("[cut: %d of %d entries shown; use grep with a glob to find the rest]", maxListEntries, maxHintScan) {
		t.Errorf("ListDir(big) has %d lines ending %q", len(lines), lines[len(lines)-1])
	}
	if _, err := code.ListDir(ctx, "big/x"); err == nil || !strings.HasSuffix(err.Error(), "f0039, and more") {
		t.Errorf("hint in a full directory = %v", err)
	}
	if _, err := code.ListDir(ctx, "mid/x"); err == nil || !strings.HasSuffix(err.Error(), "g39, and 3 more") {
		t.Errorf("hint in a long directory = %v", err)
	}
	if got, err := code.ListDir(ctx, "."); err != nil || got != "big/\nmid/\n" {
		t.Errorf("ListDir(.) = %q, %v", got, err)
	}
	empty, _ := flat(t, nil)
	if got, err := empty.ListDir(ctx, "."); err != nil || got != "(empty directory)" {
		t.Errorf("empty root = %q, %v", got, err)
	}
}

func TestClipKeepsWholeRunes(t *testing.T) {
	t.Parallel()
	cases := []struct {
		in    string
		limit int
		want  string
	}{
		{"short", 10, "short"},
		{"abcdef", 3, "abc..."},
		{"a\u00e9b", 2, "a..."},
	}
	for _, c := range cases {
		if got := clip(c.in, c.limit); got != c.want {
			t.Errorf("clip(%q, %d) = %q, want %q", c.in, c.limit, got, c.want)
		}
	}
}

func TestAListingNeverNamesTheGitDirectory(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	code, _ := flat(t, map[string]string{".git/HEAD": "ref", "a.go": "", "sub/.git/HEAD": "ref"})
	for dir, want := range map[string]string{".": "a.go\nsub/\n", "sub": "(empty directory)"} {
		if got, err := code.ListDir(ctx, dir); err != nil || got != want {
			t.Errorf("ListDir(%s) = %q, %v; want %q", dir, got, err, want)
		}
	}
}
