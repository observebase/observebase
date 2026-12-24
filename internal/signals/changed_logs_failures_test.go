package signals

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/observebase/observebase/internal/datasource"
	"github.com/observebase/observebase/internal/queryproxy"
	"github.com/observebase/observebase/pkg/telemetry"
)

func lokiOnly(answer func(string) ([]datasource.Frame, error), runner *fakeRunner) *Service {
	if runner.lists == nil {
		runner.lists = map[string]queryproxy.Services{"loki/logs": {Field: lokiField}}
	}
	return New(Deps{Datasources: visible{instance("loki", &fakeDS{kind: "loki", answer: answer})}, Runner: runner, Now: func() time.Time { return scenarioNow }})
}

func TestALogReadThatCannotBeMadeIsListedWithItsReason(t *testing.T) {
	t.Parallel()
	failing := func(match func(string) bool, err error) func(string) ([]datasource.Frame, error) {
		return func(text string) ([]datasource.Frame, error) {
			if match(text) {
				return nil, err
			}
			return lokiAnswer(text)
		}
	}
	cases := []struct {
		name   string
		answer func(string) ([]datasource.Frame, error)
		runner *fakeRunner
		code   string
	}{
		{"the services cannot be listed", lokiAnswer, &fakeRunner{failures: map[string]error{"loki/logs": datasource.ErrUnavailable}}, CodeUnavailable},
		{"no service label", lokiAnswer, &fakeRunner{lists: map[string]queryproxy.Services{"loki/logs": {}}}, CodeNoLogData},
		{"a service label that is no label name", lokiAnswer, &fakeRunner{lists: map[string]queryproxy.Services{"loki/logs": {Field: "bad label"}}}, CodeNoLogData},
		{"no lines", func(string) ([]datasource.Frame, error) { return nil, nil }, &fakeRunner{}, CodeNoLogData},
		{"the current window fails", failing(func(text string) bool { return strings.HasPrefix(text, "topk") && !strings.Contains(text, " offset ") }, datasource.ErrTimeout), &fakeRunner{}, CodeTimeout},
		{"the previous window fails", failing(func(text string) bool { return strings.Contains(text, " offset ") }, datasource.ErrAuthFailed), &fakeRunner{}, CodeCredentials},
	}
	for _, c := range cases {
		answer, err := lokiOnly(c.answer, c.runner).Changed(context.Background(), ChangedRequest{Signal: telemetry.Logs})
		if err != nil {
			t.Fatal(err)
		}
		if len(answer.Read) != 0 || len(answer.Unavailable) != 1 || answer.Unavailable[0].Code != c.code {
			t.Errorf("%s: read %d, unavailable %+v, want one with code %s", c.name, len(answer.Read), answer.Unavailable, c.code)
		}
	}
}

func TestTheRangeReadsOfALogReadingAreRefinements(t *testing.T) {
	t.Parallel()
	noSteps := func(text string) ([]datasource.Frame, error) {
		if strings.HasPrefix(text, "topk") {
			return lokiAnswer(text)
		}
		return nil, errors.New("the range read failed")
	}
	answer, err := lokiOnly(noSteps, &fakeRunner{}).Changed(context.Background(), ChangedRequest{Signal: telemetry.Logs})
	if err != nil {
		t.Fatal(err)
	}
	lines := movesBy(answer.Moves, MeasureLogLines)
	if len(lines) != 1 || len(lines[0].Points) != 0 || lines[0].Since != nil {
		t.Errorf("Loki lines moves = %+v, want one without points or since", lines)
	}
	wantMissing := []Unavailable{{Datasource: "loki", Signal: telemetry.Logs, Code: CodeFailed, Message: "The read failed"}}
	if len(answer.Read) != 1 || !slices.Equal(answer.Unavailable, wantMissing) {
		t.Errorf("Loki read %d, unavailable %+v, want the source read and its failed range read listed", len(answer.Read), answer.Unavailable)
	}

	ch := &fakeDS{kind: "clickhouse", answer: func(text string) ([]datasource.Frame, error) {
		if strings.Contains(text, "AS bucket") {
			return nil, errors.New("the range read failed")
		}
		return clickhouseLogsAnswer(text)
	}}
	service := New(Deps{Datasources: visible{instance("ch", ch)}, Runner: &fakeRunner{}, Now: func() time.Time { return scenarioNow }})
	answer, err = service.Changed(context.Background(), ChangedRequest{Signal: telemetry.Logs})
	if err != nil {
		t.Fatal(err)
	}
	lines = movesBy(answer.Moves, MeasureLogLines)
	if len(lines) != 1 || len(lines[0].Points) != 0 {
		t.Errorf("ClickHouse lines moves = %+v, want one without points", lines)
	}
	if len(answer.Read) != 1 || len(answer.Unavailable) != 1 || answer.Unavailable[0].Datasource != "ch" || answer.Unavailable[0].Signal != telemetry.Logs {
		t.Errorf("ClickHouse read %d, unavailable %+v, want the source read and its failed range read listed", len(answer.Read), answer.Unavailable)
	}
}

