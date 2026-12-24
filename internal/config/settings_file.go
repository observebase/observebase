package config

import (
	"cmp"
	"errors"
	"fmt"
	"os"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"github.com/goccy/go-yaml"
	"github.com/goccy/go-yaml/ast"
	"github.com/goccy/go-yaml/parser"
)

const (
	keyProvisionedDatasources     = "provision.datasources"
	keyProvisionedServiceAccounts = "provision.serviceAccounts"
	keyProvisionedMCPSources      = "provision.mcpSources"
	keyProvisionedModelProviders  = "provision.modelProviders"
)

type settingsFile struct {
	path      string
	values    map[string]fileValue
	provision provisionSection
	lines     map[string]int
}

type fileValue struct {
	key  string
	text string
	line int
}

type provisionSection struct {
	datasourcesFile
	serviceAccountsFile
	mcpSourcesFile
	modelProvidersFile
}

func (p *provisionSection) listAt(key string) any {
	switch key {
	case keyProvisionedDatasources:
		p.Datasources = new([]fileDatasource)
		return p.Datasources
	case keyProvisionedServiceAccounts:
		p.ServiceAccounts = new([]fileServiceAccount)
		return p.ServiceAccounts
	case keyProvisionedMCPSources:
		p.MCPSources = new([]fileMCPSource)
		return p.MCPSources
	case keyProvisionedModelProviders:
		p.ModelProviders = new([]fileModelProvider)
		return p.ModelProviders
	}
	return nil
}

func openSettingsFile(lookup func(string) (string, bool)) (settingsFile, error) {
	path := get(lookup, envConfigFile)
	if path == "" {
		return settingsFile{}, nil
	}
	content, err := os.ReadFile(path) //nolint:gosec // the path is operator configuration
	if err != nil {
		return settingsFile{}, fmt.Errorf("%s: cannot read the file: %w", envConfigFile, err)
	}
	file, err := parseSettingsFile(path, content)
	if err != nil {
		return settingsFile{}, err
	}
	for name := range file.values {
		if get(lookup, name) != "" {
			delete(file.values, name)
		}
	}
	return file, nil
}

func (f settingsFile) under(lookup func(string) (string, bool)) func(string) (string, bool) {
	return func(name string) (string, bool) {
		if v, ok := f.values[name]; ok {
			return v.text, true
		}
		return lookup(name)
	}
}

var envNamePattern = regexp.MustCompile(envPrefix + `[A-Z0-9_]+`)

func (f settingsFile) locate(errs []error) error {
	located := make([]error, 0, len(errs))
	for _, err := range errs {
		if err != nil {
			located = append(located, f.withPlaces(err))
		}
	}
	return errors.Join(located...)
}

func (f settingsFile) withPlaces(err error) error {
	var places []string
	for _, name := range envNamePattern.FindAllString(err.Error(), -1) {
		v, ok := f.values[name]
		if place := fmt.Sprintf("line %d %s", v.line, v.key); ok && !slices.Contains(places, place) {
			places = append(places, place)
		}
	}
	if len(places) == 0 {
		return err
	}
	return fmt.Errorf("%s: %s: %w", f.path, strings.Join(places, ", "), err)
}

func parseSettingsFile(path string, content []byte) (file settingsFile, err error) {
	r := settingsReader{file: settingsFile{path: path, values: map[string]fileValue{}, lines: map[string]int{}}}
	defer func() {
		if recover() != nil {
			file, err = settingsFile{}, fmt.Errorf("%s: %scannot parse", path, r.at)
		}
	}()
	parsed, err := parser.ParseBytes(content, 0)
	if err != nil {
		return settingsFile{}, fmt.Errorf("%s: %s", path, decodeMessage(err))
	}
	if len(parsed.Docs) > 1 {
		return settingsFile{}, fmt.Errorf("%s: multiple YAML documents are not supported", path)
	}
	for _, doc := range parsed.Docs {
		if doc.Body != nil {
			r.readSection("", doc.Body)
		}
	}
	if err := errors.Join(r.problems...); err != nil {
		return settingsFile{}, err
	}
	return r.file, nil
}

type settingsReader struct {
	file     settingsFile
	at       string
	problems []error
}

func (r *settingsReader) fail(node ast.Node, key, problem string) {
	at := node.GetToken().Position
	r.problems = append(r.problems, fmt.Errorf("%s: line %d column %d: %s: %s", r.file.path, at.Line, at.Column, key, problem))
}

func (r *settingsReader) readSection(section string, node ast.Node) {
	mapping, ok := node.(*ast.MappingNode)
	if !ok {
		r.fail(node, cmp.Or(section, "the file"), "must be a section of keys")
		return
	}
	for _, entry := range mapping.Values {
		name, plain := entry.Key.(*ast.StringNode)
		if !plain {
			r.fail(entry.Key, cmp.Or(section, "the file"), "has a key that is not a plain name")
			continue
		}
		r.readEntry(strings.TrimPrefix(section+"."+name.Value, "."), entry)
	}
}

