package alertrules

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"maps"
	"math"
	"slices"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/google/uuid"

	"github.com/observebase/observebase/internal/alerts"
	"github.com/observebase/observebase/internal/auth"
	"github.com/observebase/observebase/internal/datasource"
	"github.com/observebase/observebase/internal/db"
	"github.com/observebase/observebase/internal/signals"
)

const (
	StateActive = "active"
	StatePaused = "paused"

	StatusOK      = "ok"
	StatusPending = "pending"
	StatusFiring  = "firing"
	StatusNoData  = "no_data"
	StatusError   = "error"

	ProblemUnreadable    = "source_unreadable"
	ProblemReadFailed    = "read_failed"
	ProblemTooManySeries = "too_many_series"
	ProblemDuplicate     = "duplicate_series"

	ComparisonAbove = "above"
	ComparisonBelow = "below"

	MaxPerWorkspace = 200
	MaxSeries       = 100
	MinInterval     = time.Minute
	MaxInterval     = 24 * time.Hour
	MaxHold         = 6 * time.Hour

	maxNameRunes     = 200
	maxSeverityRunes = 40
	maxThreshold     = 1e12
)

var (
	errSourceUnreadable = errors.New("what the rule reads is gone or not open to everyone in the workspace")
	errTooManySeries    = errors.New("the answer was cut because it holds too many series")
)

type InvalidInputError struct{ Message string }

func (e *InvalidInputError) Error() string { return e.Message }

func invalid(format string, args ...any) error {
	return &InvalidInputError{Message: fmt.Sprintf(format, args...)}
}

type Condition struct {
	Comparison string
	Threshold  float64
	Hold       time.Duration
}

type Series struct {
	Labels map[string]string `json:"labels"`
	State  string            `json:"state"`
	Since  time.Time         `json:"since"`
	Value  float64           `json:"value"`
}

type Creator struct {
	Kind string
	ID   string
	Name string
}

type Rule struct {
	ID        string
	Name      string
	Kind      string
	Source    json.RawMessage
	Condition Condition
	Interval  time.Duration
	Severity  string
	State     string
	Status    string
	Problem   string
	Series    []Series
	CheckedAt *time.Time
	CreatedBy Creator
	CreatedAt time.Time
	UpdatedAt time.Time
}

type Input struct {
	Name            *string
	Kind            string
	Source          json.RawMessage
	Comparison      *string
	Threshold       *float64
	HoldSeconds     *int
	IntervalSeconds *int
	Severity        *string
	State           *string
}

type sample struct {
	labels map[string]string
	value  float64
}

type source interface {
	clean(ctx context.Context, raw json.RawMessage, comparison string) (json.RawMessage, error)
	read(ctx context.Context, raw json.RawMessage, now time.Time) ([]sample, error)
	describe(raw json.RawMessage) (what, unit string, where map[string]string)
}

type SignalReader interface {
	CheckSeries(ctx context.Context, uid, signal string) error
	Series(ctx context.Context, req signals.SeriesRequest) (signals.SeriesAnswer, error)
}

type Deps struct {
	DB      *db.DB
	Alerts  *alerts.Service
	Signals SignalReader
	Panels  Panels
	Logger  *slog.Logger
	Now     func() time.Time
}

type Service struct {
	db      *db.DB
	alerts  *alerts.Service
	logger  *slog.Logger
	now     func() time.Time
	sources map[string]source
}

func New(d Deps) *Service {
	if d.Now == nil {
		d.Now = time.Now
	}
	return &Service{db: d.DB, alerts: d.Alerts, logger: d.Logger, now: d.Now, sources: map[string]source{
		KindServiceSignal: serviceSignal{d.Signals},
		KindPanel:         d.Panels,
	}}
}

func asEveryone(ctx context.Context) context.Context {
	return datasource.WithAccess(ctx, datasource.Access{By: auth.Principal{Kind: auth.KindServiceAccount, ID: uuid.Nil.String(), Role: auth.RoleViewer}, Audience: datasource.AudienceEveryone})
}

