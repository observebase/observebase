package prometheus_test

import (
	"errors"
	"reflect"
	"strconv"
	"strings"
	"testing"

	"github.com/observebase/observebase/internal/datasource"
)

const namesPath = "/api/v1/label/__name__/values"

func span(query, part string) (int, int) {
	start := strings.Index(query, part)
	return start, start + len(part)
}

func TestLintMarksEveryMetricWithNoRecentData(t *testing.T) {
	t.Parallel()
	f := newFake(t)
	f.answer(namesPath, 200, `{"status":"success","data":`+strs("http_requests_total", "present")+`}`)
	d := open(t, f)
	query := `rate(http_requests_total[5m]) / on() gone_total + {__name__="braced"} + {"__name__" = "quoted"} + {job="x", __name__="late"} + present + gone_total`
	diags, err := d.Lint(t.Context(), query)
	if err != nil {
		t.Fatal(err)
	}
	var want []datasource.Diagnostic
	for _, part := range []struct{ name, text string }{
		{"gone_total", "gone_total"},
		{"braced", `"braced"`},
		{"quoted", `"quoted"`},
		{"late", `"late"`},
	} {
		start, end := span(query, part.text)
		want = append(want, datasource.Diagnostic{Severity: datasource.SeverityError, Message: "metric " + strconv.Quote(part.name) + " has no data in the last hour", Start: start, End: end})
	}
	if !reflect.DeepEqual(diags, want) {
		t.Errorf("diagnostics = %+v\nwant %+v", diags, want)
	}
	form := f.last(t, namesPath).Form
	wantMatchers := []string{`{__name__="http_requests_total"}`, `{__name__="gone_total"}`, `{__name__="braced"}`, `{__name__="quoted"}`, `{__name__="late"}`, `{__name__="present"}`}
	if !reflect.DeepEqual(form["match[]"], wantMatchers) || form.Get("start") == "" || form.Get("end") == "" {
		t.Errorf("form = %v", form)
	}
}

func TestLintChecksAtMostTwentyMetrics(t *testing.T) {
	t.Parallel()
	f := newFake(t)
	f.answer(namesPath, 200, `{"status":"success","data":[]}`)
	d := open(t, f)
	parts := make([]string, 25)
	for i := range parts {
		parts[i] = "m" + strconv.Itoa(i)
	}
	diags, err := d.Lint(t.Context(), strings.Join(parts, " + "))
	if err != nil || len(diags) != 20 {
		t.Fatalf("diagnostics = %d, %v", len(diags), err)
	}
	if n := len(f.last(t, namesPath).Form["match[]"]); n != 20 {
		t.Errorf("matchers = %d", n)
	}
}

func TestLintReportsSyntaxWithoutAskingTheStore(t *testing.T) {
	t.Parallel()
	f := newFake(t)
	d := open(t, f)
	for name, tc := range map[string]struct {
		query    string
		severity datasource.Severity
		prefix   string
		inside   string
	}{
		"parse":           {"sum(rate(x[5m])", datasource.SeverityError, "", ""},
		"in a variable":   {"rate(x[$window])", datasource.SeverityWarning, "could not lint around a variable: ", "$window"},
		"unclosed brace":  {"up{job=", datasource.SeverityError, "", ""},
		"broken variable": {"up + ${", datasource.SeverityError, "", ""},
	} {
		diags, err := d.Lint(t.Context(), tc.query)
		if err != nil || len(diags) != 1 {
			t.Errorf("%s: diagnostics = %+v, %v", name, diags, err)
			continue
		}
		got := diags[0]
		if got.Severity != tc.severity || !strings.HasPrefix(got.Message, tc.prefix) || got.Message == tc.prefix || got.End < got.Start || got.End > len(tc.query) {
			t.Errorf("%s: diagnostic = %+v", name, got)
		}
		if tc.inside != "" {
			start, end := span(tc.query, tc.inside)
			if got.Start < start || got.Start >= end {
				t.Errorf("%s: span %d-%d does not start in %d-%d", name, got.Start, got.End, start, end)
			}
		}
	}
	for _, query := range []string{"vector(1) + 2", "rate($metric[5m])", `{job="x"}`, `{__name__=~"up|down"}`} {
		diags, err := d.Lint(t.Context(), query)
		if err != nil || len(diags) != 0 {
			t.Errorf("%s: diagnostics = %+v, %v", query, diags, err)
		}
	}
	if n := len(f.recorded()); n != 0 {
		t.Errorf("%d calls were sent", n)
	}
}

func TestLintWarnsWhenExistenceCannotBeChecked(t *testing.T) {
	t.Parallel()
	f := newFake(t)
	f.answer(namesPath, 400, `{"status":"error","errorType":"bad_data","error":"match[] is invalid"}`)
	d := open(t, f)
	diags, err := d.Lint(t.Context(), "up")
	want := []datasource.Diagnostic{{Severity: datasource.SeverityWarning, Message: "could not check metric existence: match[] is invalid"}}
	if err != nil || !reflect.DeepEqual(diags, want) {
		t.Errorf("refused = %+v, %v", diags, err)
	}
	f.answer(namesPath, 503, `{"status":"error","error":"down"}`)
	if _, err := d.Lint(t.Context(), "up"); !errors.Is(err, datasource.ErrUnavailable) {
		t.Errorf("down = %v", err)
	}
	f.answer(namesPath, 200, `{"status":"success","data":{}}`)
	if _, err := d.Lint(t.Context(), "up"); !unreadable(err) {
		t.Errorf("unreadable = %v", err)
	}
}
