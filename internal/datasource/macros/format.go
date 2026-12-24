package macros

import (
	"regexp"
	"slices"
	"strings"

	"github.com/observebase/observebase/internal/datasource"
	"github.com/observebase/observebase/pkg/spec"
)

var (
	promSafeTokens = []*regexp.Regexp{
		regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_:]*$`),
		regexp.MustCompile(`^[0-9]+(\.[0-9]+)?$`),
		regexp.MustCompile(`^([0-9]+(ms|s|m|h|d|w|y))+$`),
	}
	clickHouseSafeTokens = []*regexp.Regexp{
		regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*$`),
		regexp.MustCompile(`^[0-9]+(\.[0-9]+)?$`),
	}
	searchSafeTokens = []*regexp.Regexp{
		regexp.MustCompile(`^[A-Za-z0-9_*][A-Za-z0-9_.@*-]*$`),
	}

	singleQuoteEscaper = strings.NewReplacer(`\`, `\\`, `'`, `\'`)
	doubleQuoteEscaper = strings.NewReplacer(`\`, `\\`, `"`, `\"`)
	sqlStringEscaper   = strings.NewReplacer(`\`, `\\`, `'`, `''`)
)

func checkVariablePlace(query string, ref spec.Reference, c ctx) error {
	if c.kind == ctxQuotedIdent {
		return refErrorf(ref, "variable %s is not allowed in a quoted identifier", refLabel(ref))
	}
	if c.kind == ctxString && c.quote != '`' && oddBackslashesBefore(query, ref.Start) {
		return refErrorf(ref, "variable %s must not follow an escaping backslash", refLabel(ref))
	}
	if ref.Format != "" && !slices.Contains(spec.VariableFormats(), ref.Format) {
		return refErrorf(ref, "unknown format %q for variable %s", ref.Format, refLabel(ref))
	}
	return nil
}

func expandVariable(d Dialect, dsType spec.DatasourceType, query string, ref spec.Reference, c ctx, vars []datasource.Variable) (string, error) {
	if err := checkVariablePlace(query, ref, c); err != nil {
		return "", err
	}
	idx := slices.IndexFunc(vars, func(v datasource.Variable) bool { return v.Name == ref.Name })
	if idx < 0 {
		return "", refErrorf(ref, "unknown variable %s", refLabel(ref))
	}
	v := vars[idx]
	if v.Adhoc {
		return expandAdhoc(d, ref, c, v)
	}
	if v.AllValue {
		if len(v.Values) != 1 || hasControlByte(v.Values[0]) {
			return "", refErrorf(ref, "variable %s has an invalid allValue", refLabel(ref))
		}
		return escapeForContext(d, ref, c, "raw", v.Values[0], v.Values)
	}
	if err := checkValues(ref, v); err != nil {
		return "", err
	}
	if d == Elasticsearch && ref.Format == "" {
		return searchDefault(ref, c, v)
	}
	format := referenceFormat(d, query, ref, c)
	if err := checkNamePart(d, query, ref, c, format, v); err != nil {
		return "", err
	}
	regexMatcher := d == PromQL && c.kind == ctxString && c.matcher == matcherRegex
	text, err := applyFormat(ref, format, v, regexMatcher, allRegex(dsType, query, ref))
	if err != nil {
		return "", err
	}
	return escapeForContext(d, ref, c, format, text, v.Values)
}

func checkNamePart(d Dialect, query string, ref spec.Reference, c ctx, format string, v datasource.Variable) error {
	if format != "raw" || c.kind != ctxCode || !qualifiesName(d, ref) || !touchesDot(query, ref) {
		return nil
	}
	for _, value := range v.Values {
		if !clickHouseSafeTokens[0].MatchString(value) {
			return refErrorf(ref, "a value of %s is not a plain identifier, which a name next to a \".\" needs", refLabel(ref))
		}
	}
	return nil
}

func checkValues(ref spec.Reference, v datasource.Variable) error {
	if !v.All && len(v.Values) == 0 {
		return refErrorf(ref, "no value selected for %s", refLabel(ref))
	}
	if slices.ContainsFunc(v.Values, hasControlByte) {
		return refErrorf(ref, "variable %s has a value with a control character", refLabel(ref))
	}
	return nil
}

func searchDefault(ref spec.Reference, c ctx, v datasource.Variable) (string, error) {
	if len(v.Values) == 0 {
		return "", noValuesError(ref, v)
	}
	if c.kind == ctxString {
		if len(v.Values) != 1 {
			return "", refErrorf(ref, "variable %s needs one value inside a quoted string; use a format such as :pipe", refLabel(ref))
		}
		return doubleQuoteEscaper.Replace(v.Values[0]), nil
	}
	quoted := make([]string, len(v.Values))
	for i, value := range v.Values {
		quoted[i] = `"` + doubleQuoteEscaper.Replace(value) + `"`
	}
	if len(quoted) == 1 {
		return quoted[0], nil
	}
	return "(" + strings.Join(quoted, " OR ") + ")", nil
}

func expandAdhoc(d Dialect, ref spec.Reference, c ctx, v datasource.Variable) (string, error) {
	switch {
	case d == PromQL, d == Elasticsearch:
		return "", refErrorf(ref, "adhoc variable %s applies to every query on its datasource and cannot be referenced", refLabel(ref))
	case c.kind != ctxCode:
		return "", refErrorf(ref, "adhoc variable %s is only allowed in code", refLabel(ref))
	case ref.Format != "":
		return "", refErrorf(ref, "adhoc variable %s takes no format", refLabel(ref))
	}
	if len(v.Filters) == 0 {
		return "1 = 1", nil
	}
	condition, ok := ClickHouseAdhocCondition(v.Filters)
	if !ok {
		return "", refErrorf(ref, "adhoc variable %s has an invalid filter", refLabel(ref))
	}
	return condition, nil
}

func ClickHouseAdhocCondition(filters []datasource.AdhocFilter) (string, bool) {
	return ClickHouseAdhocScopes(datasource.AdhocScopes(filters))
}

func ClickHouseAdhocScopes(scopes []datasource.AdhocGroups) (string, bool) {
	rendered := make([]string, len(scopes))
	for i, groups := range scopes {
		alternatives := make([]string, len(groups))
		for j, group := range groups {
			terms := make([]string, len(group))
			for k, f := range group {
				term, ok := clickHouseAdhocTerm(f)
				if !ok {
					return "", false
				}
				terms[k] = term
			}
			alternatives[j] = "(" + strings.Join(terms, " AND ") + ")"
		}
		if len(alternatives) == 1 {
			rendered[i] = alternatives[0]
		} else {
			rendered[i] = "(" + strings.Join(alternatives, " OR ") + ")"
		}
	}
	if len(rendered) == 1 {
		return rendered[0], true
	}
	return "(" + strings.Join(rendered, " AND ") + ")", true
}

func clickHouseAdhocTerm(f datasource.AdhocFilter) (string, bool) {
	if !spec.IsColumnArg(f.Key) || hasControlByte(f.Value) {
		return "", false
	}
	value := "'" + sqlStringEscaper.Replace(f.Value) + "'"
	switch f.Op {
	case "=":
		return f.Key + " = " + value, true
	case "!=":
		return f.Key + " != " + value, true
	case "=~":
		return "match(" + f.Key + ", " + anchoredPattern(f.Value) + ")", true
	case "!~":
		return "NOT match(" + f.Key + ", " + anchoredPattern(f.Value) + ")", true
	case "<", ">":
		return clickHouseOrdering(f.Key, f.Op, f.Value, value), true
	}
	return "", false
}

func clickHouseOrdering(key, op, raw, quoted string) string {
	text := "toString(" + key + ")"
	asText := text + " " + op + " " + quoted
	if !datasource.IsAdhocNumber(raw) {
		return asText
	}
	numeric := "toFloat64OrNull(" + text + ") " + op + " " + raw
	return "if(match(" + text + ", '" + datasource.AdhocNumberPattern + "'), " + numeric + ", " + asText + ")"
}

func anchoredPattern(pattern string) string {
	return "'^(?s:" + sqlStringEscaper.Replace(pattern) + ")$'"
}

func oddBackslashesBefore(query string, offset int) bool {
	n := 0
	for i := offset - 1; i >= 0 && query[i] == '\\'; i-- {
		n++
	}
	return n%2 == 1
}

func hasControlByte(s string) bool {
	for i := range len(s) {
		if s[i] < 0x20 || s[i] == 0x7f {
			return true
		}
	}
	return false
}

func defaultFormat(d Dialect, c ctx) string {
	switch d {
	case PromQL:
		if c.kind == ctxString && c.matcher == matcherRegex {
			return "regex"
		}
		return "raw"
	case Elasticsearch:
		if c.kind == ctxString {
			return "raw"
		}
		return "doublequote"
	default:
		if c.kind == ctxString {
			return "raw"
		}
		return "sqlstring"
	}
}

func allRegex(dsType spec.DatasourceType, query string, ref spec.Reference) string {
	if dsType == spec.Loki && inStreamSelector(query, ref.Start) {
		return ".+"
	}
	return ".*"
}

func inStreamSelector(query string, offset int) bool {
	offset = min(offset, len(query))
	depth := 0
	var quote byte
	for i := 0; i < offset; i++ {
		ch := query[i]
		switch {
		case quote == '`':
			if ch == '`' {
				quote = 0
			}
		case quote != 0:
			switch ch {
			case '\\':
				i++
			case quote:
				quote = 0
			}
		case ch == '"' || ch == '\'' || ch == '`':
			quote = ch
		case ch == '{':
			depth++
		case ch == '}':
			depth--
		}
	}
	return depth > 0
}

func applyFormat(ref spec.Reference, format string, v datasource.Variable, regexMatcher bool, allText string) (string, error) {
	values := v.Values
	if format == "regex" && v.All {
		return allText, nil
	}
	if format == "raw" {
		return applyRaw(ref, v, regexMatcher)
	}
	if len(values) == 0 {
		return "", noValuesError(ref, v)
	}
	if regexMatcher && format != "regex" {
		if slices.Contains([]string{"singlequote", "doublequote", "sqlstring"}, format) {
			return "", refErrorf(ref, "format %q is not allowed in a regex matcher for variable %s", format, refLabel(ref))
		}
		values = quoteMetaEach(values)
	}
	switch format {
	case "csv":
		return strings.Join(values, ","), nil
	case "pipe":
		return strings.Join(values, "|"), nil
	case "regex":
		quoted := quoteMetaEach(values)
		if len(quoted) == 1 {
			return quoted[0], nil
		}
		return "(" + strings.Join(quoted, "|") + ")", nil
	case "singlequote":
		return quoteEach(values, '\'', singleQuoteEscaper), nil
	case "doublequote":
		return quoteEach(values, '"', doubleQuoteEscaper), nil
	case "sqlstring":
		return quoteEach(values, '\'', sqlStringEscaper), nil
	}
	return "", refErrorf(ref, "unknown format %q for variable %s", format, refLabel(ref))
}

func noValuesError(ref spec.Reference, v datasource.Variable) error {
	if v.All {
		return refErrorf(ref, "%s selects All but its value list is unavailable (empty, too many or too large values, or a value that cannot be substituted); use the regex format or narrow the variable query", refLabel(ref))
	}
	return refErrorf(ref, "%s has no values", refLabel(ref))
}

func applyRaw(ref spec.Reference, v datasource.Variable, regexMatcher bool) (string, error) {
	if v.All {
		return "", refErrorf(ref, "%s selects All; use a multi-value format", refLabel(ref))
	}
	if len(v.Values) != 1 {
		return "", refErrorf(ref, "%s has %d values; use a multi-value format", refLabel(ref), len(v.Values))
	}
	if regexMatcher && regexp.QuoteMeta(v.Values[0]) != v.Values[0] {
		return "", refErrorf(ref, "format \"raw\" is not allowed in a regex matcher for a value with regex metacharacters in %s", refLabel(ref))
	}
	return v.Values[0], nil
}

func quoteMetaEach(values []string) []string {
	quoted := make([]string, len(values))
	for i, value := range values {
		quoted[i] = regexp.QuoteMeta(value)
	}
	return quoted
}

func quoteEach(values []string, quote byte, escaper *strings.Replacer) string {
	quoted := make([]string, len(values))
	for i, value := range values {
		quoted[i] = string(quote) + escaper.Replace(value) + string(quote)
	}
	return strings.Join(quoted, ",")
}

func escapeInString(d Dialect, ref spec.Reference, c ctx, text string) (string, error) {
	switch {
	case d == PromQL && c.quote == '`':
		if strings.ContainsRune(text, '`') {
			return "", refErrorf(ref, "variable %s cannot contain a backtick in a raw string", refLabel(ref))
		}
		return text, nil
	case (d == PromQL || d == Elasticsearch) && c.quote == '"':
		return doubleQuoteEscaper.Replace(text), nil
	default:
		return singleQuoteEscaper.Replace(text), nil
	}
}

func safeTokens(d Dialect) []*regexp.Regexp {
	switch d {
	case ClickHouse:
		return clickHouseSafeTokens
	case Elasticsearch:
		return searchSafeTokens
	}
	return promSafeTokens
}

func escapeForContext(d Dialect, ref spec.Reference, c ctx, format, text string, values []string) (string, error) {
	if c.kind == ctxString {
		return escapeInString(d, ref, c, text)
	}
	switch format {
	case "doublequote":
		if d == ClickHouse {
			return "", refErrorf(ref, "format \"doublequote\" is not allowed in code for variable %s", refLabel(ref))
		}
		return text, nil
	case "singlequote", "sqlstring":
		if d == Elasticsearch {
			return "", refErrorf(ref, "format %q is not allowed in code for variable %s, because KQL and Lucene have no single-quoted strings; use the default format", format, refLabel(ref))
		}
		return text, nil
	case "regex":
		return "", refErrorf(ref, "format \"regex\" is not allowed in code for variable %s", refLabel(ref))
	}
	safe := safeTokens(d)
	for _, value := range values {
		if !slices.ContainsFunc(safe, func(re *regexp.Regexp) bool { return re.MatchString(value) }) {
			return "", refErrorf(ref, "a value of %s is not a valid identifier, number or duration for use in code", refLabel(ref))
		}
	}
	return text, nil
}
