package tools

import "testing"

func TestContextRefusalWordsNameNoCode(t *testing.T) {
	for code, want := range map[string]string{
		ContextCodeSourceNotFound: "no such source",
		ContextCodeSourceDown:     "the source did not answer",
		CodeAdminsOnlyDatasource:  "only Admins may read this source",
		"something_new":           "the call was refused",
	} {
		if got := contextRefusalWords(code); got != want {
			t.Errorf("contextRefusalWords(%q) = %q, want %q", code, got, want)
		}
	}
}
