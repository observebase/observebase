package provision_test

import (
	"io/fs"
	"os"
	"strings"
	"testing"

	"github.com/observebase/observebase/internal/taste"
	"github.com/observebase/observebase/pkg/spec"
)

var referenceDirs = []string{"../../deploy/compose/dashboards", "../../deploy/helm/observebase/dashboards"}

func TestReferenceDashboardsFollowTheLayoutRules(t *testing.T) {
	t.Parallel()
	found := 0
	for _, dir := range referenceDirs {
		fsys := os.DirFS(dir)
		err := fs.WalkDir(fsys, ".", func(path string, d fs.DirEntry, err error) error {
			if err != nil || d.IsDir() || !strings.HasSuffix(path, ".json") {
				return err
			}
			found++
			raw, err := fs.ReadFile(fsys, path)
			if err != nil {
				return err
			}
			dash, err := spec.Parse(raw)
			if err != nil {
				t.Errorf("%s/%s does not parse: %v", dir, path, err)
				return nil
			}
			for _, j := range taste.Judge(dash) {
				for _, failure := range j.Failed {
					t.Errorf("%s/%s breaks %s: %s", dir, path, j.Rule, failure)
				}
			}
			return nil
		})
		if err != nil {
			t.Fatalf("walk %s: %v", dir, err)
		}
	}
	if found < 2 {
		t.Fatalf("found %d reference dashboards, want the demo overview and the internals dashboard", found)
	}
}
