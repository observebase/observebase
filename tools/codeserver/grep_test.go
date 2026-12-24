package main

import (
	"context"
	"errors"
	"fmt"
	"path/filepath"
	"strings"
	"testing"
)

func TestGrepFiltersByGlobAndPath(t *testing.T) {
	t.Parallel()
	code, _ := flat(t, map[string]string{
		"main.go":       "// TODO root\n",
		"a/b.go":        "x\n// TODO nested\n",
		"a/b/c/d.go":    "// TODO deep\n",
		"a/notes.txt":   "TODO text\n",
		"a/bin.go":      "TODO\x00\n",
		"docs/guide.md": "todo lower\n",
	})
	ctx := context.Background()
	cases := []struct {
		pattern, path, glob, want string
	}{
		{"TODO", ".", "*.go", "a/b/c/d.go:1: // TODO deep\na/b.go:2: // TODO nested\nmain.go:1: // TODO root\n"},
		{"TODO", ".", "a/**/*.go", "a/b/c/d.go:1: // TODO deep\na/b.go:2: // TODO nested\n"},
		{"TODO", ".", "**/c/*.go", "a/b/c/d.go:1: // TODO deep\n"},
		{"TODO", ".", "a/*.go", "a/b.go:2: // TODO nested\n"},
		{"TODO", "a", "*.txt", "a/notes.txt:1: TODO text\n"},
		{"(?i)todo", "docs/guide.md", "", "docs/guide.md:1: todo lower\n"},
		{"TODO", "docs", "", "no matches"},
		{"TODO", "a/b.go", "*.md", "no matches"},
	}
	for _, c := range cases {
		if got, err := code.Grep(ctx, c.pattern, c.path, c.glob); err != nil || got != c.want {
			t.Errorf("Grep(%q, %q, %q) = %q, %v\nwant %q", c.pattern, c.path, c.glob, got, err, c.want)
		}
	}
	refusals := []struct{ pattern, glob, want string }{
		{"(", "", "pattern is not a valid regular expression"},
		{"x", "[", "glob is not valid"},
		{"x", "a**/b", "glob: ** must be a whole path segment, as in **/*.go"},
	}
	for _, c := range refusals {
		if _, err := code.Grep(ctx, c.pattern, ".", c.glob); err == nil || err.Error() != c.want {
			t.Errorf("Grep(%q, glob %q) err = %v", c.pattern, c.glob, err)
		}
	}
	if _, err := code.Grep(ctx, "x", "missing", ""); err == nil || !strings.HasPrefix(err.Error(), `not found: "missing"`) {
		t.Errorf("missing path err = %v", err)
	}
	canceled, cancel := context.WithCancel(ctx)
	cancel()
	if _, err := code.Grep(canceled, "x", ".", ""); !errors.Is(err, context.Canceled) {
		t.Errorf("canceled grep err = %v", err)
	}
	if _, err := code.Grep(canceled, "x", "main.go", ""); !errors.Is(err, context.Canceled) {
		t.Errorf("canceled file grep err = %v", err)
	}
}

func TestGrepStopsAtItsLimitsAndSkipsHugeFiles(t *testing.T) {
	t.Parallel()
	code, dir := flat(t, map[string]string{
		"many.txt": strings.Repeat("hit\n", maxGrepMatches+5),
		"wide.txt": strings.Repeat("hit "+strings.Repeat("w", 400)+"\n", 100),
		"long.txt": "hit " + strings.Repeat("z", 400) + "\n",
		"full.txt": "hit" + strings.Repeat("f", 64<<10-3),
	})
	sparse(t, filepath.Join(dir, "huge.txt"), maxGrepFile+1)
	ctx := context.Background()

	got, err := code.Grep(ctx, "hit", "many.txt", "")
	if err != nil || strings.Count(got, "\n") != maxGrepMatches || !strings.HasSuffix(got, fmt.Sprintf("\n[cut: stopped after %d matches; narrow the pattern, path or glob]", maxGrepMatches)) {
		t.Errorf("many: %d lines, ends %q", strings.Count(got, "\n"), got[len(got)-80:])
	}
	if walked, err := code.Grep(ctx, "hit", ".", "many.txt"); err != nil || walked != got {
		t.Errorf("many through the walk: %d lines, %v", strings.Count(walked, "\n"), err)
	}
	got, _ = code.Grep(ctx, "hit", "wide.txt", "")
	if len(got) > maxGrepBytes+100 || !strings.Contains(got, "[cut: stopped after") {
		t.Errorf("wide: %d bytes", len(got))
	}
	if got, _ := code.Grep(ctx, "hit", "long.txt", ""); got != "long.txt:1: hit "+strings.Repeat("z", maxMatchText-4)+"...\n" {
		t.Errorf("long match = %q", got)
	}
	if got, _ := code.Grep(ctx, "hit", "full.txt", ""); got != "full.txt:1: hit"+strings.Repeat("f", maxMatchText-3)+"...\n" {
		t.Errorf("a line filling the read buffer = %q", got)
	}
	if got, _ := code.Grep(ctx, "nothing", ".", ""); got != fmt.Sprintf("no matches\n[1 files over %d bytes were not searched]", maxGrepFile) {
		t.Errorf("skipped = %q", got)
	}
}

func TestGrepWalksALinkCycleOnce(t *testing.T) {
	t.Parallel()
	code, dir := flat(t, map[string]string{"a/x.txt": "hit\n"})
	link(t, "..", filepath.Join(dir, "a", "up"))
	if got, err := code.Grep(context.Background(), "hit", ".", ""); err != nil || got != "a/x.txt:1: hit\n" {
		t.Errorf("Grep = %q, %v", got, err)
	}
}

func TestDeepTreesStopAtTheWalkDepth(t *testing.T) {
	t.Parallel()
	deep := strings.Repeat("d/", maxWalkDepth+2) + "x.txt"
	code, _ := flat(t, map[string]string{deep: "hit\n", "d/y.txt": "hit\n"})
	if got, err := code.Grep(context.Background(), "hit", ".", ""); err != nil || got != "d/y.txt:1: hit\n" {
		t.Errorf("Grep = %q, %v", got, err)
	}
}
