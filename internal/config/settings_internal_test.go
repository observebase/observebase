package config

import (
	"bytes"
	"encoding/json"
	"flag"
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"strconv"
	"strings"
	"testing"
)

const settingsReferencePath = "../../reference/settings.json"

var update = flag.Bool("update", false, "rewrite reference/settings.json")

func TestEveryVariableHasAKeyAndEveryKeyAVariable(t *testing.T) {
	t.Parallel()
	named := variablesNamedInTheSource(t)
	keys := map[string]string{}
	for _, s := range settings {
		key := s.key()
		if got := envPrefix + envCase(strings.ReplaceAll(key, ".", "_")); got != s.env {
			t.Errorf("%s has the key %s, which reads as %s", s.env, key, got)
		}
		if other, taken := keys[key]; taken {
			t.Errorf("%s and %s share the key %s", s.env, other, key)
		}
		keys[key] = s.env
		if isSettingSection(key) || new(provisionSection).listAt(key) != nil {
			t.Errorf("%s is the key %s, which is also a section or a list", s.env, key)
		}
		if !named[s.env] {
			t.Errorf("%s is declared as a setting, but no constant names it", s.env)
		}
		delete(named, s.env)
	}
	delete(named, envConfigFile)
	for name := range named {
		t.Errorf("%s has no key; declare it in settings", name)
	}
}

func variablesNamedInTheSource(t *testing.T) map[string]bool {
	t.Helper()
	files, err := filepath.Glob("*.go")
	if err != nil {
		t.Fatal(err)
	}
	whole := regexp.MustCompile(`^` + envPrefix + `[A-Z0-9_]*[A-Z0-9]$`)
	named := map[string]bool{}
	for _, path := range files {
		if strings.HasSuffix(path, "_test.go") {
			continue
		}
		file, err := parser.ParseFile(token.NewFileSet(), path, nil, 0)
		if err != nil {
			t.Fatal(err)
		}
		ast.Inspect(file, func(n ast.Node) bool {
			if lit, ok := n.(*ast.BasicLit); ok && lit.Kind == token.STRING {
				if text, err := strconv.Unquote(lit.Value); err == nil && whole.MatchString(text) {
					named[text] = true
				}
			}
			return true
		})
	}
	return named
}

func TestEveryListedDefaultIsTheDefault(t *testing.T) {
	t.Parallel()
	oneValue := regexp.MustCompile("^`([^`]+)`$")
	base := map[string]string{envDatabaseURL: "postgres://db/observebase", envOutboundProxy: "http://proxy.corp:3128"}
	loaded := func(extra map[string]string) (cfg Config, bypass string) {
		cfg, err := Load(func(name string) (string, bool) {
			if v, ok := extra[name]; ok {
				return v, true
			}
			v, ok := base[name]
			return v, ok
		})
		if err != nil {
			t.Fatalf("Load with %v: %v", extra, err)
		}
		bypass = cfg.OutboundProxy.Bypass()
		cfg.Lookup, cfg.WorkspaceFromEnv, cfg.OutboundProxy = nil, nil, nil
		return cfg, bypass
	}
	unset, unsetBypass := loaded(nil)
	for _, s := range settings {
		listed := oneValue.FindStringSubmatch(s.def)
		harnessOwnsTheDefault := s.env == envAgentSessionRenewKiB
		if listed == nil || harnessOwnsTheDefault {
			continue
		}
		if got, bypass := loaded(map[string]string{s.env: listed[1]}); bypass != unsetBypass || !reflect.DeepEqual(got, unset) {
			t.Errorf("%s=%s is listed as the default, but differs from leaving it unset", s.env, listed[1])
		}
	}
}

type referenceSetting struct {
	Name    string `json:"name"`
	Key     string `json:"key"`
	Default string `json:"default"`
	About   string `json:"about"`
}

func referenceSettings() []referenceSetting {
	listed := make([]referenceSetting, len(settings))
	for i, s := range settings {
		about := s.about
		if s.secret {
			about += " A secret: prefer the variable to the key in the file."
		}
		listed[i] = referenceSetting{Name: s.env, Key: s.key(), Default: s.def, About: about}
	}
	return listed
}

func TestSettingsReferenceIsCurrent(t *testing.T) {
	var want bytes.Buffer
	enc := json.NewEncoder(&want)
	enc.SetEscapeHTML(false)
	enc.SetIndent("", "  ")
	if err := enc.Encode(referenceSettings()); err != nil {
		t.Fatal(err)
	}
	if *update {
		if err := os.WriteFile(settingsReferencePath, want.Bytes(), 0o600); err != nil {
			t.Fatal(err)
		}
		return
	}
	got, err := os.ReadFile(settingsReferencePath)
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(got, want.Bytes()) {
		t.Error("reference/settings.json is out of date with the settings; run make generate")
	}
}
