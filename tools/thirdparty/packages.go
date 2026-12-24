package main

import (
	"bytes"
	"cmp"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
)

type pkg struct {
	name    string
	version string
	license string
	locator string
	texts   []text
}

type text struct {
	file string
	body string
}

var (
	allowedLicenses = []string{"Apache-2.0", "BSD-2-Clause", "BSD-3-Clause", "BlueOak-1.0.0", "ISC", "MIT", "OFL-1.1", "Unlicense"}
	legalFile       = regexp.MustCompile(`(?i)^(licen[cs]e|copying|notice|third-party-notices)([.-].*)?$`)
	sourceFile      = regexp.MustCompile(`(?i)\.(go|js|ts)$`)
	rule            = strings.Repeat("=", 80)
)

func shipped(root string) (all, javascript []pkg, err error) {
	modules, goErr := linkedModules(root)
	npm, npmErr := npmPackages(root)
	copied, copiedErr := copiedSources(filepath.Join(root, "web", "src"))
	runtime, bunErr := bunRuntime(root)
	if err := errors.Join(goErr, npmErr, copiedErr, bunErr); err != nil {
		return nil, nil, err
	}
	javascript = eachOnce(npm, copied, runtime)
	return eachOnce(modules, javascript), javascript, nil
}

func eachOnce(lists ...[]pkg) []pkg {
	all := slices.Concat(lists...)
	slices.SortFunc(all, func(a, b pkg) int {
		return cmp.Or(cmp.Compare(a.name, b.name), cmp.Compare(a.version, b.version))
	})
	return slices.CompactFunc(all, func(a, b pkg) bool { return a.name == b.name && a.version == b.version })
}

func (p pkg) check() error {
	if !slices.ContainsFunc(p.texts, func(t text) bool { return !isNotice(t.file) }) {
		return fmt.Errorf("%s %s has no license text", p.name, p.version)
	}
	if !allowed(p.license) {
		return fmt.Errorf("%s %s has the license %q, which is not on the allowed list", p.name, p.version, p.license)
	}
	return nil
}

func isNotice(file string) bool {
	name := strings.ToLower(filepath.Base(file))
	return strings.HasPrefix(name, "notice") || strings.HasPrefix(name, "third-party-notices")
}

func allowed(license string) bool {
	choices := strings.Split(strings.Trim(license, "()"), " OR ")
	return slices.ContainsFunc(choices, func(choice string) bool {
		return !slices.ContainsFunc(strings.Split(choice, " AND "), func(id string) bool {
			return !slices.Contains(allowedLicenses, id)
		})
	})
}

func legalTexts(dir, base string) ([]text, error) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil, err
	}
	var texts []text
	for _, entry := range entries {
		if entry.IsDir() || !legalFile.MatchString(entry.Name()) || sourceFile.MatchString(entry.Name()) {
			continue
		}
		path := filepath.Join(dir, entry.Name())
		body, err := readFile(path)
		if err != nil {
			return nil, err
		}
		file, err := filepath.Rel(base, path)
		if err != nil {
			return nil, err
		}
		if strings.TrimSpace(string(body)) != "" {
			texts = append(texts, text{file: filepath.ToSlash(file), body: string(body)})
		}
	}
	return texts, nil
}

func readFile(path string) ([]byte, error) {
	return os.ReadFile(path) //nolint:gosec // The paths are the repository's own and its installed packages'.
}

func render(pkgs []pkg) []byte {
	var b bytes.Buffer
	b.WriteString(header)
	for _, p := range pkgs {
		fmt.Fprintf(&b, "\n%s\n%s %s\nLicense: %s\n%s\n", rule, p.name, p.version, p.license, rule)
		for _, t := range p.texts {
			fmt.Fprintf(&b, "\n--- %s\n\n%s\n", t.file, strings.TrimRight(strings.ReplaceAll(t.body, "\r\n", "\n"), "\n"))
		}
	}
	return b.Bytes()
}
