package surface

import (
	"errors"
	"io/fs"
	"maps"
	"os"
	"path"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/observebase/observebase/pkg/docsite"
)

const webDocsPath = "web/src/lib/docs.ts"

var docsAddress = regexp.MustCompile(`docs\.observebase\.com|github\.com/observebase/observebase/(?:blob|tree)/`)

func productSources(t *testing.T, root fs.FS) []string {
	t.Helper()
	var sources []string
	for _, dir := range []string{"cmd", "internal", "pkg", "web/src", "harness/src", "ee"} {
		err := fs.WalkDir(root, dir, func(name string, entry fs.DirEntry, err error) error {
			if name == "ee" && errors.Is(err, fs.ErrNotExist) {
				return nil
			}
			if err != nil {
				return err
			}
			if entry.IsDir() && slices.Contains([]string{"testdata", "node_modules"}, entry.Name()) {
				return fs.SkipDir
			}
			written := slices.Contains([]string{".go", ".ts", ".tsx"}, path.Ext(name)) && !strings.HasSuffix(name, ".gen.ts")
			if written && !strings.HasSuffix(name, "_test.go") && !strings.Contains(path.Base(name), ".test.") {
				sources = append(sources, name)
			}
			return nil
		})
		if err != nil {
			t.Fatal(err)
		}
	}
	return sources
}

const docsLinksPath = "../../reference/docs-links.txt"

var docsLinks = []*regexp.Regexp{
	regexp.MustCompile(regexp.QuoteMeta(docsite.URL) + `/([a-z0-9/-]+(?:#[a-z0-9-]+)?)`),
	regexp.MustCompile(`docsite\.Page\("([^"]+)"`),
	regexp.MustCompile(`docsPageUrl\(\s*"([^"]+)"`),
	regexp.MustCompile(`\bdocs="([^"]+)"`),
}

func linkedDocsPages(t *testing.T, root fs.FS) string {
	t.Helper()
	files := productSources(t, root)
	for _, pattern := range []string{"*.md", ".github/*.md", ".github/ISSUE_TEMPLATE/*", "api/*.yaml", "api/paths/*.yaml", "benchmarks/*.md", "deploy/*/*.md", "deploy/helm/observebase/*", "harness/README.md", "install.sh"} {
		found, err := fs.Glob(root, pattern)
		if err != nil {
			t.Fatal(err)
		}
		files = append(files, found...)
	}
	pages := map[string]bool{}
	for _, name := range files {
		if info, err := fs.Stat(root, name); err != nil || info.IsDir() || name == "CHANGELOG.md" {
			continue
		}
		text := read(t, root, name)
		for _, link := range docsLinks {
			for _, match := range link.FindAllStringSubmatch(text, -1) {
				page, anchor, _ := strings.Cut(match[1], "#")
				page = strings.TrimSuffix(page, "/")
				if anchor != "" {
					page += "#" + anchor
				}
				pages[page] = true
			}
		}
	}
	return strings.Join(slices.Sorted(maps.Keys(pages)), "\n") + "\n"
}

func TestDocsLinksReferenceIsCurrent(t *testing.T) {
	want := linkedDocsPages(t, os.DirFS("../.."))
	if *update {
		if err := os.WriteFile(docsLinksPath, []byte(want), 0o600); err != nil {
			t.Fatal(err)
		}
		return
	}
	got, err := os.ReadFile(docsLinksPath)
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != want {
		t.Error("reference/docs-links.txt does not list the docs pages this repository links to; run make generate")
	}
}

func TestEveryDocsLinkGoesThroughOneBaseURL(t *testing.T) {
	t.Parallel()
	root := os.DirFS("../..")
	if !strings.Contains(read(t, root, webDocsPath), `export const docsUrl = "`+docsite.URL+`"`) {
		t.Errorf("%s names another docs address than pkg/docsite, %s", webDocsPath, docsite.URL)
	}
	for _, name := range productSources(t, root) {
		if name != webDocsPath && name != "pkg/docsite/docsite.go" && docsAddress.MatchString(read(t, root, name)) {
			t.Errorf("%s writes the address of the docs; use docsite.Page or docsPageUrl", name)
		}
	}
}
