package usertext

import (
	"strings"
	"unicode/utf8"
)

const FirstLineRunes = 200

func FirstLine(markdown string) string {
	return cutRunes(strings.TrimLeft(OpeningLine(markdown), "#>-* "), FirstLineRunes)
}

func OpeningLine(markdown string) string {
	for line := range strings.Lines(markdown) {
		if trimmed := strings.TrimSpace(line); trimmed != "" {
			return trimmed
		}
	}
	return ""
}

func cutRunes(s string, n int) string {
	if utf8.RuneCountInString(s) <= n {
		return s
	}
	return strings.TrimRight(string([]rune(s)[:n]), " \t")
}
