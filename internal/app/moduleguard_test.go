package app

import (
	"go/parser"
	"go/token"
	"io/fs"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
)

const modulePath = "github.com/observebase/observebase/"

var agentModulePackages = []string{
	"internal/a2a/inbound",
	"internal/a2adispatch",
	"internal/draftbudget",
	"internal/drafthttp",
	"internal/drafts",
	"internal/harness",
	"internal/modellists",
	"internal/modelproviders",
	"internal/studio",
}

var agentModuleImportersAllowed = map[string][]string{
	"internal/app":         nil,
	"internal/agent/tools": {"internal/studio"},
}

func TestNoCorePackageImportsTheAgentModule(t *testing.T) {
	t.Parallel()
	root := filepath.Join("..", "..")
	var found []string
	for _, tree := range []string{"cmd", "internal", "pkg"} {
		err := filepath.WalkDir(filepath.Join(root, tree), func(path string, entry fs.DirEntry, err error) error {
			if err != nil {
				return err
			}
			rel, _ := filepath.Rel(root, path)
			rel = filepath.ToSlash(rel)
			if entry.IsDir() {
				if entry.Name() == "testdata" || inAgentModule(rel) {
					return filepath.SkipDir
				}
				return nil
			}
			if !strings.HasSuffix(rel, ".go") || strings.HasSuffix(rel, "_test.go") {
				return nil
			}
			file, err := parser.ParseFile(token.NewFileSet(), path, nil, parser.ImportsOnly)
			if err != nil {
				return err
			}
			allowed, listed := agentModuleImportersAllowed[filepath.ToSlash(filepath.Dir(rel))]
			for _, spec := range file.Imports {
				imported, _ := strconv.Unquote(spec.Path.Value)
				pkg, ok := strings.CutPrefix(imported, modulePath)
				if !ok || !inAgentModule(pkg) {
					continue
				}
				if listed && (allowed == nil || slices.Contains(allowed, pkg)) {
					continue
				}
				found = append(found, rel+" imports "+pkg)
			}
			return nil
		})
		if err != nil {
			t.Fatal(err)
		}
	}
	for _, use := range found {
		t.Errorf("%s: core never imports the agent module, so the server runs without it", use)
	}
}

func inAgentModule(pkg string) bool {
	for _, module := range agentModulePackages {
		if pkg == module || strings.HasPrefix(pkg, module+"/") {
			return true
		}
	}
	return false
}
