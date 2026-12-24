package usertext

import (
	"regexp"
	"strings"
)

const (
	ShortTitleRunes    = 60
	minShortTitleRunes = 3
)

var observerMention = regexp.MustCompile(`(?i)(^|\s)@observer\b[:,]?`)

func ShortTitle(text string) string {
	var line string
	for l := range strings.Lines(text) {
		line = strings.Join(strings.Fields(observerMention.ReplaceAllString(l, " ")), " ")
		if line != "" {
			break
		}
	}
	runes := []rune(line)
	switch {
	case len(runes) < minShortTitleRunes:
		return ""
	case len(runes) <= ShortTitleRunes:
		return line
	}
	end := ShortTitleRunes
	if runes[end] != ' ' {
		for i := end - 1; i > end/2; i-- {
			if runes[i] == ' ' {
				end = i
				break
			}
		}
	}
	return strings.TrimRight(string(runes[:end]), " ,;:-") + "..."
}
