package queryterms

import (
	"strconv"
	"strings"
)

type matcher struct {
	name, op, value      string
	valueStart, valueEnd int
}

type span struct{ start, end int }

func braceGroups(text string) []span {
	var out []span
	open := -1
	for i := 0; i < len(text); i++ {
		switch text[i] {
		case '"', '\'', '`':
			end := stringEnd(text, i)
			if end < 0 {
				return out
			}
			i = end - 1
		case '{':
			open = i
		case '}':
			if open >= 0 {
				out = append(out, span{open, i + 1})
				open = -1
			}
		}
	}
	return out
}

func stringEnd(text string, open int) int {
	quote := text[open]
	for i := open + 1; i < len(text); i++ {
		switch {
		case quote != '`' && text[i] == '\\':
			i++
		case text[i] == quote:
			return i + 1
		}
	}
	return -1
}

func skipSpace(text string, i int) int {
	for i < len(text) && strings.IndexByte(" \t\r\n", text[i]) >= 0 {
		i++
	}
	return i
}

func isQuote(c byte) bool { return c == '"' || c == '\'' || c == '`' }

func scanMatchers(text string, open int) []matcher {
	var out []matcher
	i := open + 1
	for i < len(text) {
		i = skipSpace(text, i)
		if i >= len(text) || text[i] == '}' {
			break
		}
		if text[i] == ',' {
			i++
			continue
		}
		m, next, ok := scanMatcher(text, i)
		if !ok {
			break
		}
		if m.op != "" {
			out = append(out, m)
		}
		i = next
	}
	return out
}

func scanMatcher(text string, i int) (matcher, int, bool) {
	var m matcher
	nameEnd := i
	if isQuote(text[i]) {
		nameEnd = stringEnd(text, i)
		if nameEnd < 0 {
			return m, 0, false
		}
		m.name, _ = unquote(text[i:nameEnd])
	} else {
		for nameEnd < len(text) && !strings.ContainsRune(" \t\r\n=!~,}", rune(text[nameEnd])) {
			nameEnd++
		}
		m.name = text[i:nameEnd]
	}
	j := skipSpace(text, nameEnd)
	if j >= len(text) || text[j] == ',' || text[j] == '}' {
		return m, j, true
	}
	for _, op := range []string{"=~", "!~", "!=", "="} {
		if strings.HasPrefix(text[j:], op) {
			m.op = op
			j = skipSpace(text, j+len(op))
			break
		}
	}
	if m.op == "" || j >= len(text) || !isQuote(text[j]) {
		return m, 0, false
	}
	end := stringEnd(text, j)
	if end < 0 {
		return m, 0, false
	}
	m.value, _ = unquote(text[j:end])
	m.valueStart, m.valueEnd = j, end
	return m, end, true
}

func unquote(literal string) (string, bool) {
	if len(literal) < 2 {
		return literal, false
	}
	inner := literal[1 : len(literal)-1]
	switch literal[0] {
	case '`':
		return inner, true
	case '\'':
		inner = strings.ReplaceAll(inner, `\'`, `'`)
		inner = strings.ReplaceAll(inner, `"`, `\"`)
	}
	out, err := strconv.Unquote(`"` + inner + `"`)
	if err != nil {
		return inner, false
	}
	return out, true
}
