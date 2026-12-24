package surface

import (
	"go/ast"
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

var forbiddenImports = []struct{ within, never string }{
	{"internal/revisions", "internal/dashboards"},
	{"internal/revisions", "internal/answers"},
	{"internal/revisions", "internal/observations"},
	{"internal/revisions", "internal/conversations"},
	{"internal/revisions", "internal/transcript"},
	{"internal/dashboards", "internal/conversations"},
	{"internal/observations", "internal/conversations"},
	{"internal/annotations", "internal/conversations"},
	{"internal/studio", "internal/conversations"},
	{"internal/conversations", "internal/transcript"},
	{"internal/conversations", "internal/answers"},
	{"internal/search", "internal/answers"},
	{"internal/auth", "internal/mcpauth"},
	{"internal/public", "internal/queryproxy/proxyhttp"},
	{"pkg/grafana", "internal"},
	{"internal/a2a", "internal/runs"},
	{"internal/a2a", "internal/conversations"},
	{"internal/a2a", "internal/revisions"},
}

var subjectImporters = []string{"internal/revisions", "internal/dashboards", "internal/observations", "internal/annotations", "internal/studio"}

var conversationLeaves = []string{"internal/conversations/subject", "internal/conversations/place"}

var networkAndDatabase = []string{"net", "net/http", "database/sql"}

var mcpGoUsers = map[string][]string{
	"github.com/mark3labs/mcp-go/server": {"internal/server/mcp", "internal/mcpauth", "tools/codeserver"},
	"github.com/mark3labs/mcp-go/client": {"internal/inboundmcp"},
}

const a2aGo = "github.com/a2aproject/a2a-go/"

var builtInAgentModule = []string{
	"internal/harness", "internal/drafts", "internal/drafthttp", "internal/draftbudget", "internal/modellists", "internal/modelproviders",
}

func subjectMayImport(imported string) bool {
	first, _, _ := strings.Cut(imported, "/")
	return !strings.Contains(first, ".") || strings.HasPrefix(imported, "github.com/jackc/pgx/v5") || imported == modulePath+"internal/db/dbsqlc"
}

func underDir(dir, root string) bool {
	return dir == root || strings.HasPrefix(dir, root+"/")
}

func TestPackagesKeepTheirImportBoundaries(t *testing.T) {
	t.Parallel()
	root := filepath.Join("..", "..")
	for _, tree := range []string{"cmd", "internal", "pkg", "tools"} {
		err := filepath.WalkDir(filepath.Join(root, tree), func(path string, entry fs.DirEntry, err error) error {
			if err != nil || entry.IsDir() || !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
				return err
			}
			rel, _ := filepath.Rel(root, path)
			dir := filepath.ToSlash(filepath.Dir(rel))
			file, err := parser.ParseFile(token.NewFileSet(), path, nil, parser.ImportsOnly)
			if err != nil {
				return err
			}
			for _, spec := range file.Imports {
				imported, _ := strconv.Unquote(spec.Path.Value)
				for _, rule := range forbiddenImports {
					target := strings.TrimPrefix(imported, modulePath)
					if underDir(dir, rule.within) && underDir(target, rule.never) && (!slices.Contains(subjectImporters, rule.within) || !slices.ContainsFunc(conversationLeaves, func(leaf string) bool { return underDir(target, leaf) })) {
						t.Errorf("%s imports %s, but %s never imports it", rel, imported, rule.within)
					}
				}
				inModule := slices.ContainsFunc(builtInAgentModule, func(module string) bool { return underDir(dir, module) })
				for _, module := range builtInAgentModule {
					if underDir(strings.TrimPrefix(imported, modulePath), module) && !inModule && !underDir(dir, "internal/app") {
						t.Errorf("%s imports %s, which only the module itself and internal/app may: the built-in agent is an install switch", rel, imported)
					}
				}
				if underDir(dir, "internal/conversations/place") && strings.Contains(strings.SplitN(imported, "/", 2)[0], ".") {
					t.Errorf("%s imports %s, but the placement rule is pure and imports only the standard library", rel, imported)
				}
				if underDir(dir, "internal/conversations/subject") && !subjectMayImport(imported) {
					t.Errorf("%s imports %s, but the subject locks import only the standard library, pgx and internal/db/dbsqlc", rel, imported)
				}
				if underDir(dir, "pkg/grafana") && slices.Contains(networkAndDatabase, imported) {
					t.Errorf("%s imports %s, but pkg/grafana is pure: no network, no database", rel, imported)
				}
				if strings.HasPrefix(imported, a2aGo) && !underDir(dir, "internal/a2a") {
					t.Errorf("%s imports %s, which only internal/a2a may", rel, imported)
				}
				if allowed, ok := mcpGoUsers[imported]; ok && !slices.ContainsFunc(allowed, func(d string) bool { return underDir(dir, d) }) {
					t.Errorf("%s imports %s, which only %v may", rel, imported, allowed)
				}
			}
			return nil
		})
		if err != nil {
			t.Fatal(err)
		}
	}
}

