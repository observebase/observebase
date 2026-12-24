package surface

import (
	"bufio"
	"encoding/json"
	"io/fs"
	"maps"
	"os"
	"path"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/goccy/go-yaml"
)

type dependencyReason struct {
	UsedFor     string `yaml:"used_for"`
	KeptBecause string `yaml:"kept_because"`
}

var (
	tomlTable      = regexp.MustCompile(`^\[([^\]]+)\]\s*$`)
	tomlArrayStart = regexp.MustCompile(`^([A-Za-z0-9_-]+)\s*=\s*\[`)
	quoted         = regexp.MustCompile(`"([^"]+)"`)
	pythonName     = regexp.MustCompile(`^[A-Za-z0-9._-]+`)
)

func TestEveryDependencyHasAReason(t *testing.T) {
	t.Parallel()
	root := os.DirFS("../..")
	enterprise, err := fs.Glob(root, "ee/dependencies.yaml")
	if err != nil {
		t.Fatal(err)
	}
	reasons := map[string]map[string]dependencyReason{}
	for _, name := range append(enterprise, "dependencies.yaml") {
		var given map[string]map[string]dependencyReason
		if err := yaml.UnmarshalWithOptions([]byte(read(t, root, name)), &given, yaml.Strict(), yaml.DisallowUnknownField()); err != nil {
			t.Fatal(err)
		}
		maps.Copy(reasons, given)
	}
	listed := directDependencies(t, root)
	for _, manifest := range slices.Sorted(maps.Keys(listed)) {
		for _, dependency := range listed[manifest] {
			reason, ok := reasons[manifest][dependency]
			switch {
			case !ok:
				t.Errorf("%s lists %s; give its reason in dependencies.yaml (ee/dependencies.yaml for Enterprise code) under %s", manifest, dependency, manifest)
			case strings.TrimSpace(reason.UsedFor) == "" || strings.TrimSpace(reason.KeptBecause) == "":
				t.Errorf("dependencies.yaml needs both used_for and kept_because for %s in %s", dependency, manifest)
			}
		}
	}
	for _, manifest := range slices.Sorted(maps.Keys(reasons)) {
		for _, dependency := range slices.Sorted(maps.Keys(reasons[manifest])) {
			if !slices.Contains(listed[manifest], dependency) {
				t.Errorf("dependencies.yaml gives a reason for %s in %s, which that manifest does not list", dependency, manifest)
			}
		}
	}
}

