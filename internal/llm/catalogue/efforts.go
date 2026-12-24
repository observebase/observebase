package catalogue

import (
	"regexp"
	"slices"
	"strconv"
)

var (
	claudeVersioned = regexp.MustCompile(`^claude-([a-z]+)-(\d+)(?:-(\d{1,2}))?(?:-\d{8})?$`)
	claudeLegacy    = regexp.MustCompile(`^claude-\d`)
)

var (
	everyClaudeEffort = []string{"low", "medium", "high", "xhigh", "max"}
	claudeNoXHigh     = []string{"low", "medium", "high", "max"}
	claudeBasic       = []string{"low", "medium", "high"}
)

func modelEfforts(model string, offered []string) []string {
	takes, known := claudeEfforts(model)
	if !known {
		return slices.Clone(offered)
	}
	out := []string{}
	for _, level := range offered {
		if slices.Contains(takes, level) {
			out = append(out, level)
		}
	}
	return out
}

func claudeEfforts(model string) ([]string, bool) {
	if claudeLegacy.MatchString(model) {
		return nil, true
	}
	m := claudeVersioned.FindStringSubmatch(model)
	if m == nil {
		return nil, false
	}
	major, _ := strconv.Atoi(m[2])
	minor, _ := strconv.Atoi(m[3])
	version := major*10 + minor
	switch m[1] {
	case "haiku":
		if version >= 55 {
			return everyClaudeEffort, true
		}
		return nil, true
	case "sonnet":
		switch {
		case version >= 50:
			return everyClaudeEffort, true
		case version >= 46:
			return claudeNoXHigh, true
		}
		return nil, true
	case "opus":
		switch {
		case version >= 47:
			return everyClaudeEffort, true
		case version == 46:
			return claudeNoXHigh, true
		case version == 45:
			return claudeBasic, true
		}
		return nil, true
	}
	return everyClaudeEffort, true
}

func takenOrNone(efforts []string, effort string) string {
	if slices.Contains(efforts, effort) {
		return effort
	}
	return ""
}
