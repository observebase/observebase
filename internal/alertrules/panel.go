package alertrules

import (
	"context"
	"encoding/json"
	"errors"
	"maps"
	"math"
	"slices"
	"strings"
	"time"
	"unicode"

	"github.com/jackc/pgx/v5/pgtype"

	"github.com/observebase/observebase/internal/dashboards"
	"github.com/observebase/observebase/internal/datasource"
	"github.com/observebase/observebase/internal/db"
	"github.com/observebase/observebase/internal/folders"
	"github.com/observebase/observebase/internal/queryproxy"
	"github.com/observebase/observebase/pkg/spec"
)

const (
	KindPanel = "panel"

	defaultWindow = 15 * time.Minute
	minWindow     = 5 * time.Minute
	maxWindow     = 6 * time.Hour
	pointEvery    = time.Minute

	maxLabelRunes = 200
)

var (
	errDuplicateSeries = errors.New("the panel gives several rows the same labels")
	errIncomplete      = errors.New("the panel's result is incomplete")
	errPanelGone       = invalid("the dashboard or panel does not exist, or not everyone in the workspace can read it and its datasources; a dashboard in My Dashboards must move to a shared folder first")

	panelsWithoutNumbers = []spec.PanelType{spec.Logs, spec.Traces, spec.NodeGraph, spec.FlameGraph}
)

type Panels struct {
	Dashboards *dashboards.Service
	Folders    *folders.Access
	Runner     *queryproxy.Runner
}

type panelSource struct {
	DashboardID   string `json:"dashboard_id"`
	PanelID       string `json:"panel_id"`
	WindowSeconds int    `json:"window_seconds"`
}

func (p Panels) clean(ctx context.Context, raw json.RawMessage, _ string) (json.RawMessage, error) {
	in := panelSource{WindowSeconds: int(defaultWindow.Seconds())}
	if err := decodeSource(raw, &in); err != nil {
		return nil, err
	}
	id, err := db.ParseUUID(in.DashboardID)
	switch {
	case err != nil || in.PanelID == "":
		return nil, invalid("source needs a dashboard_id and a panel_id")
	case in.WindowSeconds < int(minWindow.Seconds()) || in.WindowSeconds > int(maxWindow.Seconds()):
		return nil, invalid("source.window_seconds must be between %d and %d", int(minWindow.Seconds()), int(maxWindow.Seconds()))
	}
	req, err := p.request(ctx, id, in, time.Now())
	if err == nil {
		err = p.Runner.CheckPanelAccess(ctx, req.Dashboard, req.PanelID, req.Selections)
	}
	switch {
	case errors.Is(err, queryproxy.ErrUnknownDatasource):
		return nil, errPanelGone
	case errors.Is(err, queryproxy.ErrVariableEmpty):
		return nil, invalid("a variable of the dashboard has no saved value and no options, so the panel can't run")
	case err != nil:
		return nil, err
	}
	in.DashboardID = id.String()
	return json.Marshal(in)
}

func (p Panels) request(ctx context.Context, id pgtype.UUID, in panelSource, now time.Time) (queryproxy.Request, error) {
	access, _ := datasource.AccessFrom(ctx)
	_, err := p.Folders.Dashboard(ctx, access.By, id)
	if errors.Is(err, folders.ErrNotFound) || errors.Is(err, folders.ErrNoAccess) {
		return queryproxy.Request{}, errPanelGone
	}
	if err != nil {
		return queryproxy.Request{}, err
	}
	_, version, err := p.Dashboards.Get(ctx, id)
	if errors.Is(err, dashboards.ErrNotFound) {
		return queryproxy.Request{}, errPanelGone
	}
	if err != nil {
		return queryproxy.Request{}, err
	}
	dashboard, err := p.Dashboards.VersionSpec(ctx, id, version.Number)
	if err != nil {
		return queryproxy.Request{}, err
	}
	panel, ok := dashboard.FindDataPanel(in.PanelID)
	if !ok {
		return queryproxy.Request{}, errPanelGone
	}
	_, reuses := panel.Panel.DashboardSource()
	switch {
	case reuses:
		return queryproxy.Request{}, invalid("the panel reuses the results of another panel; watch that panel")
	case slices.Contains(panelsWithoutNumbers, panel.Panel.Type):
		return queryproxy.Request{}, invalid("a %s panel holds no numbers to compare with a threshold", panel.Panel.Type)
	case queryproxy.DashboardUsesUser(dashboard):
		return queryproxy.Request{}, invalid("the dashboard's queries depend on who looks at it")
	}
	window := time.Duration(in.WindowSeconds) * time.Second
	req := queryproxy.Request{
		Dashboard: dashboard, PanelID: in.PanelID, Range: datasource.TimeRange{From: now.Add(-window), To: now},
		MaxDataPoints: int(window / pointEvery), Limits: queryproxy.DraftLimits,
	}
	req.Selections, err = p.Runner.Defaults(ctx, dashboard, req.Range, nil, req.User)
	return req, err
}

