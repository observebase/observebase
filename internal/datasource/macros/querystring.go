package macros

import (
	"encoding/json"
	"strings"

	"github.com/observebase/observebase/internal/kql"
	"github.com/observebase/observebase/pkg/spec"
)

type jsonFrame struct {
	array     bool
	key       string
	lastKey   string
	expectKey bool
}

func markQueryStrings(query string, regions []region, refs []spec.Reference) {
	if form, _, _ := kql.Classify(query, kql.FormKQL); form != kql.FormDSL {
		return
	}
	covered := newRefIndex(query, refs, nil).covered
	var w jsonWalk
	for i := range regions {
		r := &regions[i]
		if r.ctx.kind == ctxString {
			r.ctx.lucene = w.str(query[r.start:r.end])
			continue
		}
		for j := r.start; j < r.end; j++ {
			if !covered[j] {
				w.code(query[j])
			}
		}
	}
}

type jsonWalk struct {
	stack []jsonFrame
}

func (w *jsonWalk) str(quoted string) bool {
	if len(w.stack) == 0 || w.stack[len(w.stack)-1].array {
		return false
	}
	top := &w.stack[len(w.stack)-1]
	if top.expectKey {
		top.lastKey, top.expectKey = jsonKey(quoted), false
		return false
	}
	return top.key == "query_string" && top.lastKey == "query"
}

func (w *jsonWalk) code(ch byte) {
	n := len(w.stack)
	switch ch {
	case '{', '[':
		key := ""
		if n > 0 && !w.stack[n-1].array {
			key = w.stack[n-1].lastKey
		}
		w.stack = append(w.stack, jsonFrame{array: ch == '[', key: key, expectKey: ch == '{'})
	case '}', ']':
		if n > 0 {
			w.stack = w.stack[:n-1]
		}
	case ',':
		if n > 0 && !w.stack[n-1].array {
			w.stack[n-1].expectKey = true
		}
	}
}

func jsonKey(quoted string) string {
	var key string
	if err := json.Unmarshal([]byte(quoted), &key); err != nil {
		return quoted
	}
	return key
}

func expandInQueryString(d Dialect, dsType spec.DatasourceType, query string, ref spec.Reference, open int, env Env) (string, error) {
	inPhrase, escaped := lucenePosition(query[open+1 : ref.Start])
	if escaped {
		return "", refErrorf(ref, "reference %s must not follow an escaping backslash", refLabel(ref))
	}
	inner := ctx{kind: ctxCode}
	if inPhrase {
		inner = ctx{kind: ctxString, quote: '"'}
	}
	out, err := expandRef(d, dsType, query, ref, inner, env)
	if err != nil {
		return "", err
	}
	return doubleQuoteEscaper.Replace(out), nil
}

func lucenePosition(raw string) (inPhrase, escaped bool) {
	for i := 0; i < len(raw); i++ {
		ch := raw[i]
		if ch == '\\' && i+1 < len(raw) {
			i++
			switch raw[i] {
			case '"', '\\':
				ch = raw[i]
			case 'u':
				ch = 0
				if i+5 <= len(raw) {
					switch strings.ToLower(raw[i+1 : i+5]) {
					case "0022":
						ch = '"'
					case "005c":
						ch = '\\'
					}
					i += 4
				}
			default:
				ch = 0
			}
		}
		switch {
		case escaped:
			escaped = false
		case ch == '\\':
			escaped = true
		case ch == '"':
			inPhrase = !inPhrase
		}
	}
	return inPhrase, escaped
}