func TestAClickHouseLogReadWithNoRowsOrAFailureIsListedWithItsReason(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name   string
		answer func(string) ([]datasource.Frame, error)
		code   string
	}{
		{"no rows", func(string) ([]datasource.Frame, error) { return nil, nil }, CodeNoLogData},
		{"a failure", func(string) ([]datasource.Frame, error) { return nil, datasource.ErrForbiddenQuery }, CodeRefused},
	}
	for _, c := range cases {
		service := New(Deps{Datasources: visible{instance("ch", &fakeDS{kind: "clickhouse", answer: c.answer})}, Runner: &fakeRunner{}, Now: func() time.Time { return scenarioNow }})
		answer, err := service.Changed(context.Background(), ChangedRequest{Signal: telemetry.Logs})
		if err != nil {
			t.Fatal(err)
		}
		if len(answer.Unavailable) != 1 || answer.Unavailable[0].Code != c.code {
			t.Errorf("%s: unavailable %+v, want code %s", c.name, answer.Unavailable, c.code)
		}
	}
}

func manyServices(answer map[string]float64) func(string) ([]datasource.Frame, error) {
	return func(text string) ([]datasource.Frame, error) {
		if !strings.HasPrefix(text, "topk") {
			return nil, nil
		}
		var frames []datasource.Frame
		for name, lines := range answer {
			frames = append(frames, series(lokiLogs(name, "info"), at(12, 0), lines))
		}
		return frames, nil
	}
}

func TestPatternsAreReadForTheFiveBusiestServicesWithTwentyLinesAndKeepThreePerService(t *testing.T) {
	t.Parallel()
	lines := map[string]float64{"s1": 600, "s2": 500, "s3": 400, "s4": 300, "s5": 200, "s6": 100, "tiny": 10}
	var calls patternCalls
	runner := &fakeRunner{patterns: func(_ string, req queryproxy.PatternsRequest) (queryproxy.LogPatterns, error) {
		calls.add(req.Query.Text)
		if !req.Range.From.Equal(at(11, 0)) {
			return queryproxy.LogPatterns{}, nil
		}
		return queryproxy.LogPatterns{Patterns: []queryproxy.LogPattern{pattern("a <*>", 90), pattern("b <*>", 80), pattern("c <*>", 70), pattern("d <*>", 60)}}, nil
	}}

	answer, err := lokiOnly(manyServices(lines), runner).Changed(context.Background(), ChangedRequest{Signal: telemetry.Logs, Limit: MaxMoves})
	if err != nil {
		t.Fatal(err)
	}

	asked := calls.asked()
	slices.Sort(asked)
	var want []string
	for _, name := range []string{"s1", "s2", "s3", "s4", "s5"} {
		selector := `{service_name="` + name + `"}`
		want = append(want, selector, selector)
	}
	slices.Sort(want)
	if !slices.Equal(asked, want) {
		t.Errorf("patterns were asked for %v, want both windows of the five busiest services", asked)
	}
	perService := map[string]int{}
	for _, m := range movesBy(answer.Moves, MeasureNewLogPattern) {
		perService[m.Service]++
	}
	if fmt.Sprint(perService) != "map[s1:3 s2:3 s3:3 s4:3 s5:3]" {
		t.Errorf("new patterns per service = %v, want 3 each for the five", perService)
	}
}

