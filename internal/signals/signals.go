package signals

import (
	"context"
	"errors"
	"log/slog"
	"sync"
	"time"

	"github.com/observebase/observebase/internal/datasource"
	"github.com/observebase/observebase/internal/db"
	"github.com/observebase/observebase/internal/queryproxy"
	"github.com/observebase/observebase/internal/services"
	"github.com/observebase/observebase/internal/ttlcache"
)

const (
	MaxMergedServices = 500

	readConcurrency  = 4
	callerInFlight   = 2
	servicesDeadline = 8 * time.Second
)

var ErrInvalid = errors.New("invalid request")

type invalidError struct{ message string }

func (e invalidError) Error() string        { return e.message }
func (e invalidError) Is(target error) bool { return target == ErrInvalid }

func invalidf(message string) error { return invalidError{message: message} }

type Runner interface {
	Services(ctx context.Context, req queryproxy.ServicesRequest) (queryproxy.Services, error)
	AcquireUpstreamBounded(ctx context.Context, datasourceUID string) (release func(), err error)
	LogPatterns(ctx context.Context, inst datasource.Instance, req queryproxy.PatternsRequest) (queryproxy.LogPatterns, error)
}

type Datasources interface {
	Visible(ctx context.Context) []datasource.Instance
}

type Directory interface {
	Named(ctx context.Context, name string) (services.Service, services.Map, error)
}

type Deps struct {
	Datasources Datasources
	Runner      Runner
	Dashboards  Dashboards
	Directory   Directory
	DB          *db.DB
	Logger      *slog.Logger
	Now         func() time.Time
}

type Service struct {
	deps   Deps
	caches readingCaches

	mu       sync.Mutex
	inFlight map[string]int
}

func New(deps Deps) *Service {
	if deps.Logger == nil {
		deps.Logger = slog.Default()
	}
	if deps.Now == nil {
		deps.Now = time.Now
	}
	return &Service{
		deps: deps,
		caches: readingCaches{
			read:    ttlcache.New[readingKey, Reading]("signal_readings", ChangedTTL, readingsMaxCost),
			failed:  ttlcache.New[readingKey, error]("signal_failures", failedTTL, readingsMaxCost),
			flights: ttlcache.NewGroup[Reading](readingDeadline, deps.Logger),
		},
		inFlight: map[string]int{},
	}
}

func (s *Service) admit(caller string) (release func(), ok bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.inFlight[caller] >= callerInFlight {
		return nil, false
	}
	s.inFlight[caller]++
	return func() {
		s.mu.Lock()
		defer s.mu.Unlock()
		if s.inFlight[caller]--; s.inFlight[caller] <= 0 {
			delete(s.inFlight, caller)
		}
	}, true
}

func (s *Service) now(ctx context.Context) time.Time {
	if at, ok := datasource.PinnedNow(ctx); ok {
		return at.UTC()
	}
	return s.deps.Now().UTC()
}

type Unavailable struct {
	Datasource string
	Signal     string
	Code       string
	Message    string
}

const (
	CodeBusy        = "busy"
	CodeTimeout     = "timeout"
	CodeUnavailable = "unavailable"
	CodeCredentials = "credentials"
	CodeRefused     = "refused"
	CodeFailed      = "failed"
	CodeNoSpanData  = "no_span_data"
	CodeNoLogData   = "no_log_data"
	CodeUnsupported = "unsupported"
)

var unavailableTexts = []struct {
	kind    error
	code    string
	message string
}{
	{queryproxy.ErrUpstreamBusy, CodeBusy, "The server is making too many datasource calls; try again shortly"},
	{context.DeadlineExceeded, CodeTimeout, "The datasource did not answer in time"},
	{datasource.ErrTimeout, CodeTimeout, "The datasource did not answer in time"},
	{datasource.ErrAuthFailed, CodeCredentials, "The datasource refused the credentials"},
	{datasource.ErrUnavailable, CodeUnavailable, "The datasource is not answering"},
	{datasource.ErrInvalidQuery, CodeRefused, "The datasource refused the read"},
	{datasource.ErrForbiddenQuery, CodeRefused, "The datasource refused the read"},
	{datasource.ErrLimitExceeded, CodeRefused, "The read hit a datasource limit"},
}

func unavailableOf(uid, signal string, err error) Unavailable {
	for _, t := range unavailableTexts {
		if errors.Is(err, t.kind) {
			return Unavailable{Datasource: uid, Signal: signal, Code: t.code, Message: t.message}
		}
	}
	return Unavailable{Datasource: uid, Signal: signal, Code: CodeFailed, Message: "The read failed"}
}

func parseWindow(text string, fallback, least, most time.Duration) (time.Duration, error) {
	if text == "" {
		return fallback, nil
	}
	window, err := time.ParseDuration(text)
	if err != nil {
		return 0, invalidf("window must be a duration such as 15m or 1h")
	}
	if window < least || window > most {
		return 0, invalidf("window must be between " + least.String() + " and " + most.String())
	}
	return window, nil
}
