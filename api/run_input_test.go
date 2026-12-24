package api_test

import (
	"encoding/json"
	"io/fs"
	"os"
	"testing"

	"github.com/observebase/observebase/api"
)

func TestRunInputGoldensMatchTheContract(t *testing.T) {
	t.Parallel()
	doc, err := api.Load(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	ref, ok := doc.Components.Schemas["RunInputV1"]
	if !ok {
		t.Fatal("the contract has no RunInputV1")
	}
	goldens := os.DirFS("../spec/examples/run_input")
	files, err := fs.Glob(goldens, "*.json")
	if err != nil || len(files) == 0 {
		t.Fatalf("no goldens: %v", err)
	}
	for _, file := range files {
		t.Run(file, func(t *testing.T) {
			t.Parallel()
			raw, err := fs.ReadFile(goldens, file)
			if err != nil {
				t.Fatal(err)
			}
			var v any
			if err := json.Unmarshal(raw, &v); err != nil {
				t.Fatal(err)
			}
			if err := ref.Value.VisitJSON(v); err != nil {
				t.Error(err)
			}
		})
	}
}

func TestRunInputRefusesWhatTheServerNeverSends(t *testing.T) {
	t.Parallel()
	doc, err := api.Load(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	ref := doc.Components.Schemas["RunInputV1"]
	if err := ref.Value.VisitJSON(map[string]any{"version": "run_input.v2"}); err == nil {
		t.Fatal("a body without its layers was accepted")
	}
}
