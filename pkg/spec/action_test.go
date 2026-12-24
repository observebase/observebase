package spec_test

import (
	"net/http"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/observebase/observebase/pkg/spec"
)

func actionEnv() spec.ActionEnv {
	n := 2.5
	return spec.ActionEnv{
		Variables: map[string][]string{"pod": {"a b", "c'd"}, "env": {"prod"}, "none": {}},
		From:      time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC),
		To:        time.Date(2026, 1, 2, 4, 4, 5, 0, time.UTC),
		User:      spec.ActionUser{ID: "u1", Email: "ana@example.com", Name: "Ana"},
		Value:     spec.ActionValue{Raw: "0.93", Text: "93%", Numeric: &n},
		Fields:    map[string]string{"host": "web-1"},
		Inputs:    map[string]string{"reason": "load & heat"},
	}
}

func TestAnActionExpandsIntoARequest(t *testing.T) {
	t.Parallel()
	a := spec.Action{
		URL:       "https://API.example.com/pods/${pod}/restart?env=$env&by=${__user.login}",
		Query:     []spec.ActionParam{{Name: "from", Value: "${__from:date:seconds}"}, {Name: "why", Value: "$reason"}},
		Headers:   []spec.ActionParam{{Name: "X-Pods", Value: "${pod:singlequote}"}, {Name: "X-User", Value: "${__user.name} ${__user.id} ${__user.email}"}},
		Body:      `{"pods":"${pod:doublequote}","value":${__value.numeric},"raw":"${__value.raw}","text":"${__value.text}","host":"${__data.fields.host}","to":"${__to}"}`,
		Variables: []spec.ActionVariable{{Key: "reason", Name: "Reason"}},
	}
	got, err := spec.ExpandAction(a, actionEnv())
	if err != nil {
		t.Fatal(err)
	}
	want := spec.ExpandedAction{
		Method: "POST",
		URL:    "https://API.example.com/pods/a%20b%2Cc%27d/restart?env=prod&by=ana%40example.com&from=1767323045&why=load+%26+heat",
		Host:   "api.example.com",
		Header: http.Header{"X-Pods": {`'a b','c\'d'`}, "X-User": {"Ana u1 ana@example.com"}, "Content-Type": {"application/json"}},
		Body:   []byte(`{"pods":"\"a b\",\"c'd\"","value":2.5,"raw":"0.93","text":"93%","host":"web-1","to":"1767326645000"}`),
	}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("ExpandAction =\n%+v\n%s\nwant\n%+v\n%s", got, got.Body, want, want.Body)
	}
}

func TestActionValuesAreFormattedAndEscapedForTheBody(t *testing.T) {
	t.Parallel()
	cases := []struct {
		contentType, body, want string
	}{
		{"text/plain", "${pod:regex} ${env:regex} ${pod:pipe} ${pod:raw} ${pod:csv} ${pod:sqlstring}", `(a b|c'd) prod a b|c'd a b,c'd a b,c'd 'a b','c''d'`},
		{"application/x-www-form-urlencoded", "pod=${pod}&env=$env", "pod=a+b%2Cc%27d&env=prod"},
	}
	for _, c := range cases {
		got, err := spec.ExpandAction(spec.Action{Method: "PUT", URL: "https://x.example", ContentType: c.contentType, Body: c.body}, actionEnv())
		if err != nil || string(got.Body) != c.want || got.Method != "PUT" || got.Header.Get("Content-Type") != c.contentType {
			t.Errorf("%s body = %q, %v", c.contentType, got.Body, err)
		}
	}
	got, err := spec.ExpandAction(spec.Action{URL: "https://x.example/a?b=1", Query: []spec.ActionParam{{Name: "c d", Value: "e"}}}, spec.ActionEnv{})
	if err != nil || got.URL != "https://x.example/a?b=1&c+d=e" || got.Body != nil || len(got.Header) != 0 {
		t.Errorf("no body = %+v, %v", got, err)
	}
	n := 0.125
	got, err = spec.ExpandAction(spec.Action{URL: "?q=${pod}&n=${__value.numeric}"}, spec.ActionEnv{Variables: map[string][]string{"pod": {"a b"}}, Value: spec.ActionValue{Numeric: &n}})
	if err != nil || got.URL != "?q=a+b&n=0.125" {
		t.Errorf("a query-only url = %+v, %v", got, err)
	}
}

