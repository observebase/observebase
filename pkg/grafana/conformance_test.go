package grafana

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"

	"github.com/observebase/observebase/pkg/spec"
)

type catalogEntry struct {
	ID     string         `json:"id"`
	Path   string         `json:"path"`
	Value  any            `json:"value"`
	With   map[string]any `json:"with"`
	Expect string         `json:"expect"`
}

type catalog struct {
	Grafana string         `json:"grafana"`
	Sources []string       `json:"sources"`
	Root    string         `json:"root"`
	Entries []catalogEntry `json:"entries"`
}

type area struct {
	name    string
	base    map[string]any
	catalog catalog
}

const (
	conformanceDir    = "testdata/conformance"
	expectConvert     = "convert"
	expectNoted       = "convert_noted"
	expectCosmetic    = "cosmetic"
	expectBookkeeping = "bookkeeping"
	expectExcluded    = "excluded"
)

var (
	areaName  = regexp.MustCompile(`^[a-z0-9-]+$`)
	entryID   = regexp.MustCompile(`^[A-Za-z0-9_.\[\]=:+-]{1,200}$`)
	panelRoot = regexp.MustCompile(`^(panels|rows)\[[0-9]+\]$`)
	pathPart  = regexp.MustCompile(`^([^.\[\]]+)((?:\[[0-9]+\])*)$`)
)

func decodeStrict(data []byte, v any) error {
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.UseNumber()
	dec.DisallowUnknownFields()
	if err := dec.Decode(v); err != nil {
		return err
	}
	if dec.More() {
		return errors.New("data after the JSON value")
	}
	return nil
}

func readAreas() ([]area, error) {
	dirs, err := os.ReadDir(conformanceDir)
	if err != nil {
		return nil, err
	}
	var out []area
	for _, d := range dirs {
		if !d.IsDir() {
			continue
		}
		a := area{name: d.Name()}
		for file, into := range map[string]any{"base.json": &a.base, "catalog.json": &a.catalog} {
			data, err := fs.ReadFile(os.DirFS(conformanceDir), a.name+"/"+file)
			if err != nil {
				return nil, err
			}
			if err := decodeStrict(data, into); err != nil {
				return nil, fmt.Errorf("%s/%s: %w", a.name, file, err)
			}
		}
		out = append(out, a)
	}
	return out, nil
}

func (e catalogEntry) expect() string {
	if e.Expect == "" {
		return expectConvert
	}
	return e.Expect
}

type pathStep struct {
	key   string
	index int
}

func parseOptionPath(path string) ([]pathStep, error) {
	var steps []pathStep
	for part := range strings.SplitSeq(path, ".") {
		m := pathPart.FindStringSubmatch(part)
		if m == nil {
			return nil, fmt.Errorf("path %q has a bad segment %q", path, part)
		}
		steps = append(steps, pathStep{key: m[1], index: -1})
		for idx := range strings.SplitSeq(strings.Trim(m[2], "[]"), "][") {
			if idx != "" {
				n, _ := strconv.Atoi(idx)
				steps = append(steps, pathStep{index: n})
			}
		}
	}
	return steps, nil
}

func setOption(doc map[string]any, path string, value any) error {
	steps, err := parseOptionPath(path)
	if err != nil {
		return err
	}
	var parent any = doc
	assign := func(any) {}
	for i, s := range steps {
		var next any
		if s.index < 0 {
			obj, ok := parent.(map[string]any)
			if !ok {
				return fmt.Errorf("path %q runs through a scalar at %q", path, s.key)
			}
			next = obj[s.key]
			assign = func(v any) { obj[s.key] = v }
		} else {
			arr, ok := parent.([]any)
			if !ok || s.index > len(arr) {
				return fmt.Errorf("path %q cannot address index %d", path, s.index)
			}
			if s.index == len(arr) {
				arr = append(arr, nil)
				assign(arr)
			}
			next = arr[s.index]
			assign = func(v any) { arr[s.index] = v }
		}
		if i == len(steps)-1 {
			assign(value)
			return nil
		}
		if next == nil {
			next = map[string]any{}
			if steps[i+1].index >= 0 {
				next = []any{}
			}
			assign(next)
		}
		parent = next
	}
	return nil
}

func joinPath(root, rel string) string {
	switch {
	case root == "":
		return rel
	case rel == "" || rel[0] == '[':
		return root + rel
	}
	return root + "." + rel
}

func cloneDoc(v map[string]any) map[string]any {
	data, _ := json.Marshal(v)
	var out map[string]any
	_ = decodeStrict(data, &out)
	return out
}

type checked struct {
	entry      catalogEntry
	full       string
	scope      scopedPath
	baseline   *Result
	result     *Result
	variantErr error
}

func convertForTest(raw []byte) (*Result, error) {
	return Convert(raw, Options{Datasources: testDatasources})
}

