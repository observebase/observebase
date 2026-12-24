package grafana

import (
	"bytes"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/observebase/observebase/pkg/spec"
)

const maxFuzzSeedBytes = 16 << 10

func FuzzGrafanaImport(f *testing.F) {
	files, err := filepath.Glob("testdata/corpus/*/*.json")
	if err != nil || len(files) == 0 {
		f.Fatalf("no corpus: %v", err)
	}
	for _, file := range files {
		data, err := os.ReadFile(filepath.Clean(file))
		if err != nil {
			f.Fatal(err)
		}
		if len(data) <= maxFuzzSeedBytes {
			f.Add(data)
		}
	}
	opts := Options{Datasources: testDatasources}
	f.Fuzz(func(t *testing.T, raw []byte) {
		result, err := Convert(raw, opts)
		if err != nil {
			var refused *InputError
			if result != nil || !errors.As(err, &refused) || refused.Code == "" || refused.Message == "" {
				t.Fatalf("a refused import returned %v and %v, want only an input error", result, err)
			}
			return
		}
		written := encode(t, result)
		again, err := Convert(raw, opts)
		if err != nil {
			t.Fatalf("the second import is refused: %v", err)
		}
		if rewritten := encode(t, again); !bytes.Equal(written, rewritten) {
			t.Fatalf("two imports of one dashboard differ: %s", firstDifference(written, rewritten))
		}
		if result.Ready() != (result.Spec != nil) {
			t.Fatalf("ready is %t and the Spec is %v", result.Ready(), result.Spec)
		}
		if result.Spec != nil {
			if _, err := spec.Parse(encode(t, result.Spec)); err != nil {
				t.Fatalf("the imported Spec is not valid: %v", err)
			}
		}
	})
}

func encode(t *testing.T, value any) []byte {
	t.Helper()
	data, err := json.MarshalIndent(value, "", " ")
	if err != nil {
		t.Fatal(err)
	}
	return data
}
