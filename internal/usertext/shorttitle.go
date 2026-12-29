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

var (
	codeFence    = regexp.MustCompile("^\\s*(```|~~~)")
	lineMark     = regexp.MustCompile(`^\s*(?:(?:#{1,6}|>|[-*+]|\d+[.)])\s+)+(?:\[[ xX]\]\s+)?`)
	linkMark     = regexp.MustCompile(`!?\[([^\]]*)\]\([^()\s]*\)`)
	codeSpan     = regexp.MustCompile("`([^`]+)`")
	pairedMark   = regexp.MustCompile(`\*\*([^\s*](?:[^*]*[^\s*])?)\*\*|~~([^~]+)~~`)
	emphasisMark = regexp.MustCompile(`(^|[^\w*])\*([\p{L}\p{N}](?:[^*]*[\p{L}\p{N}])?)\*`)
)

func withoutMarkdown(line string) string {
	line = lineMark.ReplaceAllString(line, "")
	line = linkMark.ReplaceAllString(line, "$1")
	var plain strings.Builder
	from := 0
	for _, at := range codeSpan.FindAllStringSubmatchIndex(line, -1) {
		plain.WriteString(withoutEmphasis(line[from:at[0]]))
		plain.WriteString(line[at[2]:at[3]])
		from = at[1]
	}
	plain.WriteString(withoutEmphasis(line[from:]))
	return plain.String()
}

func withoutEmphasis(text string) string {
	return emphasisMark.ReplaceAllString(pairedMark.ReplaceAllString(text, "$1$2"), "$1$2")
}

func ShortTitle(text string) string {
	var line string
	for l := range strings.Lines(text) {
		if codeFence.MatchString(l) {
			continue
		}
		l = withoutMarkdown(l)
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
