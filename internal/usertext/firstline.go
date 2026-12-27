package usertext

import (
	"strings"
	"unicode/utf8"
)

const FirstLineRunes = 200

func FirstLine(markdown string) string {
	for line := range strings.Lines(markdown) {
		if strings.TrimSpace(line) != "" {
			return cutRunes(strings.TrimLeft(strings.TrimSpace(line), "#>-* "), FirstLineRunes)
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