var conversationLocks = []string{
	"LockDashboardKeyShare", "LockDashboardKeyShareSkipLocked", "LockObservationKeyShare", "LockObservationKeyShareSkipLocked",
	"LockAnnotationKeyShare", "LockProposalKeyShare", "LockConversation", "LockThreadRootMessage",
}

func callersOf(t *testing.T, names []string, allowed ...string) []string {
	t.Helper()
	var found []string
	root := filepath.Join("..", "..", "internal")
	err := filepath.WalkDir(root, func(path string, entry fs.DirEntry, err error) error {
		if err != nil || entry.IsDir() || !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
			return err
		}
		rel, _ := filepath.Rel(filepath.Join("..", ".."), path)
		rel = filepath.ToSlash(rel)
		if underDir(rel, "internal/db/dbsqlc") || slices.ContainsFunc(allowed, func(a string) bool { return underDir(rel, a) }) {
			return nil
		}
		file, err := parser.ParseFile(token.NewFileSet(), path, nil, 0)
		if err != nil {
			return err
		}
		ast.Inspect(file, func(n ast.Node) bool {
			if selector, ok := n.(*ast.SelectorExpr); ok && slices.Contains(names, selector.Sel.Name) {
				found = append(found, rel+" calls "+selector.Sel.Name)
			}
			return true
		})
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return found
}

func TestOnlyTheLockOrderTakesConversationLocks(t *testing.T) {
	t.Parallel()
	for _, call := range callersOf(t, conversationLocks, "internal/conversations/subject") {
		t.Errorf("%s, but only internal/conversations/subject takes conversation locks, in one order", call)
	}
}

var listeningHarnessChecks = []string{"internal/drafts", "internal/modellists", "internal/modelproviders", "internal/agent/tools"}

func TestTheCapabilityIsTheOnlyBuiltInCheck(t *testing.T) {
	t.Parallel()
	root := filepath.Join("..", "..", "internal")
	err := filepath.WalkDir(root, func(path string, entry fs.DirEntry, err error) error {
		if err != nil || entry.IsDir() || !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
			return err
		}
		rel, _ := filepath.Rel(filepath.Join("..", ".."), path)
		dir := filepath.ToSlash(filepath.Dir(rel))
		file, err := parser.ParseFile(token.NewFileSet(), path, nil, 0)
		if err != nil {
			return err
		}
		listening := slices.ContainsFunc(listeningHarnessChecks, func(allowed string) bool { return underDir(dir, allowed) })
		ast.Inspect(file, func(n ast.Node) bool {
			switch n := n.(type) {
			case *ast.FuncDecl:
				if dir == "internal/revisions" && n.Recv != nil && n.Name.Name == "Available" {
					t.Errorf("%s declares Available on a revisions type; the built-in agent is read through BuiltIn(ctx)", rel)
				}
			case *ast.SelectorExpr:
				if dir == "internal/revisions" && n.Sel.Name == "builtIn" && filepath.Base(rel) != "service.go" && filepath.Base(rel) != "revisions.go" {
					t.Errorf("%s reads the built-in capability directly; call BuiltIn(ctx)", rel)
				}
			case *ast.CallExpr:
				if selector, ok := n.Fun.(*ast.SelectorExpr); ok && selector.Sel.Name == "Available" && !listening {
					t.Errorf("%s calls Available(); only a queue the harness listens on has one, and the built-in agent is read through BuiltIn(ctx)", rel)
				}
			}
			return true
		})
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}