func TestANewPatternWithUnreadableTimesStillAnswersAndAFailingPreviousWindowNamesNone(t *testing.T) {
	t.Parallel()
	odd := queryproxy.LogPattern{Pattern: "odd <*>", Count: 30, First: "not a time", Trend: []queryproxy.TrendBucket{{Start: "not a time", Count: 30}}}
	runner := &fakeRunner{patterns: func(_ string, req queryproxy.PatternsRequest) (queryproxy.LogPatterns, error) {
		if req.Range.From.Equal(at(11, 0)) {
			return queryproxy.LogPatterns{Patterns: []queryproxy.LogPattern{odd}}, nil
		}
		return queryproxy.LogPatterns{}, nil
	}}
	answer, err := lokiOnly(manyServices(map[string]float64{"s1": 600, "tiny": 10}), runner).Changed(context.Background(), ChangedRequest{Signal: telemetry.Logs})
	if err != nil {
		t.Fatal(err)
	}
	found := movesBy(answer.Moves, MeasureNewLogPattern)
	if len(found) != 1 || found[0].Since != nil || len(found[0].Points) != 0 {
		t.Errorf("new patterns = %+v, want one with no since and no points", found)
	}

	runner = &fakeRunner{patterns: func(_ string, req queryproxy.PatternsRequest) (queryproxy.LogPatterns, error) {
		if req.Range.From.Equal(at(11, 0)) {
			return queryproxy.LogPatterns{Patterns: []queryproxy.LogPattern{odd}}, nil
		}
		return queryproxy.LogPatterns{}, errors.New("the previous window failed")
	}}
	answer, err = lokiOnly(manyServices(map[string]float64{"s1": 600, "tiny": 10}), runner).Changed(context.Background(), ChangedRequest{Signal: telemetry.Logs})
	if err != nil {
		t.Fatal(err)
	}
	if found := movesBy(answer.Moves, MeasureNewLogPattern); len(found) != 0 {
		t.Errorf("new patterns = %+v, want none when the previous window cannot be read", found)
	}
}

func TestNoPatternIsNewWhenTheWindowsWereReadByDifferentPathsOrThePreviousWasSampled(t *testing.T) {
	t.Parallel()
	current := map[string][]queryproxy.LogPattern{"checkout": {pattern("connection to <*> refused", 40)}}
	cases := []struct {
		name  string
		shape func(current bool, got *queryproxy.LogPatterns)
		found int
	}{
		{"the same path both times", func(bool, *queryproxy.LogPatterns) {}, 1},
		{"Loki's index, then the server's clustering", func(current bool, got *queryproxy.LogPatterns) {
			got.Source = map[bool]string{true: "loki", false: "server"}[current]
		}, 0},
		{"a previous window sampled to its newest lines", func(current bool, got *queryproxy.LogPatterns) {
			if !current {
				got.LinesSampled = patternSample
			}
		}, 0},
		{"a previous window sampled below the cap", func(current bool, got *queryproxy.LogPatterns) {
			if !current {
				got.LinesSampled = patternSample - 1
			}
		}, 1},
	}
	for _, c := range cases {
		sc := newLogScenario(current, nil, false)
		inner := sc.runner.patterns
		sc.runner.patterns = func(uid string, req queryproxy.PatternsRequest) (queryproxy.LogPatterns, error) {
			got, err := inner(uid, req)
			c.shape(req.Range.From.Equal(at(11, 0)), &got)
			return got, err
		}
		answer, err := sc.service.Changed(context.Background(), ChangedRequest{Signal: telemetry.Logs, Datasources: []string{"loki"}, Limit: MaxMoves})
		if err != nil {
			t.Fatal(err)
		}
		if got := movesBy(answer.Moves, MeasureNewLogPattern); len(got) != c.found {
			t.Errorf("%s: new patterns = %v, want %d", c.name, showMoves(got), c.found)
		}
	}
}
