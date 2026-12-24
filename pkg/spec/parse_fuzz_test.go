package spec_test

import (
	"bytes"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/observebase/observebase/pkg/spec"
)

func FuzzSpecParse(f *testing.F) {
	for _, pattern := range []string{"*.json", "invalid/*/*.json"} {
		files, err := filepath.Glob(filepath.Join(examplesDir, pattern))
		if err != nil || len(files) == 0 {
			f.Fatalf("no examples match %s: %v", pattern, err)
		}
		for _, file := range files {
			data, err := os.ReadFile(filepath.Clean(file))
			if err != nil {
				f.Fatal(err)
			}
			f.Add(data)
		}
	}
	f.Add(specDoc("", panel("p", "timeseries", 0, 0, 3, 1, promQuery+`,"linearThreshold":1e1000001`)))
	f.Fuzz(func(t *testing.T, data []byte) {
		parsed, err := spec.Parse(data)
		if err != nil {
			var refused *spec.ValidationError
			if parsed != nil || !errors.As(err, &refused) || len(refused.Issues) == 0 {
				t.Fatalf("a refused document returned %v and %v, want only a validation error with issues", parsed, err)
			}
			return
		}
		written := encode(t, parsed)
		if len(written) > spec.MaxBytes {
			return
		}
		again, err := spec.Parse(written)
		if err != nil {
			t.Fatalf("the parsed document is refused when written and parsed again: %v\n%s", err, written)
		}
		if rewritten := encode(t, again); !bytes.Equal(written, rewritten) {
			t.Fatalf("the document changes when written and parsed again:\n%s\n%s", written, rewritten)
		}
		if changes := spec.Diff(parsed, again); len(changes) != 0 {
			t.Fatalf("Diff of a round trip = %+v", changes)
		}
	})
}

func encode(t *testing.T, d *spec.Dashboard) []byte {
	t.Helper()
	data, err := json.Marshal(d)
	if err != nil {
		t.Fatal(err)
	}
	return data
}
