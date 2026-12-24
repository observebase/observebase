package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
)

var (
	npmProjects = []string{"web", "ee/web", "harness"}
	// Vite and its bundler write their own helper code into every web build.
	bundlers = []string{"vite", "rolldown"}
	// These packages publish no license file; the named package of the same repository carries it.
	textFrom  = map[string]string{"@ai-sdk/provider-utils": "@ai-sdk/provider"}
	cssImport = regexp.MustCompile(`@import\s+"((?:@[^/"]+/)?[^./"][^/"]*)`)
)

type manifest struct {
	Name                 string            `json:"name"`
	Version              string            `json:"version"`
	License              any               `json:"license"`
	PackageManager       string            `json:"packageManager"`
	Dependencies         map[string]string `json:"dependencies"`
	OptionalDependencies map[string]string `json:"optionalDependencies"`
}

type npmTree struct {
	project string
	found   map[string]pkg
}

func npmPackages(root string) ([]pkg, error) {
	var pkgs []pkg
	var problems []error
	for _, name := range npmProjects {
		project := filepath.Join(root, name)
		own, err := readManifest(project)
		if errors.Is(err, os.ErrNotExist) {
			continue
		}
		if err != nil {
			return nil, err
		}
		tree := npmTree{project: project, found: map[string]pkg{}}
		problems = append(problems, tree.addAll(project, own))
		styles, err := styleImports(filepath.Join(project, "src"))
		if err != nil {
			return nil, err
		}
		if len(styles) > 0 {
			styles = append(styles, bundlers...)
		}
		for _, name := range styles {
			_, err := tree.add(project, name)
			problems = append(problems, err)
		}
		pkgs = slices.AppendSeq(pkgs, maps.Values(tree.found))
	}
	return pkgs, errors.Join(problems...)
}

func (t npmTree) addAll(from string, m manifest) error {
	var problems []error
	for _, name := range slices.Sorted(maps.Keys(m.Dependencies)) {
		problems = append(problems, t.addWithDependencies(from, name))
	}
	for _, name := range slices.Sorted(maps.Keys(m.OptionalDependencies)) {
		if t.find(from, name) != "" {
			problems = append(problems, t.addWithDependencies(from, name))
		}
	}
	return errors.Join(problems...)
}

func (t npmTree) addWithDependencies(from, name string) error {
	dir := t.find(from, name)
	if _, seen := t.found[dir]; seen {
		return nil
	}
	m, err := t.add(from, name)
	return errors.Join(err, t.addAll(dir, m))
}

func (t npmTree) add(from, name string) (manifest, error) {
	dir := t.find(from, name)
	if dir == "" {
		return manifest{}, fmt.Errorf("%s is not installed in %s; run bun install there", name, t.project)
	}
	m, err := readManifest(dir)
	if err != nil {
		return m, err
	}
	license, _ := m.License.(string)
	p := pkg{name: m.Name, version: m.Version, license: license, locator: npmLocator(m.Name, m.Version)}
	p.texts, err = legalTexts(dir, dir)
	if owner := textFrom[m.Name]; err == nil && len(p.texts) == 0 && owner != "" {
		ownerDir := t.find(from, owner)
		p.texts, err = legalTexts(ownerDir, filepath.Dir(ownerDir))
	}
	t.found[dir] = p
	return m, errors.Join(err, p.check())
}

func (t npmTree) find(from, name string) string {
	for dir := from; ; dir = filepath.Dir(dir) {
		candidate := filepath.Join(dir, "node_modules", name)
		if _, err := os.Stat(filepath.Join(candidate, "package.json")); err == nil {
			return candidate
		}
		if dir == t.project || dir == filepath.Dir(dir) {
			return ""
		}
	}
}

func readManifest(dir string) (manifest, error) {
	var m manifest
	body, err := readFile(filepath.Join(dir, "package.json"))
	if err != nil {
		return m, err
	}
	return m, json.Unmarshal(body, &m)
}

func styleImports(src string) ([]string, error) {
	names := map[string]bool{}
	err := walkFiles(src, func(path string) error {
		if filepath.Ext(path) != ".css" {
			return nil
		}
		body, err := readFile(path)
		for _, match := range cssImport.FindAllStringSubmatch(string(body), -1) {
			names[match[1]] = true
		}
		return err
	})
	return slices.Sorted(maps.Keys(names)), err
}

func copiedSources(src string) ([]pkg, error) {
	var pkgs []pkg
	err := walkFiles(src, func(path string) error {
		if base := filepath.Base(path); !legalFile.MatchString(base) || sourceFile.MatchString(base) || isNotice(base) {
			return nil
		}
		body, err := readFile(path)
		if err != nil {
			return err
		}
		file, err := filepath.Rel(filepath.Dir(src), path)
		if err != nil {
			return err
		}
		t := text{file: filepath.Base(path), body: string(body)}
		p := pkg{name: "Copied into web/" + filepath.ToSlash(file), license: licensesOf([]text{t}), texts: []text{t}}
		pkgs = append(pkgs, p)
		return p.check()
	})
	return pkgs, err
}

func walkFiles(dir string, visit func(path string) error) error {
	err := filepath.WalkDir(dir, func(path string, entry fs.DirEntry, err error) error {
		if err != nil || entry.IsDir() {
			return err
		}
		return visit(path)
	})
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	return err
}

func bunRuntime(root string) ([]pkg, error) {
	m, err := readManifest(filepath.Join(root, "harness"))
	if err != nil {
		return nil, err
	}
	version, ok := strings.CutPrefix(m.PackageManager, "bun@")
	if !ok {
		return nil, fmt.Errorf("harness/package.json names no Bun version in packageManager")
	}
	dir := filepath.Join(root, "tools", "thirdparty", "texts", "bun-"+version)
	texts, err := legalTexts(dir, dir)
	if err != nil || len(texts) == 0 {
		return nil, fmt.Errorf("the Bun runtime %s, which is compiled into observebase-harness, has no license text: copy LICENSE.md of the tag bun-v%s into %s and check what changed in its list of libraries", version, version, dir)
	}
	return []pkg{{name: "Bun", version: version, license: "MIT, with libraries under other licenses that its LICENSE.md lists, LGPL-2.1 among them", locator: "pkg:github/oven-sh/bun@bun-v" + version, texts: texts}}, nil
}