func (r *settingsReader) readEntry(key string, entry *ast.MappingValueNode) {
	line := entry.Key.GetToken().Position.Line
	r.at = fmt.Sprintf("line %d: %s: ", line, key)
	_, empty := entry.Value.(*ast.NullNode)
	s, isSetting := settingOf(key)
	list := r.file.provision.listAt(key)
	switch {
	case isSettingSection(key) && empty:
	case isSettingSection(key):
		r.readSection(key, entry.Value)
	case !isSetting && list == nil:
		r.fail(entry.Key, key, "unknown key")
	case empty:
		r.fail(entry.Key, key, "has no value; give it one or remove the key")
	case isSetting:
		text, problem := s.textOf(entry.Value)
		if problem != "" {
			r.fail(entry.Value, key, problem)
			return
		}
		r.file.values[s.env] = fileValue{key: key, text: text, line: line}
	default:
		r.file.lines[key] = line
		if err := yaml.NodeToValue(entry.Value, list, yaml.DisallowUnknownField()); err != nil {
			r.problems = append(r.problems, fmt.Errorf("%s: %s: %s", r.file.path, key, decodeMessage(err)))
		}
	}
}

func (s setting) textOf(node ast.Node) (text, problem string) {
	switch s.kind {
	case listSetting:
		return listText(node)
	case onOffSetting:
		return onOffText(node)
	case wholeSetting, decimalSetting:
		return numberText(s.kind, node)
	case durationSetting:
		if n, ok := node.(*ast.IntegerNode); ok && fmt.Sprint(n.Value) == "0" {
			return "0", ""
		}
		if text, problem := scalarText(node); problem == "" {
			return text, ""
		}
		return "", "must be a duration such as 30s or 24h"
	default:
		return scalarText(node)
	}
}

func scalarText(node ast.Node) (text, problem string) {
	switch n := node.(type) {
	case *ast.StringNode:
		text = strings.TrimSpace(n.Value)
	case *ast.LiteralNode:
		text = strings.TrimSpace(n.Value.Value)
	default:
		return "", "must be text; quote a value that is a number, true or false"
	}
	if text == "" {
		return "", "has no value; give it one or remove the key"
	}
	return text, ""
}

func listText(node ast.Node) (text, problem string) {
	sequence, ok := node.(*ast.SequenceNode)
	if !ok || len(sequence.Values) == 0 {
		return "", "must be a list with at least one entry"
	}
	entries := make([]string, len(sequence.Values))
	for i, value := range sequence.Values {
		entry, problem := scalarText(value)
		switch {
		case problem != "":
			return "", fmt.Sprintf("entry %d %s", i+1, problem)
		case strings.Contains(entry, ","):
			return "", fmt.Sprintf("entry %d must not hold a comma", i+1)
		}
		entries[i] = entry
	}
	return strings.Join(entries, ","), ""
}

func onOffText(node ast.Node) (text, problem string) {
	switch n := node.(type) {
	case *ast.BoolNode:
		if n.Value {
			return "on", ""
		}
		return "off", ""
	case *ast.StringNode:
		if n.Value == "on" || n.Value == "off" {
			return n.Value, ""
		}
	}
	return "", "must be on, off, true or false"
}

func numberText(kind settingKind, node ast.Node) (text, problem string) {
	switch n := node.(type) {
	case *ast.IntegerNode:
		return fmt.Sprint(n.Value), ""
	case *ast.FloatNode:
		if kind == decimalSetting {
			return strconv.FormatFloat(n.Value, 'f', -1, 64), ""
		}
	}
	return "", "must be a " + string(kind) + " without quotes"
}

func provisioned[Entry any](
	lookup func(string) (string, bool), file settingsFile, name, key string,
	load func(path string, lookup func(string) (string, bool)) ([]Entry, error),
	convert func(lookup func(string) (string, bool)) ([]Entry, error),
) (string, []Entry, error) {
	path := get(lookup, name)
	line, inline := file.lines[key]
	switch {
	case inline && path != "":
		return path, nil, fmt.Errorf("%s: line %d: %s: %s is set too; use only one of them", file.path, line, key, name)
	case inline:
		entries, err := convert(lookup)
		if err != nil {
			err = fmt.Errorf("%s: line %d: %s: %w", file.path, line, key, err)
		}
		return file.path, entries, err
	case path != "":
		entries, err := load(path, lookup)
		if err != nil {
			err = fmt.Errorf("%s: %w", name, err)
		}
		return path, entries, err
	}
	return "", nil, nil
}
