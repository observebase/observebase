package signals

import (
	"context"
	"errors"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/observebase/observebase/internal/datasource"
)

const (
	SignalErrorRate   = "error_rate"
	SignalP95         = "p95_latency_ms"
	SignalRequestRate = "request_rate"

	MaxSeriesPoints = 2100
	seriesRateRange = 5 * time.Minute
)

var Signals = []string{SignalErrorRate, SignalP95, SignalRequestRate}

var (
	ErrNoData            = errors.New("the datasource holds no span metrics for this read")
	ErrUnsupportedSignal = errors.New("this signal is not read from this datasource")

	serviceName = regexp.MustCompile(`^[A-Za-z0-9_.:/ -]{1,200}$`)
)

func ValidService(name string) bool { return serviceName.MatchString(name) }

type SeriesRequest struct {
	DatasourceUID string
	Signal        string
	Service       string
	From, To      time.Time
	Step          time.Duration
}

type Point struct {
	At    time.Time
	Value float64
}

type SeriesAnswer struct {
	ByService map[string][]Point
	Truncated bool
}

func (s *Service) CheckSeries(ctx context.Context, uid, signal string) error {
	if !slices.Contains(Signals, signal) {
		return invalidf("signal must be one of " + strings.Join(Signals, ", "))
	}
	_, err := s.seriesSource(ctx, uid)
	return err
}

func (s *Service) seriesSource(ctx context.Context, uid string) (datasource.Instance, error) {
	for _, in := range s.deps.Datasources.Visible(ctx) {
		if in.UID != uid {
			continue
		}
		if in.Datasource.Type() != "prometheus" {
			return datasource.Instance{}, errUnsupportedSeries
		}
		return in, nil
	}
	return datasource.Instance{}, errNotReadable
}

var (
	errUnsupportedSeries = errors.New("rule triggers read span metrics from Prometheus only")
	errNotReadable       = errors.New("the datasource does not exist or cannot be read")
)

func UnsupportedDatasource(err error) bool { return errors.Is(err, errUnsupportedSeries) }

func NotReadable(err error) bool { return errors.Is(err, errNotReadable) }

func UnavailableMessage(err error) string { return unavailableOf("", "", err).Message }

func (s *Service) Series(ctx context.Context, req SeriesRequest) (SeriesAnswer, error) {
	if err := req.check(); err != nil {
		return SeriesAnswer{}, err
	}
	in, err := s.seriesSource(ctx, req.DatasourceUID)
	if err != nil {
		return SeriesAnswer{}, err
	}
	q := querier{runner: s.deps.Runner, in: in}
	at := datasource.TimeRange{From: req.From, To: req.To}
	probe, err := q.instant(ctx, probeQuery(), datasource.TimeRange{From: req.To.Add(-time.Hour), To: req.To})
	if err != nil {
		return SeriesAnswer{}, err
	}
	present := map[string]bool{}
	for _, f := range probe {
		present[f.Name] = true
	}
	metrics, ok := pickSpanMetrics(present)
	if !ok {
		return SeriesAnswer{}, ErrNoData
	}
	text, err := seriesQuery(metrics, req.Signal, req.Service, req.Step)
	if err != nil {
		return SeriesAnswer{}, err
	}
	frames, err := q.series(ctx, text, at, req.Step)
	if err != nil {
		return SeriesAnswer{}, err
	}
	return answerOf(frames), nil
}

func (req SeriesRequest) check() error {
	if !slices.Contains(Signals, req.Signal) {
		return invalidf("signal must be one of " + strings.Join(Signals, ", "))
	}
	if req.Service != "" && !ValidService(req.Service) {
		return invalidf("service is not a valid service name")
	}
	if req.Step < time.Minute || !req.To.After(req.From) || int(req.To.Sub(req.From)/req.Step) > MaxSeriesPoints {
		return invalidf("the series needs a step of at least a minute and at most " + strconv.Itoa(MaxSeriesPoints) + " points")
	}
	return nil
}

func answerOf(frames []datasource.Frame) SeriesAnswer {
	out := SeriesAnswer{ByService: map[string][]Point{}}
	for _, f := range frames {
		name := f.Labels[serviceLabel]
		if name == "" || len(f.Fields) < 2 {
			continue
		}
		for i, t := range f.Fields[0].Values {
			when, isTime := t.(time.Time)
			v, isNumber := datasource.Float(f.Fields[1].Values[i])
			if isTime && isNumber && finite(v) {
				out.ByService[name] = append(out.ByService[name], Point{At: when.UTC(), Value: v})
			}
		}
		if f.Meta != nil && f.Meta.Truncated {
			out.Truncated = true
		}
	}
	out.Truncated = out.Truncated || len(out.ByService) >= MaxReadServices
	return out
}

func seriesQuery(m spanMetrics, signal, service string, step time.Duration) (string, error) {
	matchers := serverSpans
	if service != "" {
		matchers += "," + serviceLabel + "=" + strconv.Quote(service)
	}
	window := promSeconds(max(seriesRateRange, step))
	by := "sum by (" + serviceLabel + ")"
	calls := by + " (rate(" + m.calls + "{" + matchers + "}[" + window + "]))"
	top := "topk(" + strconv.Itoa(MaxReadServices) + ", "
	switch signal {
	case SignalRequestRate:
		return top + calls + ")", nil
	case SignalErrorRate:
		errs := by + " (rate(" + m.calls + "{" + matchers + "," + errorSpans + "}[" + window + "]))"
		return top + "100 * (" + errs + " or (0 * " + calls + ")) / " + calls + ")", nil
	case SignalP95:
		if m.duration.name == "" {
			return "", ErrUnsupportedSignal
		}
		bucket := "sum by (" + serviceLabel + ", le) (rate(" + m.duration.name + "{" + matchers + "}[" + window + "]))"
		return top + "histogram_quantile(0.95, " + bucket + ") * " + strconv.FormatFloat(m.duration.toMs, 'f', -1, 64) + ")", nil
	}
	return "", invalidf("signal is not one of " + strings.Join(Signals, ", "))
}
