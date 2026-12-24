package tools

import "testing"

func TestAStepKeepsNoCallOfAToolThatCarriesGrafanaJSONOrAnMCPSourcesArguments(t *testing.T) {
	t.Parallel()
	for name, want := range map[string]bool{
		nameImportGrafana: false,
		nameCallMCPTool:   false,
		nameQueryRange:    true,
		nameSaveAnswer:    true,
		"unknown":         true,
	} {
		if got := RecordsCall(name); got != want {
			t.Errorf("RecordsCall(%q) = %v, want %v", name, got, want)
		}
	}
}