func (a area) check(e catalogEntry) (checked, error) {
	c := checked{entry: e, full: joinPath(a.catalog.Root, e.Path)}
	doc := cloneDoc(a.base)
	for _, key := range slices.Sorted(maps.Keys(e.With)) {
		if key == e.Path {
			return c, fmt.Errorf("with key %q equals the path", key)
		}
		if err := setOption(doc, joinPath(a.catalog.Root, key), e.With[key]); err != nil {
			return c, err
		}
	}
	baseline, _ := json.Marshal(doc)
	if err := setOption(doc, c.full, e.Value); err != nil {
		return c, err
	}
	variant, _ := json.Marshal(doc)
	var err error
	if c.baseline, err = convertForTest(baseline); err != nil {
		return c, fmt.Errorf("baseline: %w", err)
	}
	c.result, c.variantErr = convertForTest(variant)
	if src, err := load(variant); err == nil {
		_ = newRegistry(src).resolve(Options{Datasources: testDatasources})
		c.scope = src.scopeOf(c.full)
	}
	return c, nil
}

func cleanImport(r *Result, err error) error {
	if err != nil {
		return err
	}
	if !r.Ready() {
		return errors.New("a source datasource has no match")
	}
	for _, p := range r.Report.Panels {
		if p.Status != statusImported || len(p.Reasons) > 0 {
			return fmt.Errorf("panel %s is %s: %v at %v", p.GrafanaPath, p.Status, p.Reasons, p.Paths)
		}
	}
	if len(r.Report.Notes) > 0 {
		return fmt.Errorf("notes: %+v", r.Report.Notes)
	}
	return nil
}

func specJSON(v any) string {
	data, _ := json.Marshal(v)
	return string(data)
}

type reportIssue struct {
	reason string
	paths  []string
}

func reportIssues(r *Result) []reportIssue {
	var out []reportIssue
	for _, p := range r.Report.Panels {
		if p.Status != statusImported || len(p.Reasons) > 0 {
			paths := make([]string, len(p.Paths))
			for i, path := range p.Paths {
				paths[i] = joinPath(p.GrafanaPath, path)
			}
			out = append(out, reportIssue{strings.Join(p.Reasons, " "), paths})
		}
	}
	for _, n := range r.Report.Notes {
		out = append(out, reportIssue{n.Reason, n.Paths})
	}
	return out
}

func carriesDecision(reason string) bool {
	return slices.ContainsFunc(decisions, func(d decision) bool { return strings.Contains(reason, d.reason) })
}

func notedAtPath(c checked) error {
	issues := reportIssues(c.result)
	if len(issues) == 0 {
		return errors.New("the report carries no issue")
	}
	related := func(p string) bool { return isUnder(p, c.full) || isUnder(c.full, p) }
	for _, issue := range issues {
		if len(issue.paths) == 0 || slices.ContainsFunc(issue.paths, func(p string) bool { return !related(p) }) {
			return fmt.Errorf("issue %q is at %v, not at %s", issue.reason, issue.paths, c.full)
		}
		if carriesDecision(issue.reason) {
			return fmt.Errorf("issue %q carries an exclusion decision", issue.reason)
		}
	}
	return nil
}

func (c checked) outcome() error {
	clean := cleanImport(c.result, c.variantErr)
	e := c.entry
	switch e.expect() {
	case expectConvert, expectNoted:
		if e.expect() == expectConvert && clean != nil {
			return clean
		}
		if c.variantErr != nil {
			return c.variantErr
		}
		if !c.result.Ready() {
			return errors.New("a source datasource has no match")
		}
		if specJSON(c.baseline.Spec) == specJSON(c.result.Spec) {
			return errors.New("the Spec is the baseline's")
		}
		if e.expect() == expectNoted {
			return notedAtPath(c)
		}
	case expectCosmetic, expectBookkeeping:
		if clean != nil {
			return clean
		}
		if got := specJSON(c.result.Spec); got != specJSON(c.baseline.Spec) {
			return fmt.Errorf("the Spec differs from the baseline's: %s", got)
		}
		if e.expect() == expectCosmetic && !isCosmetic(e.Path, e.Value) {
			return errors.New("isCosmetic is false")
		}
	case expectExcluded:
		if clean == nil {
			return errors.New("the option imports cleanly")
		}
	default:
		return fmt.Errorf("unknown expect %q", e.Expect)
	}
	return nil
}

type checkedEntry struct {
	area string
	checked
	err error
}

var conformanceResults = sync.OnceValues(func() ([]checkedEntry, error) {
	areas, err := readAreas()
	if err != nil {
		return nil, err
	}
	var out []checkedEntry
	for _, a := range areas {
		for _, e := range a.catalog.Entries {
			c, err := a.check(e)
			if err == nil {
				err = c.outcome()
			}
			out = append(out, checkedEntry{area: a.name, checked: c, err: err})
		}
	}
	return out, nil
})

func conformance(t *testing.T) []checkedEntry {
	t.Helper()
	results, err := conformanceResults()
	if err != nil {
		t.Fatal(err)
	}
	return results
}

func failOnGaps(t *testing.T) {
	t.Helper()
	gaps, err := filepath.Glob(filepath.Join(conformanceDir, "*", "gaps", "*"))
	if err != nil {
		t.Fatal(err)
	}
	for _, g := range gaps {
		t.Errorf("%s: every option needs a conformance outcome; give its entry bookkeeping, cosmetic, convert_noted or excluded", g)
	}
}

