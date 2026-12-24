package signals

import (
	"cmp"
	"context"
	"slices"
	"time"

	"golang.org/x/sync/errgroup"

	"github.com/observebase/observebase/internal/datasource"
	"github.com/observebase/observebase/internal/queryproxy"
	"github.com/observebase/observebase/pkg/telemetry"
)

type ServicesRequest struct {
	Window string
	Signal string
}

type SourceRead struct {
	Datasource string
	Type       string
	Signal     string
	Field      string
	Truncated  bool
}

type ServiceSource struct {
	Datasource string
	Signal     string
}

type ServiceEntry struct {
	Name    string
	Sources []ServiceSource
	Signals []string
}

type ServicesAnswer struct {
	Window      time.Duration
	Services    []ServiceEntry
	Truncated   bool
	Read        []SourceRead
	Unavailable []Unavailable
}

type serviceTarget struct {
	uid, dsType, signal string
}

func serviceTargets(visible []datasource.Instance, signal string) []serviceTarget {
	var targets []serviceTarget
	for _, in := range visible {
		if _, ok := in.Datasource.(datasource.ServiceSource); !ok {
			continue
		}
		for _, held := range datasource.SignalsOf(in.Datasource) {
			if signal == "" || signal == held {
				targets = append(targets, serviceTarget{uid: in.UID, dsType: in.Datasource.Type(), signal: held})
			}
		}
	}
	return targets
}

func (s *Service) Services(ctx context.Context, req ServicesRequest) (ServicesAnswer, error) {
	window, err := parseWindow(req.Window, queryproxy.DefaultServicesWindow, queryproxy.MinServicesWindow, queryproxy.MaxServicesWindow)
	if err != nil {
		return ServicesAnswer{}, err
	}
	if !slices.Contains([]string{"", telemetry.Logs, telemetry.Traces, telemetry.Metrics}, req.Signal) {
		return ServicesAnswer{}, invalidf("signal must be logs, traces or metrics")
	}
	ctx, cancel := context.WithTimeout(ctx, servicesDeadline)
	defer cancel()
	targets := serviceTargets(s.deps.Datasources.Visible(ctx), req.Signal)
	lists := make([]queryproxy.Services, len(targets))
	failures := make([]error, len(targets))
	var group errgroup.Group
	group.SetLimit(readConcurrency)
	for i, target := range targets {
		group.Go(func() error {
			lists[i], failures[i] = s.deps.Runner.Services(ctx, queryproxy.ServicesRequest{Datasource: target.uid, Signal: target.signal, Window: window})
			return nil
		})
	}
	_ = group.Wait()
	answer := ServicesAnswer{Window: window, Read: []SourceRead{}, Unavailable: []Unavailable{}}
	var read []queryproxy.Services
	for i, target := range targets {
		if failures[i] != nil {
			answer.Unavailable = append(answer.Unavailable, unavailableOf(target.uid, target.signal, failures[i]))
			continue
		}
		read = append(read, lists[i])
		answer.Read = append(answer.Read, SourceRead{Datasource: target.uid, Type: target.dsType, Signal: lists[i].Signal, Field: lists[i].Field, Truncated: lists[i].Truncated})
	}
	answer.Services, answer.Truncated = MergeServices(read, MaxMergedServices)
	return answer, nil
}

func MergeServices(lists []queryproxy.Services, limit int) ([]ServiceEntry, bool) {
	byName := map[string]*ServiceEntry{}
	truncated := false
	for _, list := range lists {
		truncated = truncated || list.Truncated
		for _, name := range list.Services {
			if name == "" {
				continue
			}
			entry, ok := byName[name]
			if !ok {
				entry = &ServiceEntry{Name: name}
				byName[name] = entry
			}
			source := ServiceSource{Datasource: list.Datasource, Signal: list.Signal}
			if !slices.Contains(entry.Sources, source) {
				entry.Sources = append(entry.Sources, source)
			}
			if !slices.Contains(entry.Signals, list.Signal) {
				entry.Signals = append(entry.Signals, list.Signal)
			}
		}
	}
	out := make([]ServiceEntry, 0, len(byName))
	for _, entry := range byName {
		slices.SortFunc(entry.Sources, func(a, b ServiceSource) int {
			return cmp.Or(cmp.Compare(a.Datasource, b.Datasource), cmp.Compare(a.Signal, b.Signal))
		})
		slices.SortFunc(entry.Signals, compareSignals)
		out = append(out, *entry)
	}
	slices.SortFunc(out, func(a, b ServiceEntry) int {
		return cmp.Or(cmp.Compare(len(b.Signals), len(a.Signals)), cmp.Compare(len(b.Sources), len(a.Sources)), cmp.Compare(a.Name, b.Name))
	})
	if len(out) > limit {
		return out[:limit], true
	}
	return out, truncated
}

var signalOrder = []string{telemetry.Metrics, telemetry.Traces, telemetry.Logs}

func compareSignals(a, b string) int {
	return cmp.Compare(slices.Index(signalOrder, a), slices.Index(signalOrder, b))
}
