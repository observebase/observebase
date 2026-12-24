package surface

import (
	"io/fs"
	"os"
	"reflect"
	"regexp"
	"strings"
	"testing"

	"github.com/goccy/go-yaml"
)

func TestOnlyAReleaseTagReachesSigning(t *testing.T) {
	t.Parallel()
	root := os.DirFS("../..")
	workflows, err := fs.Glob(root, ".github/workflows/*.yml")
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]any{"push": map[string]any{"tags": []any{"v*"}}}
	signing := 0
	for _, name := range workflows {
		text := read(t, root, name)
		if !strings.Contains(text, "id-token: write") && !strings.Contains(text, "write-all") {
			continue
		}
		signing++
		var workflow struct {
			On map[string]any `yaml:"on"`
		}
		if err := yaml.Unmarshal([]byte(text), &workflow); err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if !reflect.DeepEqual(workflow.On, want) {
			t.Errorf("%s can sign, so it may run only on a pushed v* tag, not on %v", name, workflow.On)
		}
	}
	if signing == 0 {
		t.Error("no workflow asks for id-token: write; the check no longer finds the one that signs")
	}
}

type workflowJobs struct {
	On   map[string]any `yaml:"on"`
	Jobs map[string]struct {
		Permissions map[string]string `yaml:"permissions"`
		Steps       []struct {
			Name string         `yaml:"name"`
			Uses string         `yaml:"uses"`
			Run  string         `yaml:"run"`
			With map[string]any `yaml:"with"`
		} `yaml:"steps"`
	} `yaml:"jobs"`
}

func workflowJobsOf(t *testing.T, name string) workflowJobs {
	t.Helper()
	var workflow workflowJobs
	if err := yaml.Unmarshal([]byte(read(t, os.DirFS("../.."), name)), &workflow); err != nil {
		t.Fatalf("%s: %v", name, err)
	}
	return workflow
}

func TestTheJobWhoseTokenCanWriteChecksOutNoPullRequestCode(t *testing.T) {
	t.Parallel()
	const name = ".github/workflows/vouch.yml"
	workflow := workflowJobsOf(t, name)
	if _, ok := workflow.On["pull_request_target"]; !ok || strings.Contains(read(t, os.DirFS("../.."), name), "pull_request.head") {
		t.Errorf("%s must run on pull_request_target and never name the head of the pull request", name)
	}
	checkouts := 0
	for _, job := range workflow.Jobs {
		for _, step := range job.Steps {
			if !strings.HasPrefix(step.Uses, "actions/checkout@") {
				continue
			}
			checkouts++
			if step.With["ref"] != "${{ github.event.repository.default_branch }}" {
				t.Errorf("step %q checks out %v, not the default branch", step.Name, step.With["ref"])
			}
		}
	}
	if checkouts == 0 {
		t.Errorf("%s checks nothing out; the check no longer finds the step it guards", name)
	}
}

func TestAJobThatCanSignRunsNoNpmCode(t *testing.T) {
	t.Parallel()
	npm := regexp.MustCompile(`\b(bun|bunx|npm|npx|node|setup-bun|setup-node)\b|\bmake\b`)
	signing := 0
	for name, job := range workflowJobsOf(t, ".github/workflows/release.yml").Jobs {
		if job.Permissions["id-token"] != "write" {
			continue
		}
		signing++
		for _, step := range job.Steps {
			if npm.MatchString(step.Uses + "\n" + step.Run) {
				t.Errorf("job %s can sign, and its step %q runs npm code: build that in the assets job", name, step.Name)
			}
		}
	}
	if signing != 2 {
		t.Errorf("%d jobs can sign, want promote and release", signing)
	}
}
