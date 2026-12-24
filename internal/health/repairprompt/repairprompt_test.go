package repairprompt

import (
	"reflect"
	"strings"
	"testing"
)

func TestARepairPromptListsEachFailingPanelOnce(t *testing.T) {
	t.Parallel()
	prompt := strings.Join([]string{
		Prefix,
		PanelLine("p1", "Errors", "returns no data"),
		PanelLine("p2", "", "fails: timeout"),
		PanelLine("p1", "Errors", "fails again"),
		"- panel ",
		"- variable env fails",
	}, "\n")
	if !Is(prompt) || Is("Fix the dashboard\n"+prompt) {
		t.Fatalf("Is does not test the prefix")
	}
	if got, want := PanelLine("p1", "Errors", "x"), `- panel p1 ("Errors") x`; got != want {
		t.Errorf("PanelLine = %q, want %q", got, want)
	}
	if got, want := PanelIDs(prompt), []string{"p1", "p2"}; !reflect.DeepEqual(got, want) {
		t.Errorf("PanelIDs = %q, want %q", got, want)
	}
	if !strings.Contains(Prefix, "the last 7 days") {
		t.Errorf("Prefix does not name the check window: %q", Prefix)
	}
}

func TestBothRepairPromptsCountAsARepairAndAnythingElseDoesNot(t *testing.T) {
	t.Parallel()
	for prompt, want := range map[string]bool{
		Prefix + "\n- panel p1 fails": true,
		Unverified:                    true,
		Unverified + " And add one.":  false,
		"Fix the dashboard":           false,
	} {
		if got := Any(prompt); got != want {
			t.Errorf("Any(%q) = %v, want %v", prompt, got, want)
		}
	}
	if Is(Unverified) {
		t.Error("the prompt for unverified panels is read as the health check's")
	}
}