func (s *Service) List(ctx context.Context) ([]Rule, error) {
	rows, err := s.db.Queries().ListAlertRules(ctx)
	if err != nil {
		return nil, fmt.Errorf("list alert rules: %w", err)
	}
	out := make([]Rule, len(rows))
	for i, row := range rows {
		if out[i], err = ruleOf(row); err != nil {
			return nil, err
		}
	}
	return out, nil
}

func (s *Service) Create(ctx context.Context, by auth.Principal, in Input) (Rule, error) {
	if in.Name == nil || in.Source == nil || in.Comparison == nil || in.Threshold == nil {
		return Rule{}, invalid("a rule needs a name, a kind, a source, a comparison and a threshold")
	}
	if s.sources[in.Kind] == nil {
		return Rule{}, invalid("kind must be one of %s", strings.Join(slices.Sorted(maps.Keys(s.sources)), ", "))
	}
	r, err := s.changed(ctx, Rule{Kind: in.Kind, Interval: MinInterval, State: StateActive}, in)
	if err != nil {
		return Rule{}, err
	}
	return s.insert(ctx, by, r)
}

func (s *Service) changed(ctx context.Context, r Rule, in Input) (Rule, error) {
	r.Name = strings.TrimSpace(or(in.Name, r.Name))
	r.Severity = strings.ToLower(strings.TrimSpace(or(in.Severity, r.Severity)))
	r.Condition.Comparison = or(in.Comparison, r.Condition.Comparison)
	r.Condition.Threshold = or(in.Threshold, r.Condition.Threshold)
	r.Condition.Hold = seconds(in.HoldSeconds, r.Condition.Hold)
	r.Interval = seconds(in.IntervalSeconds, r.Interval)
	r.State = or(in.State, r.State)
	if err := r.check(); err != nil {
		return Rule{}, err
	}
	if in.Source != nil || in.Comparison != nil {
		raw := r.Source
		if in.Source != nil {
			raw = in.Source
		}
		clean, err := s.sources[r.Kind].clean(asEveryone(ctx), raw, r.Condition.Comparison)
		if err != nil {
			return Rule{}, err
		}
		r.Source = clean
	}
	return r, nil
}

func or[T any](given *T, fallback T) T {
	if given == nil {
		return fallback
	}
	return *given
}

func seconds(given *int, fallback time.Duration) time.Duration {
	if given == nil {
		return fallback
	}
	return time.Duration(min(max(*given, -1), math.MaxInt32)) * time.Second
}

func (r Rule) check() error {
	switch {
	case !oneLine(r.Name, 1, maxNameRunes):
		return invalid("name must be one line of 1 to %d characters", maxNameRunes)
	case !oneLine(r.Severity, 0, maxSeverityRunes):
		return invalid("severity must be one line of at most %d characters", maxSeverityRunes)
	case !slices.Contains([]string{ComparisonAbove, ComparisonBelow}, r.Condition.Comparison):
		return invalid("comparison must be above or below")
	case math.Abs(r.Condition.Threshold) > maxThreshold:
		return invalid("threshold must be between -1e12 and 1e12")
	case r.Condition.Hold < 0 || r.Condition.Hold > MaxHold:
		return invalid("hold_seconds must be between 0 and %d", int(MaxHold.Seconds()))
	case r.Interval < MinInterval || r.Interval > MaxInterval:
		return invalid("interval_seconds must be between %d and %d", int(MinInterval.Seconds()), int(MaxInterval.Seconds()))
	case r.State != StateActive && r.State != StatePaused:
		return invalid("state must be active or paused")
	}
	return nil
}

func oneLine(s string, least, most int) bool {
	n := utf8.RuneCountInString(s)
	return n >= least && n <= most && utf8.ValidString(s) && !strings.ContainsFunc(s, func(r rune) bool {
		return unicode.IsControl(r) || unicode.Is(unicode.Cf, r)
	})
}
