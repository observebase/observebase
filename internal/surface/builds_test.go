package surface

import (
	"os"
	"os/exec"
	"slices"
	"strings"
	"testing"

	"github.com/goccy/go-yaml"
)

const msgpackOff = "nomsgpack"

func goBuildCommands(text string) []string {
	var out []string
	for line := range strings.SplitSeq(strings.ReplaceAll(text, "\\\n", " "), "\n") {
		if strings.Contains(line, "go build") {
			out = append(out, line)
		}
	}
	return out
}

func TestEveryBuildDropsMsgpack(t *testing.T) {
	t.Parallel()
	root := os.DirFS("../..")
	for _, name := range []string{"Makefile", "Dockerfile"} {
		commands := goBuildCommands(read(t, root, name))
		if len(commands) == 0 {
			t.Errorf("%s has no go build", name)
		}
		for _, command := range commands {
			if !strings.Contains(command, "-tags "+msgpackOff) {
				t.Errorf("%s builds without -tags %s: %s", name, msgpackOff, strings.TrimSpace(command))
			}
		}
	}

	var release struct {
		Builds []struct {
			ID   string   `yaml:"id"`
			Tags []string `yaml:"tags"`
		} `yaml:"builds"`
	}
	if err := yaml.Unmarshal([]byte(read(t, root, ".goreleaser.yaml")), &release); err != nil {
		t.Fatal(err)
	}
	if len(release.Builds) == 0 {
		t.Error(".goreleaser.yaml has no builds")
	}
	for _, build := range release.Builds {
		if !slices.Contains(build.Tags, msgpackOff) {
			t.Errorf(".goreleaser.yaml build %q has no %s tag", build.ID, msgpackOff)
		}
	}

	list := exec.CommandContext(t.Context(), "go", "list", "-deps", "-tags", msgpackOff, "./cmd/observebase-server", "./cmd/observebase")
	list.Dir = "../.."
	deps, err := list.Output()
	if err != nil {
		t.Fatal(err)
	}
	for dep := range strings.SplitSeq(string(deps), "\n") {
		if strings.HasPrefix(dep, "github.com/ugorji/") {
			t.Errorf("a shipped binary still links %s with -tags %s", dep, msgpackOff)
		}
	}
}

func TestGoBuildCommandsJoinContinuedLines(t *testing.T) {
	t.Parallel()
	text := "RUN CGO_ENABLED=0 \\\n    go build -trimpath \\\n    -o /out/x ./cmd/x\nRUN echo done\nserver:\n\t$(GO_BUILD) -o bin/x\n"
	got := goBuildCommands(text)
	want := []string{"RUN CGO_ENABLED=0      go build -trimpath      -o /out/x ./cmd/x"}
	if !slices.Equal(got, want) {
		t.Errorf("goBuildCommands = %q, want %q", got, want)
	}
}
