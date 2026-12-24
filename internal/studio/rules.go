package studio

import (
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/observebase/observebase/internal/signals"
)

const (
	readingValue  = "value"
	readingNoData = RuleNoData
	readingError  = RuleError

	staleAfter = 5 * time.Minute
)

type reading struct {
	kind  string
	value float64
}

type ruleNow struct {
	state   string
	since   *time.Time
	episode bool
}

type ruleStep struct {
	state   string
	since   *time.Time
	value   *float64
	fire    bool
	resolve bool
}

func breaches(r RuleFilter, v float64) bool {
	if r.Comparison == ComparisonBelow {
		return v < r.Threshold
	}
	return v > r.Threshold
}

func holdOf(r RuleFilter) time.Duration { return time.Duration(r.HoldSeconds) * time.Second }

func stepRule(was ruleNow, r RuleFilter, now time.Time, rd reading) ruleStep {
	if rd.kind != readingValue {
		return ruleStep{state: rd.kind, since: sinceKept(was, now), value: nil}
	}
	value := rd.value
	if !breaches(r, value) {
		return ruleStep{state: RuleOK, value: &value, resolve: was.episode}
	}
	switch {
	case was.episode:
		return ruleStep{state: RuleFiring, since: was.since, value: &value}
	case was.state == RulePend && was.since != nil && now.Sub(*was.since) >= holdOf(r):
		return ruleStep{state: RuleFiring, since: was.since, value: &value, fire: true}
	case was.state == RulePend && was.since != nil:
		return ruleStep{state: RulePend, since: was.since, value: &value}
	case holdOf(r) == 0:
		return ruleStep{state: RuleFiring, since: &now, value: &value, fire: true}
	}
	return ruleStep{state: RulePend, since: &now, value: &value}
}

func sinceKept(was ruleNow, now time.Time) *time.Time {
	if was.episode && was.since != nil {
		return was.since
	}
	return &now
}

func readingOf(points []signals.Point, now time.Time) reading {
	if len(points) == 0 {
		return reading{kind: readingNoData}
	}
	last := points[len(points)-1]
	if now.Sub(last.At) > staleAfter {
		return reading{kind: readingNoData}
	}
	return reading{kind: readingValue, value: last.Value}
}

func ruleSentence(r RuleFilter) string {
	return fmt.Sprintf("%s for %s %s %s", r.Signal, r.Service, r.Comparison, formatNumber(r.Threshold))
}

func formatNumber(v float64) string {
	return strings.TrimRight(strings.TrimRight(strconv.FormatFloat(v, 'f', 2, 64), "0"), ".")
}
