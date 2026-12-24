package db_test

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

var bareDatabaseImports = []string{"github.com/jackc/pgx/v5/pgxpool", "github.com/jackc/pgx/v5/stdlib", "database/sql", "github.com/lib/pq"}

var bareDatabaseCalls = map[string][]string{
	"github.com/jackc/pgx/v5":                               {"Connect", "ConnectConfig", "ConnectWithOptions"},
	"github.com/jackc/pgx/v5/pgconn":                        {"Connect", "ConnectConfig", "ConnectWithOptions"},
	"github.com/observebase/observebase/internal/db/dbsqlc": {"New"},
}

var bareDatabaseAllowed = map[string]string{
	"internal/metrics/metrics.go": "names the *pgxpool.Stat type that DB.Stat returns for the pool gauges; it holds no connection",
}

var skippedTrees = []string{".git", ".claude", "web", "harness", "internal/db", "deploy/astronomy/.upstream"}

var skippedDirNames = []string{"node_modules", "testdata"}

func TestOnlyTheDatabasePackageReachesAConnection(t *testing.T) {
	t.Parallel()
	root := filepath.Join("..", "..")
	var found []string
	seenAllowed := map[string]bool{}
	err := filepath.WalkDir(root, func(path string, entry fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, _ := filepath.Rel(root, path)
		rel = filepath.ToSlash(rel)
		if entry.IsDir() {
			if slices.Contains(skippedTrees, rel) || slices.Contains(skippedDirNames, entry.Name()) {
				return filepath.SkipDir
			}
			return nil
		}
		if !strings.HasSuffix(rel, ".go") || strings.HasSuffix(rel, "_test.go") {
			return nil
		}
		uses := bareDatabaseUses(t, path)
		if len(uses) == 0 {
			return nil
		}
		if _, ok := bareDatabaseAllowed[rel]; ok {
			seenAllowed[rel] = true
			return nil
		}
		for _, use := range uses {
			found = append(found, rel+":"+use)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	for _, use := range found {
		t.Errorf("%s: only internal/db reaches a connection, so every statement runs in its workspace", use)
	}
	for file := range bareDatabaseAllowed {
		if !seenAllowed[file] {
			t.Errorf("%s is allowed but no longer reaches the pool; remove it from bareDatabaseAllowed", file)
		}
	}
}

func bareDatabaseUses(t *testing.T, path string) []string {
	t.Helper()
	fset := token.NewFileSet()
	file, err := parser.ParseFile(fset, path, nil, parser.SkipObjectResolution)
	if err != nil {
		t.Fatal(err)
	}
	var uses []string
	names := map[string]string{}
	for _, spec := range file.Imports {
		importPath, _ := strconv.Unquote(spec.Path.Value)
		if slices.Contains(bareDatabaseImports, importPath) {
			uses = append(uses, strconv.Itoa(fset.Position(spec.Pos()).Line)+" imports "+importPath)
		}
		if _, watched := bareDatabaseCalls[importPath]; watched {
			name := importPath[strings.LastIndex(importPath, "/")+1:]
			if name == "v5" {
				name = "pgx"
			}
			if spec.Name != nil {
				name = spec.Name.Name
			}
			names[name] = importPath
		}
	}
	ast.Inspect(file, func(n ast.Node) bool {
		sel, ok := n.(*ast.SelectorExpr)
		if !ok {
			return true
		}
		pkg, ok := sel.X.(*ast.Ident)
		if !ok {
			return true
		}
		if importPath, ok := names[pkg.Name]; ok && slices.Contains(bareDatabaseCalls[importPath], sel.Sel.Name) {
			uses = append(uses, strconv.Itoa(fset.Position(sel.Pos()).Line)+" calls "+pkg.Name+"."+sel.Sel.Name)
		}
		return true
	})
	return uses
}