func (p Panels) read(ctx context.Context, raw json.RawMessage, now time.Time) ([]sample, error) {
	var in panelSource
	if err := decodeSource(raw, &in); err != nil {
		return nil, err
	}
	id, err := db.ParseUUID(in.DashboardID)
	if err != nil {
		return nil, errSourceUnreadable
	}
	var result queryproxy.Result
	req, err := p.request(ctx, id, in, now)
	if err == nil {
		result, err = p.Runner.RunPanel(ctx, req)
	}
	_, refused := errors.AsType[*InvalidInputError](err)
	switch {
	case refused, errors.Is(err, queryproxy.ErrUnknownDatasource):
		return nil, errSourceUnreadable
	case err != nil:
		return nil, err
	}
	return panelSamples(result, now)
}

func (Panels) describe(raw json.RawMessage) (string, string, map[string]string) {
	var in panelSource
	_ = decodeSource(raw, &in)
	return "The panel's value", "", map[string]string{"dashboard_id": in.DashboardID, "panel_id": in.PanelID}
}

func panelSamples(result queryproxy.Result, now time.Time) ([]sample, error) {
	switch meta := datasource.MergeMeta(result.Frames()); {
	case meta.Truncated:
		return nil, errTooManySeries
	case meta.Partial:
		return nil, errIncomplete
	}
	var out []sample
	seen := map[string]bool{}
	for _, q := range result.Queries {
		for _, frame := range q.Frames {
			found, err := frameSamples(frame, q, now)
			if err != nil {
				return nil, err
			}
			for _, one := range found {
				if len(result.Queries) > 1 {
					one.labels["query"] = q.Ref
				}
				key := labelKey(one.labels)
				if seen[key] {
					return nil, errDuplicateSeries
				}
				seen[key] = true
				out = append(out, one)
			}
		}
	}
	return out, nil
}

type newest struct {
	sample
	at time.Time
}

func frameSamples(f datasource.Frame, q queryproxy.QueryResult, now time.Time) ([]sample, error) {
	ranged := q.Kind == queryproxy.KindRange
	timed := len(f.Fields) > 0 && f.Fields[0].Type == datasource.FieldTime && (ranged || f.IsSeries())
	found := map[string]newest{}
	for row := range f.Rows() {
		var at time.Time
		if timed {
			at, _ = f.Fields[0].Values[row].(time.Time)
		}
		if ranged && timed && !current(at, q.Step, now) {
			continue
		}
		for _, one := range rowSamples(f, row) {
			key := labelKey(one.labels)
			before, had := found[key]
			if had && !timed {
				return nil, errDuplicateSeries
			}
			if !at.Before(before.at) {
				found[key] = newest{one, at}
			}
		}
	}
	out := make([]sample, 0, len(found))
	for _, one := range found {
		out = append(out, one.sample)
	}
	return out, nil
}

func current(at time.Time, step time.Duration, now time.Time) bool {
	return !at.Add(step).After(now) && now.Sub(at) <= max(staleAfter, 2*step)
}

func rowSamples(f datasource.Frame, row int) []sample {
	labels := rowLabels(f, row)
	numbers := slices.DeleteFunc(slices.Clone(f.Fields), func(field datasource.Field) bool { return field.Type != datasource.FieldNumber })
	var out []sample
	for _, field := range numbers {
		value, ok := datasource.Float(field.Values[row])
		if !ok || !finite(value) {
			continue
		}
		one := sample{labels: maps.Clone(labels), value: value}
		if len(numbers) > 1 {
			one.labels["column"] = labelText(field.Name)
		}
		out = append(out, one)
	}
	return out
}

func rowLabels(f datasource.Frame, row int) map[string]string {
	labels := map[string]string{}
	for name, value := range f.Labels {
		labels[labelText(name)] = labelText(value)
	}
	for _, field := range f.Fields {
		if text, ok := field.Values[row].(string); ok && field.Type == datasource.FieldString {
			labels[labelText(field.Name)] = labelText(text)
		}
	}
	return labels
}

func labelText(s string) string {
	runes := []rune(strings.Map(func(r rune) rune {
		if unicode.IsControl(r) {
			return ' '
		}
		return r
	}, s))
	return string(runes[:min(len(runes), maxLabelRunes)])
}

func labelKey(labels map[string]string) string {
	raw, _ := json.Marshal(labels)
	return string(raw)
}

func finite(v float64) bool { return !math.IsNaN(v) && !math.IsInf(v, 0) }
