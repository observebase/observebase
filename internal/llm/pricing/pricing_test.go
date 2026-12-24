package pricing

import (
	"math"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestTheBuiltInTablePricesKnownModelsByNameOrLongestPrefix(t *testing.T) {
	t.Parallel()
	table := Default()
	cases := []struct {
		model string
		n     Tokens
		want  float64
		ok    bool
	}{
		{"claude-opus-5-5", Tokens{Input: 1_000_000, Output: 1_000_000, CacheRead: 1_000_000, CacheWrite: 1_000_000}, 29.2, true},
		{"claude-sonnet-5-5-20260101", Tokens{Input: 500_000}, 1, true},
		{"replay", Tokens{Input: 10, Output: 10}, 0, true},
		{"gpt-unknown", Tokens{Input: 1}, 0, false},
	}
	for _, c := range cases {
		got, ok := table.Cost(c.model, c.n)
		if ok != c.ok || math.Abs(got-c.want) > 1e-9 {
			t.Errorf("Cost(%s) = %v, %v, want %v, %v", c.model, got, ok, c.want, c.ok)
		}
	}
	if p, ok := table.Lookup("claude-haiku-5-5"); !ok || !p.Complete() {
		t.Errorf("haiku = %+v, %v", p, ok)
	}
	if !table.Lists("claude-haiku-5-5") || table.Lists("claude-haiku-5-5-acme") {
		t.Error("only a model named in the table is listed")
	}
}

func TestAModelWithoutACompletePriceIsNeverPricedAsZero(t *testing.T) {
	t.Parallel()
	table, err := Parse([]byte("models:\n  half: { input: 1.5 }\n  long: { input: 2, output: 2, cache_read: 2, cache_write: 2, match: [ab, abc] }\n  short: { input: 1, output: 1, cache_read: 1, cache_write: 1, match: [a] }\n"))
	if err != nil {
		t.Fatal(err)
	}
	p, ok := table.Lookup("half")
	if !ok || p.Complete() {
		t.Fatalf("half = %+v, %v", p, ok)
	}
	if got, ok := table.Cost("half", Tokens{Input: 2_000_000}); !ok || got != 3 {
		t.Errorf("input only = %v, %v, want 3, true", got, ok)
	}
	if got, ok := table.Cost("half", Tokens{Input: 1, Output: 1}); ok || got != 0 {
		t.Errorf("unpriced output = %v, %v, want 0, false", got, ok)
	}
	if got, _ := table.Cost("abcd", Tokens{Input: 1_000_000}); got != 2 {
		t.Errorf("longest prefix cost = %v, want 2", got)
	}
	if got, _ := table.Cost("ax", Tokens{Input: 1_000_000}); got != 1 {
		t.Errorf("short prefix cost = %v, want 1", got)
	}
}

func TestABrokenTableIsRefused(t *testing.T) {
	t.Parallel()
	cases := map[string]string{
		"":                                 "empty file",
		"models: {}\n---\nmodels: {}\n":    "multiple YAML documents are not supported",
		"models:\n  a: { input: -1 }\n":    "models.a: prices must not be negative",
		"models:\n  a: { match: [' '] }\n": "models.a.match must not contain an empty entry",
		"models:\n  a: { match: [x] }\n  b: { match: [x] }\n": `models.b.match prefix "x" is also listed by a`,
		"models:\n  a: { price: 1 }\n":                        "unknown field",
	}
	for in, want := range cases {
		if _, err := Parse([]byte(in)); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("Parse(%q) err = %v, want %q", in, err, want)
		}
	}
}

func TestLoadNamesTheFileInItsError(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	good := filepath.Join(dir, "good.yaml")
	bad := filepath.Join(dir, "bad.yaml")
	if err := os.WriteFile(good, []byte("models:\n  m: { input: 1, output: 1, cache_read: 1, cache_write: 1 }\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(bad, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	table, err := Load(good)
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := table.Lookup("m"); !ok {
		t.Errorf("loaded table lacks m")
	}
	if _, ok := table.OperatorOnly().Lookup("m"); !ok {
		t.Errorf("a loaded table is not the operator's own")
	}
	if _, ok := Default().OperatorOnly().Lookup("claude-sonnet-5-5"); ok {
		t.Errorf("the built-in table passes as the operator's own")
	}
	if _, err := Load(bad); err == nil || err.Error() != bad+": empty file" {
		t.Errorf("Load(bad) err = %v", err)
	}
	if _, err := Load(filepath.Join(dir, "missing.yaml")); !os.IsNotExist(err) {
		t.Errorf("Load(missing) err = %v", err)
	}
}
