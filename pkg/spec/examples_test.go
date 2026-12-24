package spec_test

import (
	"bytes"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"testing"
	"time"

	"github.com/observebase/observebase/pkg/spec"
)

const examplesDir = "../../spec/examples"

func read(t *testing.T, path string) []byte {
	t.Helper()
	data, err := os.ReadFile(filepath.Clean(path))
	if err != nil {
		t.Fatal(err)
	}
	return data
}

func readJSON(t *testing.T, path string, into any) {
	t.Helper()
	if err := json.Unmarshal(read(t, path), into); err != nil {
		t.Fatal(err)
	}
}

func issuesOf(t *testing.T, err error) []spec.Issue {
	t.Helper()
	var ve *spec.ValidationError
	if !errors.As(err, &ve) {
		t.Fatalf("error %v is not a *spec.ValidationError", err)
	}
	return ve.Issues
}

func TestEveryExampleParsesAndRoundTrips(t *testing.T) {
	t.Parallel()
	files, err := filepath.Glob(filepath.Join(examplesDir, "*.json"))
	if err != nil || len(files) < 7 {
		t.Fatalf("examples: %v %v", files, err)
	}
	more, _ := filepath.Glob(filepath.Join(examplesDir, "variables", "*options.json"))
	for _, f := range append(files, more...) {
		t.Run(filepath.Base(f), func(t *testing.T) {
			t.Parallel()
			d, err := spec.Parse(read(t, f))
			if err != nil {
				t.Fatal(err)
			}
			again, err := json.Marshal(d)
			if err != nil {
				t.Fatal(err)
			}
			reparsed, err := spec.Parse(again)
			if err != nil {
				t.Fatalf("re-parse: %v", err)
			}
			if !reflect.DeepEqual(d, reparsed) {
				t.Error("the parsed dashboard changes when written and parsed again")
			}
			if changes := spec.Diff(d, reparsed); len(changes) != 0 {
				t.Errorf("Diff of a round trip = %+v", changes)
			}
		})
	}
}

func TestEveryInvalidExampleIsRejectedWithItsOneIssue(t *testing.T) {
	t.Parallel()
	var expected struct {
		Cases []struct {
			File, Layer, Code, Path string
		}
	}
	readJSON(t, filepath.Join(examplesDir, "invalid", "expected.json"), &expected)
	files, _ := filepath.Glob(filepath.Join(examplesDir, "invalid", "*", "*.json"))
	if len(files) != len(expected.Cases) {
		t.Errorf("%d invalid files but %d expected cases", len(files), len(expected.Cases))
	}
	for _, c := range expected.Cases {
		t.Run(c.File, func(t *testing.T) {
			t.Parallel()
			_, err := spec.Parse(read(t, filepath.Join(examplesDir, "invalid", c.File)))
			issues := issuesOf(t, err)
			if len(issues) != 1 || string(issues[0].Code) != c.Code || issues[0].Path != c.Path {
				t.Errorf("want one %s at %q, got %+v", c.Code, c.Path, issues)
			}
		})
	}
}

func TestRelativeTimesResolveLikeTheWebApp(t *testing.T) {
	t.Parallel()
	var cases []struct {
		Expr    string
		Now     time.Time
		RoundUp bool
		Options spec.Dashboard
		Want    time.Time
	}
	readJSON(t, filepath.Join(examplesDir, "time", "resolve-cases.json"), &cases)
	for _, c := range cases {
		opts, err := spec.TimeOptionsFor(&c.Options, "")
		if err != nil {
			t.Fatal(err)
		}
		got, err := spec.ResolveTime(c.Expr, c.Now, c.RoundUp, opts)
		if err != nil || !got.Equal(c.Want) {
			t.Errorf("%s at %s (roundUp %v, %+v) = %s, %v; want %s", c.Expr, c.Now, c.RoundUp, opts, got, err, c.Want)
		}
	}
}

func TestVariableOptionsSortLikeTheWebApp(t *testing.T) {
	t.Parallel()
	var cases []struct {
		Order        string
		Values, Want []string
	}
	readJSON(t, filepath.Join(examplesDir, "variables", "sort-cases.json"), &cases)
	for _, c := range cases {
		got := spec.OptionTexts(spec.SortVariableOptions(spec.PlainOptions(c.Values...), c.Order))
		if !slices.Equal(got, c.Want) {
			t.Errorf("%s %q = %q, want %q", c.Order, c.Values, got, c.Want)
		}
	}
}

func TestDefaultsAndSchemaAreTheSharedFiles(t *testing.T) {
	t.Parallel()
	var want spec.DefaultsTable
	readJSON(t, "../../spec/schema/defaults.json", &want)
	if got := spec.Defaults(); !reflect.DeepEqual(got, want) {
		t.Errorf("Defaults() = %+v", got)
	}
	if !bytes.Equal(spec.Schema(), read(t, "../../spec/schema/observespec.v0.json")) {
		t.Error("Schema() is not observespec.v0.json")
	}
	units := spec.Units()
	if !slices.Contains(units, "reqps") || !slices.Contains(units, "percent") {
		t.Errorf("Units() = %v", units)
	}
	units[0] = "changed"
	if spec.Units()[0] == "changed" {
		t.Error("Units() shares its slice")
	}
	for _, typ := range []spec.PanelType{spec.Table, spec.Logs, spec.Geomap} {
		if !spec.InstantByDefault(typ) {
			t.Errorf("%s is not instant by default", typ)
		}
	}
	if spec.InstantByDefault(spec.Timeseries) {
		t.Error("timeseries is instant by default")
	}
}
