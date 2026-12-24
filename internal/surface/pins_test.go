package surface

import (
	"io/fs"
	"os"
	"path"
	"regexp"
	"slices"
	"strings"
	"testing"
)

var (
	imagePin   = regexp.MustCompile(`(?:^|[\s"'/])((?:postgres|prom/prometheus|clickhouse/clickhouse-server|grafana/loki|grafana/tempo|elasticsearch/elasticsearch|opensearchproject/opensearch|jaegertracing/jaeger)):([0-9v][^\s"'@]*)@sha256:[0-9a-f]{64}`)
	goVersion  = regexp.MustCompile(`(?m)^go (\S+)$`)
	goImage    = regexp.MustCompile(`golang:(\d+\.\d+\.\d+)`)
	bunImage   = regexp.MustCompile(`oven/bun:(\d+\.\d+\.\d+)`)
	bunPackage = regexp.MustCompile(`"packageManager": "bun@([^"]+)"`)
	bunTypes   = regexp.MustCompile(`"@types/bun": "([^"]+)"`)
)

func read(t *testing.T, root fs.FS, name string) string {
	t.Helper()
	body, err := fs.ReadFile(root, name)
	if err != nil {
		t.Fatal(err)
	}
	return string(body)
}

func versionsOf(t *testing.T, re *regexp.Regexp, text string) []string {
	t.Helper()
	var out []string
	for _, m := range re.FindAllStringSubmatch(text, -1) {
		out = append(out, m[1])
	}
	return out
}

func TestPinnedVersionsMoveTogether(t *testing.T) {
	t.Parallel()
	root := os.DirFS("../..")
	pins := map[string]map[string][]string{}
	err := fs.WalkDir(root, ".", func(name string, entry fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if entry.IsDir() && (entry.Name() == "node_modules" || entry.Name() == ".git" || entry.Name() == ".claude" || name == "deploy/astronomy") {
			return fs.SkipDir
		}
		if entry.IsDir() || !slices.Contains([]string{".go", ".yaml", ".py"}, path.Ext(name)) {
			return nil
		}
		body, err := fs.ReadFile(root, name)
		if err != nil {
			return err
		}
		for _, m := range imagePin.FindAllStringSubmatch(string(body), -1) {
			image, tag := m[1], m[2]
			if image == "jaegertracing/jaeger" && !strings.HasSuffix(name, "_test.go") {
				continue
			}
			if pins[image] == nil {
				pins[image] = map[string][]string{}
			}
			pins[image][tag] = append(pins[image][tag], name)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	for image, tags := range pins {
		if len(tags) > 1 {
			t.Errorf("%s is pinned at %v; bump every place together", image, tags)
		}
	}

	goPins := append(versionsOf(t, goImage, read(t, root, "Dockerfile")), versionsOf(t, goImage, read(t, root, "tools/codeserver/Dockerfile"))...)
	modules, err := fs.Glob(root, "ee/go.mod")
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range append(modules, "go.mod") {
		goPins = append(goPins, versionsOf(t, goVersion, read(t, root, name))...)
	}
	if got := slices.Compact(slices.Sorted(slices.Values(goPins))); len(got) != 1 {
		t.Errorf("go.mod and the golang images are at %v; bump them together", got)
	}

	bunPins := versionsOf(t, bunImage, read(t, root, "Dockerfile"))
	packages, err := fs.Glob(root, "ee/*/package.json")
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range append(packages, "web/package.json", "harness/package.json") {
		bunPins = append(bunPins, versionsOf(t, bunPackage, read(t, root, name))...)
	}
	bunPins = append(bunPins, versionsOf(t, bunTypes, read(t, root, "harness/package.json"))...)
	if got := slices.Compact(slices.Sorted(slices.Values(bunPins))); len(got) != 1 {
		t.Errorf("Bun, its image and @types/bun are at %v; bump them together", got)
	}
}