func TestAnActionThatCannotExpandIsRefused(t *testing.T) {
	t.Parallel()
	env := actionEnv()
	env.Value.Numeric = nil
	cases := []struct {
		action spec.Action
		env    spec.ActionEnv
		want   string
	}{
		{spec.Action{URL: "https://[::1"}, env, "action url is not a valid address"},
		{spec.Action{URL: "https://$host/x"}, spec.ActionEnv{Variables: map[string][]string{"host": {"evil.example"}}}, "action url changed its scheme or host after expansion"},
		{spec.Action{URL: "https://$host/x"}, spec.ActionEnv{Variables: map[string][]string{"host": {"a b"}}}, "action url is not a valid address after expansion"},
		{spec.Action{URL: "https://x.example/pods/$dot/restart"}, spec.ActionEnv{Variables: map[string][]string{"dot": {".."}}}, "action url expanded into a dot segment"},
		{spec.Action{URL: "https://x.example/pods/$dot/restart"}, spec.ActionEnv{Variables: map[string][]string{"dot": {"."}}}, "action url expanded into a dot segment"},
		{spec.Action{URL: "https://x.example/pods/.$dot"}, spec.ActionEnv{Variables: map[string][]string{"dot": {"."}}}, "action url expanded into a dot segment"},
		{spec.Action{URL: "https://x.example/$missing"}, env, `variable "missing" has no value`},
		{spec.Action{URL: "https://x.example/$none"}, env, `variable "none" has no value`},
		{spec.Action{URL: "https://x.example/${pod:bogus}"}, env, `unknown format "bogus" in reference to "pod"`},
		{spec.Action{URL: "https://x.example/${__from:QQ}"}, env, `invalid date format "QQ"`},
		{spec.Action{URL: "https://x.example/${__value.numeric}"}, env, "__value.numeric has no value"},
		{spec.Action{URL: "https://x.example/${__data.fields.cpu}"}, env, "__data.fields.cpu has no value"},
		{spec.Action{URL: "https://x.example/${pod"}, env, `unterminated "${" at offset 18`},
		{spec.Action{URL: "https://x.example", Query: []spec.ActionParam{{Name: "q", Value: "$missing"}}}, env, `variable "missing" has no value`},
		{spec.Action{URL: "https://x.example", Headers: []spec.ActionParam{{Name: "X", Value: "$missing"}}}, env, `variable "missing" has no value`},
		{spec.Action{URL: "https://x.example", Headers: []spec.ActionParam{{Name: "X-Pod", Value: "$crlf"}}}, spec.ActionEnv{Variables: map[string][]string{"crlf": {"a\r\nb"}}}, `header "X-Pod" holds a line break or NUL after expansion`},
		{spec.Action{URL: "https://x.example", ContentType: "application/xml", Body: "<a/>"}, env, `unsupported action content type "application/xml"`},
		{spec.Action{URL: "https://x.example", Body: `{"pod":$pod}`}, env, "action body is not valid JSON after expansion"},
		{spec.Action{URL: "https://x.example", Body: `$missing`}, env, `variable "missing" has no value`},
		{spec.Action{URL: "https://x.example", Variables: []spec.ActionVariable{{Key: "why"}}}, spec.ActionEnv{}, `action variable "why" has no value`},
	}
	for _, c := range cases {
		if _, err := spec.ExpandAction(c.action, c.env); err == nil || err.Error() != c.want {
			t.Errorf("ExpandAction(%+v) = %v, want %s", c.action, err, c.want)
		}
	}
	for _, value := range []string{"...", "a..", "..a", ".a", "a/..", "%2e%2e"} {
		got, err := spec.ExpandAction(spec.Action{URL: "https://x.example/pods/$v/restart"}, spec.ActionEnv{Variables: map[string][]string{"v": {value}}})
		if err != nil || !strings.HasPrefix(got.URL, "https://x.example/pods/") || strings.Contains(got.URL, "/../") {
			t.Errorf("value %q = %+v, %v", value, got, err)
		}
	}
	queried, err := spec.ExpandAction(spec.Action{URL: "https://x.example/pods?dir=$v"}, spec.ActionEnv{Variables: map[string][]string{"v": {".."}}})
	if err != nil || queried.URL != "https://x.example/pods?dir=.." {
		t.Errorf("a dot value in the query = %+v, %v", queried, err)
	}
	got, err := spec.ExpandAction(spec.Action{URL: "https://x.example/$why", Variables: []spec.ActionVariable{{Key: "why"}}}, spec.ActionEnv{Inputs: map[string]string{"why": "ok"}})
	if err != nil || got.URL != "https://x.example/ok" {
		t.Errorf("an input with no variables = %+v, %v", got, err)
	}
}

func TestActionReferencesAcceptAnyNameAndFormat(t *testing.T) {
	t.Parallel()
	got, err := spec.ActionReferences("$a ${__data.fields.my field:csv} $ $9")
	want := []spec.Reference{
		{Kind: spec.VariableRef, Name: "a", Start: 0, End: 2},
		{Kind: spec.MacroRef, Name: "__data.fields.my field", Format: "csv", Start: 3, End: 32},
	}
	if err != nil || !reflect.DeepEqual(got, want) {
		t.Errorf("ActionReferences = %+v, %v", got, err)
	}
	for template, msg := range map[string]string{"x ${}": `invalid reference "${}" at offset 2`, "${a:}": `invalid reference "${a:}" at offset 0`} {
		if _, err := spec.ActionReferences(template); err == nil || err.Error() != msg {
			t.Errorf("ActionReferences(%q) = %v", template, err)
		}
	}
}
