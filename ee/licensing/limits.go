package licensing

import (
	"context"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/observebase/observebase/ee/workspaces"
	core "github.com/observebase/observebase/pkg/extension/workspaces"
)

const (
	grace        = 14 * 24 * time.Hour
	warnBefore   = 30 * 24 * time.Hour
	warnOfTrial  = 7 * 24 * time.Hour
	readOnlyText = "nobody can create a workspace or change approval rules, and only Admins can query a datasource that was opened to user groups"
)

type Accounts struct {
	InUse     int
	OverSince *time.Time
}

func (s *Service) countAccounts(ctx context.Context) (*int, error) {
	if s.usage == nil {
		return nil, nil
	}
	n, err := s.usage.ActiveAccounts(core.In(ctx, core.First))
	return &n, err
}

func notAfter(t *time.Time, now time.Time) time.Time {
	if t == nil || t.After(now) {
		return now
	}
	return *t
}

func (h Held) lapsedAt(now time.Time) (time.Time, bool) {
	lapsed := h.EndsAt
	if h.refused {
		if since := notAfter(h.RefusedSince, now); since.Before(lapsed) {
			lapsed = since
		}
	}
	return lapsed, !lapsed.After(now)
}

func (s *Status) limit(now time.Time, accounts Accounts) {
	s.Accounts.InUse = accounts.InUse
	h := s.Current
	if h == nil {
		return
	}
	lapsed, hasLapsed := h.lapsedAt(now)
	if hasLapsed {
		s.readOnlyFrom(lapsed.Add(grace))
	}
	if accounts.InUse > h.Accounts {
		since := notAfter(accounts.OverSince, now)
		accounts.OverSince = &since
		s.readOnlyFrom(since.Add(grace))
	} else {
		accounts.OverSince = nil
	}
	s.Accounts = accounts
	s.ReadOnly = s.ReadOnlyFrom != nil && !now.Before(*s.ReadOnlyFrom)

	switch s.State {
	case Refused:
		s.holds(withdrawn(*s.ReadOnlyFrom, s.ReadOnly), lapsed)
	case Ended:
		s.holds(endedInUse(h.EndsAt, *s.ReadOnlyFrom, s.ReadOnly), lapsed)
	case Active:
		if s.Next == nil && !now.Before(h.EndsAt.Add(-h.warning())) {
			s.Notices = append(s.Notices, *ending(h.EndsAt))
		}
	}
	if accounts.OverSince != nil {
		s.holds(overLimit(accounts.InUse, h.Accounts, *s.ReadOnlyFrom, s.ReadOnly), *accounts.OverSince)
	}
}

func (s *Status) holds(p *Problem, since time.Time) {
	s.Notices = append(s.Notices, *p)
	if s.heldBy == nil && since.Add(grace).Equal(*s.ReadOnlyFrom) {
		s.heldBy = p
	}
}

func (h Held) warning() time.Duration {
	if h.Trial {
		return warnOfTrial
	}
	return warnBefore
}

func (s *Status) readOnlyFrom(t time.Time) {
	if s.ReadOnlyFrom == nil || t.Before(*s.ReadOnlyFrom) {
		s.ReadOnlyFrom = &t
	}
}

func (s *Service) AdmitWorkspace(ctx context.Context, tx pgx.Tx) error {
	accounts, err := s.countAccounts(ctx)
	if err != nil {
		return err
	}
	snap, err := s.snapshot(ctx, tx, selectClock)
	if err != nil {
		return err
	}
	snap.accounts = accounts
	return s.status(snap).admitWorkspace()
}

func (s Status) admitWorkspace() error {
	return s.admit(Workspaces, "The license in use does not cover several workspaces, so this server takes no new ones.")
}

func (s *Service) AdmitDatasourceAccess(ctx context.Context) error {
	status, err := s.Status(ctx)
	if err != nil {
		return err
	}
	return status.admit(DatasourceAccess, "The license in use does not cover datasource access by user group.")
}

func (s Status) admit(f Feature, notCovered string) error {
	if !s.allows(f) {
		return &workspaces.NotAdmittedError{Code: "not_licensed", Message: notCovered}
	}
	if s.ReadOnly {
		return &workspaces.NotAdmittedError{Code: "license_read_only", Message: s.heldBy.Error()}
	}
	return nil
}

func (s *Service) MayChangeActionApprovals(ctx context.Context) error {
	status, err := s.Status(ctx)
	if err != nil {
		return err
	}
	return status.mayChangeActionApprovals()
}

func (s Status) mayChangeActionApprovals() error {
	if !s.allows(ActionApprovals) {
		return &workspaces.NotAdmittedError{Code: "not_licensed", Message: "The license in use does not cover approval rules for actions. Stored rules stay in force."}
	}
	if s.ReadOnly {
		return &workspaces.NotAdmittedError{Code: "license_read_only", Message: s.heldBy.Error()}
	}
	return nil
}
