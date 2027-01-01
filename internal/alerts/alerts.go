package alerts

import (
	"cmp"
	"context"
	"errors"
	"time"

	"github.com/jackc/pgx/v5/pgtype"

	"github.com/observebase/observebase/internal/activity"
	"github.com/observebase/observebase/internal/auth"
	"github.com/observebase/observebase/internal/db"
	"github.com/observebase/observebase/internal/folders"
	"github.com/observebase/observebase/internal/httpapi"
)

const (
	StateFiring   = "firing"
	StateResolved = "resolved"

	maxPerRequest = 1000
)

var (
	ErrNotFound = errors.New("alert not found")
	ErrNoAlerts = errors.New("alerts must hold at least one alert")

	States = []string{StateFiring, StateResolved}
)

type Source struct {
	Kind string
	ID   string
	Name string
}

type Alert struct {
	ID          string
	Source      Source
	Fingerprint string
	Title       string
	Summary     string
	Severity    string
	Service     string
	Labels      map[string]string
	Annotations map[string]string
	URL         string
	State       string
	StartedAt   time.Time
	EndedAt     *time.Time
	ReceivedAt  time.Time
	Count       int
	Recovery    *Recovery
}

type Received struct {
	Opened    int
	Resolved  int
	Unchanged int
	Ignored   int
}

type Query struct {
	State    string
	Severity string
	Service  string
	After    *httpapi.TimeCursor
	Offset   int
	Limit    int
}

type Page struct {
	Alerts []Alert
	Next   *httpapi.TimeCursor
}

type Service struct {
	store  *store
	access *folders.Access
	now    func() time.Time
}

func New(database *db.DB, access *folders.Access) *Service {
	return &Service{store: &store{db: database}, access: access, now: time.Now}
}

func (s *Service) Receive(ctx context.Context, by auth.Principal, in []Incoming) (Received, error) {
	if len(in) == 0 {
		return Received{}, ErrNoAlerts
	}
	now := s.now()
	read := in[:min(len(in), maxPerRequest)]
	out := Received{Ignored: len(in) - len(read)}
	reports := make([]report, 0, len(read))
	for _, alert := range read {
		r, ok := readReport(alert, now)
		if !ok {
			out.Ignored++
			continue
		}
		reports = append(reports, r)
	}
	if len(reports) == 0 {
		return out, nil
	}
	applied, err := s.store.apply(ctx, activity.By(ctx, by), reports, now)
	if err != nil {
		return Received{}, err
	}
	applied.Ignored += out.Ignored
	return applied, nil
}

func (s *Service) Get(ctx context.Context, id pgtype.UUID) (Alert, error) {
	return s.store.get(ctx, id)
}

func (s *Service) List(ctx context.Context, q Query) (Page, error) {
	rows, err := s.store.list(ctx, q, q.Limit+1)
	if err != nil {
		return Page{}, err
	}
	page := Page{Alerts: rows}
	if len(rows) > q.Limit {
		page.Alerts = rows[:q.Limit]
		last := page.Alerts[q.Limit-1]
		id, err := db.ParseUUID(last.ID)
		if err != nil {
			return Page{}, err
		}
		page.Next = &httpapi.TimeCursor{Time: last.StartedAt, ID: id}
	}
	return page, nil
}

func (s *Service) Count(ctx context.Context, q Query) (int, error) {
	return s.store.count(ctx, q)
}

type change int

const (
	unchanged change = iota
	late
	opens
	resolves
	ignored
)

type episode struct {
	state     string
	startedAt time.Time
	endedAt   *time.Time
	count     int
}

func next(current *episode, r report) (episode, change) {
	switch {
	case current == nil && r.resolved:
		return episode{}, ignored
	case current == nil:
		return episode{state: StateFiring, startedAt: r.startedAt, count: 1}, opens
	case arrivesLate(*current, r):
		return *current, late
	case current.state == StateFiring && r.resolved:
		ended := r.endedAt
		if ended.Before(current.startedAt) {
			ended = current.startedAt
		}
		return episode{state: StateResolved, startedAt: current.startedAt, endedAt: &ended, count: current.count}, resolves
	case current.state == StateResolved && !r.resolved:
		return episode{state: StateFiring, startedAt: r.startedAt, count: current.count + 1}, opens
	}
	return *current, unchanged
}

func arrivesLate(current episode, r report) bool {
	switch {
	case !r.dated || r.startedAt.After(current.startedAt):
		return false
	case !r.resolved && current.state == StateResolved:
		return true
	}
	return r.startedAt.Before(current.startedAt) && (!r.resolved || !r.endedAt.After(current.startedAt))
}

func (out *Received) add(c change) {
	switch c {
	case opens:
		out.Opened++
	case resolves:
		out.Resolved++
	case ignored:
		out.Ignored++
	case unchanged, late:
		out.Unchanged++
	}
}

func titleOf(labels, annotations map[string]string) string {
	return shorten(oneLine(cmp.Or(labels["alertname"], annotations["title"], annotations["summary"], "Unnamed alert")), maxTitleRunes)
}