func directDependencies(t *testing.T, root fs.FS) map[string][]string {
	t.Helper()
	out := map[string][]string{}
	err := fs.WalkDir(root, ".", func(name string, entry fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if entry.IsDir() {
			if name != "." && (entry.Name() == "node_modules" || strings.HasPrefix(entry.Name(), ".")) {
				return fs.SkipDir
			}
			return nil
		}
		var parse func(string) []string
		switch path.Base(name) {
		case "go.mod":
			parse = goModDependencies
		case "package.json":
			parse = func(body string) []string { return packageJSONDependencies(t, name, body) }
		case "pyproject.toml":
			parse = pyprojectDependencies
		default:
			return nil
		}
		body, err := fs.ReadFile(root, name)
		if err != nil {
			return err
		}
		out[name] = parse(string(body))
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return out
}

func goModDependencies(body string) []string {
	var out []string
	block := ""
	scanner := bufio.NewScanner(strings.NewReader(body))
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		fields := strings.Fields(line)
		switch {
		case line == ")":
			block = ""
		case len(fields) == 2 && fields[1] == "(":
			block = fields[0]
		case block == "require" && !strings.HasSuffix(line, "// indirect") && len(fields) >= 2:
			out = append(out, fields[0])
		case block == "tool" && len(fields) == 1:
			out = append(out, fields[0])
		case len(fields) >= 3 && fields[0] == "require" && !strings.HasSuffix(line, "// indirect"):
			out = append(out, fields[1])
		case len(fields) == 2 && fields[0] == "tool":
			out = append(out, fields[1])
		}
	}
	return out
}

func packageJSONDependencies(t *testing.T, name, body string) []string {
	t.Helper()
	var manifest map[string]json.RawMessage
	if err := json.Unmarshal([]byte(body), &manifest); err != nil {
		t.Fatalf("%s: %v", name, err)
	}
	var out []string
	for _, section := range []string{"dependencies", "devDependencies", "optionalDependencies", "peerDependencies", "overrides"} {
		raw, ok := manifest[section]
		if !ok {
			continue
		}
		var listed map[string]json.RawMessage
		if err := json.Unmarshal(raw, &listed); err != nil {
			t.Fatalf("%s %s: %v", name, section, err)
		}
		out = slices.AppendSeq(out, maps.Keys(listed))
	}
	slices.Sort(out)
	return slices.Compact(out)
}

func pyprojectDependencies(body string) []string {
	var out []string
	table, inArray := "", false
	for line := range strings.Lines(body) {
		line = strings.TrimSpace(withoutTOMLComment(line))
		if m := tomlTable.FindStringSubmatch(line); m != nil {
			table, inArray = m[1], false
			continue
		}
		if m := tomlArrayStart.FindStringSubmatch(line); m != nil {
			inArray = isDependencyArray(table, m[1])
			line = line[len(m[0]):]
		}
		if !inArray {
			continue
		}
		for _, m := range quoted.FindAllStringSubmatch(line, -1) {
			out = append(out, pythonName.FindString(m[1]))
		}
		if strings.Contains(quoted.ReplaceAllString(line, ""), "]") {
			inArray = false
		}
	}
	return out
}

func isDependencyArray(table, key string) bool {
	switch table {
	case "dependency-groups", "project.optional-dependencies":
		return true
	case "project":
		return key == "dependencies"
	case "build-system":
		return key == "requires"
	}
	return false
}

func withoutTOMLComment(line string) string {
	inString := false
	for i, r := range line {
		switch {
		case r == '"':
			inString = !inString
		case r == '#' && !inString:
			return line[:i]
		}
	}
	return line
}

func TestPyprojectDependenciesReadEveryEntryOfAnArray(t *testing.T) {
	t.Parallel()
	cases := map[string]struct {
		body string
		want []string
	}{
		"extras before the next entry": {
			body: "[project]\ndependencies = [\n    \"harbor[modal]==0.24.0\",\n    \"httpx==0.28.1\",\n]\n",
			want: []string{"harbor", "httpx"},
		},
		"a bracket in a comment": {
			body: "[project]\ndependencies = [\n    \"harbor==0.24.0\", # see [docs]\n    \"httpx==0.28.1\",\n]\n",
			want: []string{"harbor", "httpx"},
		},
		"a quoted string in a comment": {
			body: "[project]\ndependencies = [\"harbor==0.24.0\"] # not \"httpx\"\n",
			want: []string{"harbor"},
		},
		"every dependency section and nothing else": {
			body: "[build-system]\nrequires = [\"hatchling==1.33.0\"]\n\n[project]\nname = \"x\"\ndependencies = [\"harbor==0.24.0\"]\n\n[project.optional-dependencies] # extras\nmodal = [\"modal==1.0.0\"]\n\n[dependency-groups]\ndev = [\n    \"pytest==9.2.0\",\n]\n\n[tool.pytest.ini_options]\ntestpaths = [\"tests\"]\n",
			want: []string{"hatchling", "harbor", "modal", "pytest"},
		},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			if got := pyprojectDependencies(c.body); !slices.Equal(got, c.want) {
				t.Errorf("got %q, want %q", got, c.want)
			}
		})
	}
}

func TestPackageJSONDependenciesReadEverySection(t *testing.T) {
	t.Parallel()
	body := `{
		"name": "x",
		"dependencies": {"react": "19.3.1", "zod": "4.6.7"},
		"devDependencies": {"vite": "8.4.0"},
		"optionalDependencies": {"fsevents": "2.3.3"},
		"peerDependencies": {"react": "19.3.1"},
		"overrides": {"hono": "4.13.16", "foo": {"bar": "1.0.0"}}
	}`
	want := []string{"foo", "fsevents", "hono", "react", "vite", "zod"}
	if got := packageJSONDependencies(t, "package.json", body); !slices.Equal(got, want) {
		t.Errorf("got %q, want %q", got, want)
	}
}