func TestOptionConformance(t *testing.T) {
	t.Parallel()
	failOnGaps(t)
	results := conformance(t)
	pass, total := map[string]int{}, map[string]int{}
	for _, r := range results {
		total[r.area]++
		if r.err != nil {
			t.Errorf("%s/%s (%s): %v", r.area, r.entry.ID, r.entry.expect(), r.err)
			continue
		}
		pass[r.area]++
	}
	passed := 0
	for _, name := range slices.Sorted(maps.Keys(total)) {
		t.Logf("%s: %d entries, %d pass", name, total[name], pass[name])
		passed += pass[name]
	}
	t.Logf("total: %d entries, %d pass", len(results), passed)
}

func TestConformanceCatalogs(t *testing.T) {
	t.Parallel()
	failOnGaps(t)
	areas, err := readAreas()
	if err != nil {
		t.Fatal(err)
	}
	if len(areas) == 0 {
		t.Fatal("no conformance areas")
	}
	for _, a := range areas {
		for _, err := range a.catalogErrors() {
			t.Errorf("%s: %v", a.name, err)
		}
	}
}

func (a area) catalogErrors() []error {
	var errs []error
	fail := func(format string, args ...any) { errs = append(errs, fmt.Errorf(format, args...)) }
	c := a.catalog
	if !areaName.MatchString(a.name) {
		fail("the area name is not [a-z0-9-]+")
	}
	if c.Grafana != "v12.3.0" {
		fail("grafana is %q, not v12.3.0", c.Grafana)
	}
	if len(c.Sources) == 0 {
		fail("sources is empty")
	}
	var root any = a.base
	if c.Root != "" {
		root, _ = lookup(a.base, c.Root)
	}
	rootObject, ok := root.(map[string]any)
	if !ok {
		fail("root %q is not an object in base.json", c.Root)
	}
	raw, _ := json.Marshal(a.base)
	if err := cleanImport(convertForTest(raw)); err != nil {
		fail("base.json does not import cleanly: %v", err)
	}
	panelArea := panelRoot.MatchString(c.Root)
	typ, _ := panelTypeOf(rootObject)
	seen := map[string]bool{}
	for _, e := range c.Entries {
		if !entryID.MatchString(e.ID) {
			fail("entry id %q is malformed", e.ID)
		}
		if seen[e.ID] {
			fail("entry id %q is not unique", e.ID)
		}
		seen[e.ID] = true
		switch e.expect() {
		case expectConvert, expectNoted:
			if panelArea && isGrafanaDefault(spec.PanelType(typ), e.Path, e.Value) {
				fail("%s: the value is the importer's own Grafana default", e.ID)
			}
		case expectCosmetic:
			if !panelArea {
				fail("%s: cosmetic is only for areas whose root is a panel", e.ID)
			}
		case expectBookkeeping, expectExcluded:
		default:
			fail("%s: unknown expect %q", e.ID, e.Expect)
		}
		if _, err := a.check(e); err != nil {
			fail("%s: %v", e.ID, err)
		}
	}
	return errs
}

func TestExcludedEntriesCarryADecision(t *testing.T) {
	t.Parallel()
	ids, reasons := map[string]bool{}, map[string]bool{}
	for _, d := range decisions {
		if d.id == "" || d.reason == "" || ids[d.id] || reasons[d.reason] {
			t.Errorf("decision %+v needs a unique id and reason", d)
		}
		ids[d.id], reasons[d.reason] = true, true
	}
	for _, row := range excludedOptions {
		if !slices.Contains(decisions, row.decision) {
			t.Errorf("excludedOptions row %s %q carries %+v, which is not in decisions", row.scope, row.path, row.decision)
		}
		if row.path == "" && row.key == "" {
			t.Errorf("excludedOptions row %s names no path or key", row.scope)
		}
	}
	for _, r := range conformance(t) {
		if r.entry.expect() != expectExcluded || r.err != nil {
			continue
		}
		if r.variantErr != nil {
			t.Errorf("%s/%s is excluded but the import fails before it reports a decision: %v", r.area, r.entry.ID, r.variantErr)
			continue
		}
		if !slices.ContainsFunc(reportReasons(r.result), carriesDecision) {
			t.Errorf("%s/%s is excluded but its report gives no decision's reason: %v", r.area, r.entry.ID, reportReasons(r.result))
		}
	}
}

func reportReasons(r *Result) []string {
	var out []string
	for _, p := range r.Report.Panels {
		out = append(out, p.Reasons...)
		for _, q := range p.Queries {
			if q.Dropped != nil {
				out = append(out, *q.Dropped)
			}
		}
	}
	for _, n := range r.Report.Notes {
		out = append(out, n.Reason)
	}
	walkBlocks(r.Report.Blocks, func(b *Block) {
		if b.Reason != nil {
			out = append(out, *b.Reason)
		}
		for _, o := range b.Options {
			if o.Reason != nil {
				out = append(out, *o.Reason)
			}
		}
	})
	return out
}
