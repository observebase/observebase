package main

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
)

const (
	ownModule = "github.com/observebase/observebase"
	buildTags = "nomsgpack"
)

var platforms = []string{"linux/amd64", "linux/arm64", "darwin/amd64", "darwin/arm64", "windows/amd64", "windows/arm64"}

var shippedCommands = map[string][]string{
	".":  {"./cmd/observebase-server", "./cmd/observebase"},
	"ee": {"./cmd/observebase-ee"},
}

type listedPackage struct {
	Dir      string
	Root     string
	Standard bool
	Module   *struct {
		Path    string
		Version string
		Dir     string
	}
}

type linkedModule struct {
	version  string
	dir      string
	packages map[string]bool
}

func linkedModules(root string) ([]pkg, error) {
	modules := map[string]linkedModule{}
	goRoot := ""
	for dir, commands := range shippedCommands {
		if _, err := os.Stat(filepath.Join(root, dir, "go.mod")); errors.Is(err, os.ErrNotExist) {
			continue
		}
		for _, platform := range platforms {
			listed, err := goList(filepath.Join(root, dir), platform, commands)
			if err != nil {
				return nil, err
			}
			for _, p := range listed {
				if p.Standard {
					goRoot = p.Root
				} else {
					addPackage(modules, p)
				}
			}
		}
	}
	return modulePackages(modules, goRoot)
}

func goList(dir, platform string, commands []string) ([]listedPackage, error) {
	goos, goarch, _ := strings.Cut(platform, "/")
	args := append([]string{"list", "-deps", "-tags=" + buildTags, "-json=Dir,Root,Standard,Module"}, commands...)
	cmd := exec.Command("go", args...) //nolint:gosec // The arguments are the constants above.
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), "CGO_ENABLED=0", "GOOS="+goos, "GOARCH="+goarch)
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	if err != nil {
		return nil, fmt.Errorf("go list for %s in %s: %w\n%s", platform, dir, err, stderr.String())
	}
	var listed []listedPackage
	for decoder := json.NewDecoder(bytes.NewReader(out)); ; {
		var p listedPackage
		if err := decoder.Decode(&p); errors.Is(err, io.EOF) {
			return listed, nil
		} else if err != nil {
			return nil, err
		}
		listed = append(listed, p)
	}
}

func addPackage(modules map[string]linkedModule, p listedPackage) {
	if p.Module.Path == ownModule || strings.HasPrefix(p.Module.Path, ownModule+"/") {
		return
	}
	key := p.Module.Path + "@" + p.Module.Version
	if _, ok := modules[key]; !ok {
		modules[key] = linkedModule{version: p.Module.Version, dir: p.Module.Dir, packages: map[string]bool{}}
	}
	modules[key].packages[p.Dir] = true
}

func modulePackages(modules map[string]linkedModule, goRoot string) ([]pkg, error) {
	goLibrary, err := goStandardLibrary(goRoot)
	pkgs, problems := []pkg{goLibrary}, []error{err}
	for _, key := range slices.Sorted(maps.Keys(modules)) {
		path, version, _ := strings.Cut(key, "@")
		p := pkg{name: path, version: version}
		texts, err := textsAbove(modules[key])
		p.texts = texts
		p.license = licensesOf(texts)
		problems = append(problems, err, p.check())
		pkgs = append(pkgs, p)
	}
	return pkgs, errors.Join(problems...)
}

func textsAbove(m linkedModule) ([]text, error) {
	dirs := map[string]bool{m.dir: true}
	for dir := range m.packages {
		for ; dir != m.dir && strings.HasPrefix(dir, m.dir); dir = filepath.Dir(dir) {
			dirs[dir] = true
		}
	}
	var texts []text
	for _, dir := range slices.Sorted(maps.Keys(dirs)) {
		found, err := legalTexts(dir, m.dir)
		if err != nil {
			return nil, err
		}
		texts = append(texts, found...)
	}
	return texts, nil
}

func goStandardLibrary(goRoot string) (pkg, error) {
	version, err := readFile(filepath.Join(goRoot, "VERSION"))
	if err != nil {
		return pkg{}, err
	}
	first, _, _ := strings.Cut(string(version), "\n")
	p := pkg{name: "Go standard library", version: strings.TrimPrefix(first, "go")}
	// Homebrew moves Go's LICENSE out of GOROOT into its parent folder.
	for _, dir := range []string{goRoot, filepath.Dir(goRoot)} {
		if p.texts, err = legalTexts(dir, dir); err != nil || len(p.texts) > 0 {
			break
		}
	}
	p.license = licensesOf(p.texts)
	return p, errors.Join(err, p.check())
}
