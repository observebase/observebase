package datasource

import (
	"context"
	"slices"

	"github.com/observebase/observebase/pkg/telemetry"
)

var ServiceLabels = []string{"service_name", "service", "app", "job"}

type ServiceRequest struct {
	Signal string
	Range  TimeRange
	Limit  int
}

type ServiceList struct {
	Signal string
	Field  string
	Values []string
}

type ServiceSource interface {
	Services(ctx context.Context, req ServiceRequest) (ServiceList, error)
}

type SignalSource interface {
	Signals() []string
}

type SpanIndexSource interface {
	SpanFormat() string
}

func SignalsOf(ds Datasource) []string {
	if s, ok := ds.(SignalSource); ok {
		return s.Signals()
	}
	return telemetry.SignalsOf(ds.Type())
}

func ResolveServiceSignal(datasourceType, requested string) (string, error) {
	signals := telemetry.SignalsOf(datasourceType)
	switch {
	case len(signals) == 0:
		return "", Errorf(ErrInvalidQuery, "%s datasources hold no services", datasourceType)
	case requested == "":
		return signals[0], nil
	case slices.Contains(signals, requested):
		return requested, nil
	}
	return "", Errorf(ErrInvalidQuery, "%s datasources hold %s, not %s", datasourceType, signals[0], requested)
}
