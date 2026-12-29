package usertext

import (
	"strings"
	"testing"
)

func TestTheFirstLineIsReadWithoutItsMarkdownMarks(t *testing.T) {
	t.Parallel()
	for text, want := range map[string]string{
		"":                       "",
		"\n  \n":                 "",
		"\n## Errors rose\nmore": "Errors rose",
		"- one\n- two":           "one",
		"***\nafter":             "",
		strings.Repeat("a", 300): strings.Repeat("a", FirstLineRunes),
	} {
		if got := FirstLine(text); got != want {
			t.Errorf("FirstLine(%q) = %q, want %q", text, got, want)
		}
	}
}
