package skill

import (
	"os"
	"strings"
	"testing"
)

func TestTheSkillBodyIsTheFileWithoutItsFrontMatter(t *testing.T) {
	t.Parallel()
	raw, err := os.ReadFile("observebase/SKILL.md")
	if err != nil {
		t.Fatal(err)
	}
	if string(File()) != string(raw) {
		t.Fatalf("File is not the embedded SKILL.md")
	}
	f := File()
	f[0] = 'x'
	if File()[0] != '-' {
		t.Errorf("File returned shared bytes")
	}
	if !strings.HasPrefix(string(raw), "---\nname: "+Name+"\n") {
		t.Errorf("front matter does not name the skill %q", Name)
	}
	if !strings.HasPrefix(Body(), "# /observebase\n") || strings.Contains(Body(), "description: ") {
		t.Errorf("Body starts %q", Body()[:20])
	}
}

func TestThePromptAppendsTheAskOnlyWhenThereIsOne(t *testing.T) {
	t.Parallel()
	if Prompt("  \n") != Body() {
		t.Errorf("an empty ask changed the prompt")
	}
	if got, want := Prompt(" why is p99 up? "), Body()+"\n\n## The ask\n\nwhy is p99 up?"; got != want {
		t.Errorf("Prompt ends %q", got[len(got)-40:])
	}
}

func TestBodyOfNeedsClosedFrontMatter(t *testing.T) {
	t.Parallel()
	if got := bodyOf([]byte("---\nname: x\n---\n\n\nBody\n")); got != "Body\n" {
		t.Errorf("bodyOf = %q", got)
	}
	for in, want := range map[string]string{
		"Body":               "skill file has no front matter",
		"---\nname: x\nBody": "skill file front matter is not closed",
	} {
		func() {
			defer func() {
				if r := recover(); r != want {
					t.Errorf("bodyOf(%q) panic = %v, want %q", in, r, want)
				}
			}()
			bodyOf([]byte(in))
		}()
	}
}

func TestTheInvestigatePromptSaysWhatToDoAboutAMissingOrCutQuestion(t *testing.T) {
	t.Parallel()
	if got := Investigate("  "); !strings.HasPrefix(got, investigate) || !strings.HasSuffix(got, questionMissing) {
		t.Errorf("with no question the prompt ends %q", got[len(got)-80:])
	}
	if got := Investigate(" why? "); !strings.HasSuffix(got, "\n\nwhy?\n\n"+questionCut) {
		t.Errorf("with a question the prompt ends %q", got[len(got)-120:])
	}
}
