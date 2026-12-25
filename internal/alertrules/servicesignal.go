package alertrules

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"slices"
	"strings"
	"time"

	"github.com/observebase/observebase/internal/signals"
)

const (
	KindServiceSignal = "service_signal"

	signalLookback = 10 * time.Minute
	signalStep     = time.Minute
	staleAfter     = 5 * time.Minute
)

type serviceSignal struct{ reader SignalReader }

type signalSource struct {
	DatasourceUID string `json:"datasource_uid"`
	Signal        string `json:"signal"`
	Service       string `json:"service,omitempty"`
}

func decodeSource(raw json.RawMessage, into any) error {
	dec := json.NewDecoder(bytes.NewReader(raw))
	dec.DisallowUnknownFields()
	if dec.Decode(into) != nil {
		return invalid("source does not fit this kind of rule")
	}
	return nil
}

func (k serviceSignal) clean(ctx context.Context, raw json.RawMessage, comparison string) (json.RawMessage, error) {
	var in signalSource
	if err := decodeSource(raw, &in); err != nil {
		return nil, err
	}
	switch {
	case in.DatasourceUID == "":
		return nil, invalid("source needs the datasource_uid of a Prometheus datasource")
	case !slices.Contains(signals.Signals, in.Signal):
		return nil, invalid("source.signal must be one of %s", strings.Join(signals.Signals, ", "))
	case in.Service != "" && !signals.ValidService(in.Service):
		return nil, invalid("source.service must be a service name of at most 200 letters, digits, spaces and _ . : / -")
	case in.Service == "" && comparison == ComparisonBelow:
		return nil, invalid("a rule that watches for a value below its threshold needs source.service")
	}
	switch err := k.reader.CheckSeries(ctx, in.DatasourceUID, in.Signal); {
	case signals.NotReadable(err):
		return nil, invalid("the datasource does not exist or not everyone in the workspace can read it")
	case signals.UnsupportedDatasource(err):
		return nil, invalid("a service signal is read from span metrics in Prometheus, and this datasource is of another type")
	case err != nil:
		return nil, err
	}
	return json.Marshal(in)
}

func (k serviceSignal) read(ctx context.Context, raw json.RawMessage, now time.Time) ([]sample, error) {
	var in signalSource
	if err := decodeSource(raw, &in); err != nil {
		return nil, err
	}
	answer, err := k.reader.Series(ctx, signals.SeriesRequest{
		DatasourceUID: in.DatasourceUID, Signal: in.Signal, Service: in.Service, From: now.Add(-signalLookback), To: now, Step: signalStep,
	})
	switch {
	case errors.Is(err, signals.ErrNoData):
		return nil, nil
	case signals.NotReadable(err), signals.UnsupportedDatasource(err):
		return nil, errSourceUnreadable
	case err != nil:
		return nil, err
	case answer.Truncated && in.Service == "":
		return nil, errTooManySeries
	}
	var out []sample
	for service, points := range answer.ByService {
		if in.Service != "" && service != in.Service || len(points) == 0 {
			continue
		}
		if last := points[len(points)-1]; now.Sub(last.At) <= staleAfter {
			out = append(out, sample{labels: map[string]string{"service": service}, value: last.Value})
		}
	}
	return out, nil
}

var signalWords = map[string]struct{ name, unit string }{
	signals.SignalErrorRate:   {"Error rate", "%"},
	signals.SignalP95:         {"p95 latency", " ms"},
	signals.SignalRequestRate: {"Request rate", " requests a second"},
}

func (serviceSignal) describe(raw json.RawMessage) (string, string, map[string]string) {
	var in signalSource
	_ = decodeSource(raw, &in)
	words := signalWords[in.Signal]
	return words.name, words.unit, nil
}
