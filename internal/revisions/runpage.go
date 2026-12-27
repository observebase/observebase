package revisions

import (
	"context"
	"errors"
	"fmt"
	"sync"

	"github.com/jackc/pgx/v5/pgtype"

	"github.com/observebase/observebase/internal/auth"
	"github.com/observebase/observebase/internal/once"
)

type runPage struct {
	by          auth.Principal
	runs        func() (map[pgtype.UUID]Run, error)
	kept        func() (map[pgtype.UUID]bool, error)
	threads     func() map[pgtype.UUID]bool
	proposals   func() (map[pgtype.UUID]bool, error)
	dashboard   func(pgtype.UUID) (struct{}, error)
	observation func(pgtype.UUID) (struct{}, error)
}

func (s *Service) pageOf(ctx context.Context, by auth.Principal, ids ...pgtype.UUID) runPage {
	runs := sync.OnceValues(func() (map[pgtype.UUID]Run, error) { return s.runsByID(ctx, ids) })
	return runPage{
		by:   by,
		runs: runs,
		kept: sync.OnceValues(func() (map[pgtype.UUID]bool, error) { return s.keptWithAdmins(ctx, ids) }),
		threads: sync.OnceValue(func() map[pgtype.UUID]bool {
			found, err := runs()
			if err != nil {
				return nil
			}
			var threads []pgtype.UUID
			for _, row := range found {
				if row.ThreadMessageID.Valid {
					threads = append(threads, row.ThreadMessageID)
				}
			}
			return s.readableThreads(ctx, by, threads...)
		}),
		proposals: sync.OnceValues(func() (map[pgtype.UUID]bool, error) {
			return ProposedTo(ctx, s.db.Queries(), s.access, by, ids)
		}),
		dashboard: once.PerKey(func(id pgtype.UUID) (struct{}, error) { return struct{}{}, s.checkVisible(ctx, id, by) }),
		observation: once.PerKey(func(id pgtype.UUID) (struct{}, error) {
			return struct{}{}, s.checkObservationVisible(ctx, id, by)
		}),
	}
}

func (s *Service) MayReadRun(ctx context.Context, by auth.Principal, id pgtype.UUID) (bool, error) {
	row, _, err := s.pageOf(ctx, by, id).resolve(id)
	if errors.Is(err, ErrRequestNotFound) {
		return false, nil
	}
	onlyItsProposedAnswer := row.proposed
	return err == nil && !onlyItsProposedAnswer, err
}

func (s *Service) ReadableRuns(ctx context.Context, by auth.Principal, ids []pgtype.UUID) (map[pgtype.UUID]bool, error) {
	page := s.pageOf(ctx, by, ids...)
	readable := make(map[pgtype.UUID]bool, len(ids))
	for _, id := range ids {
		_, _, err := page.resolve(id)
		if err != nil && !errors.Is(err, ErrRequestNotFound) {
			return nil, err
		}
		readable[id] = err == nil
	}
	return readable, nil
}

func (s *Service) runsByID(ctx context.Context, ids []pgtype.UUID) (map[pgtype.UUID]Run, error) {
	rows, err := LoadRuns(ctx, s.db.Queries(), ids)
	if err != nil {
		return nil, fmt.Errorf("get agent requests: %w", err)
	}
	runs := make(map[pgtype.UUID]Run, len(rows))
	for _, row := range rows {
		runs[row.ID] = row
	}
	return runs, nil
}

func (s *Service) keptWithAdmins(ctx context.Context, ids []pgtype.UUID) (map[pgtype.UUID]bool, error) {
	rows, err := s.db.Queries().RunAnswersKeptWithAdmins(ctx, ids)
	if err != nil {
		return nil, fmt.Errorf("read which runs' answers are kept with Admins: %w", err)
	}
	kept := make(map[pgtype.UUID]bool, len(rows))
	for _, row := range rows {
		kept[row.ID] = row.Kept
	}
	return kept, nil
}

func (p runPage) stored(id pgtype.UUID) (Run, error) {
	runs, err := p.runs()
	if err != nil {
		return Run{}, err
	}
	row, ok := runs[id]
	if !ok {
		return Run{}, ErrRequestNotFound
	}
	return row, nil
}

func (p runPage) get(id pgtype.UUID) (Run, error) {
	row, err := p.stored(id)
	if err != nil {
		return Run{}, err
	}
	if SourceOf(row) == SourceSuggest {
		return Run{}, ErrRequestNotFound
	}
	if sameActor(requesterOf(row), p.by) {
		return row, nil
	}
	hidden, err := p.hides(row)
	if err != nil {
		return Run{}, err
	}
	switch {
	case PrivateAsk(row), hidden:
		return Run{}, ErrRequestNotFound
	case AskedPrivately(row):
		return row, p.checkObservation(row.ObservationID)
	case row.DashboardID.Valid:
		return row, nil
	case row.ObservationID.Valid:
		err := p.checkObservation(row.ObservationID)
		if errors.Is(err, ErrRequestNotFound) && row.Input.SubjectObservationID.Valid {
			err = p.checkObservation(row.Input.SubjectObservationID)
		}
		return row, err
	case row.Input.SubjectObservationID.Valid:
		return row, p.checkObservation(row.Input.SubjectObservationID)
	}
	return Run{}, ErrRequestNotFound
}

func (p runPage) checkObservation(id pgtype.UUID) error {
	_, err := p.observation(id)
	return err
}

func (p runPage) resolve(id pgtype.UUID) (Run, bool, error) {
	row, err := p.get(id)
	if err == nil {
		_, err = p.dashboard(row.DashboardID)
	}
	if err == nil {
		return row, false, nil
	}
	if !errors.Is(err, ErrRequestNotFound) {
		return Run{}, false, err
	}
	if shared, ok, sharedErr := p.sharedWith(id); sharedErr != nil || ok {
		return shared, ok, sharedErr
	}
	if proposed, ok, proposedErr := p.proposed(id); proposedErr != nil || ok {
		return proposed, ok, proposedErr
	}
	if !p.by.Superuser() {
		return Run{}, false, err
	}
	row, err = p.stored(id)
	if err != nil {
		return Run{}, false, err
	}
	if SourceOf(row) == SourceSuggest {
		return Run{}, false, ErrRequestNotFound
	}
	return row, true, nil
}

func (p runPage) hides(row Run) (bool, error) {
	if sameActor(requesterOf(row), p.by) || p.by.Role.AtLeast(auth.RoleAdmin) {
		return false, nil
	}
	if row.ReadRestricted {
		return true, nil
	}
	kept, err := p.kept()
	if err != nil {
		return false, err
	}
	withheld, known := kept[row.ID]
	return withheld || !known, nil
}

func (p runPage) sharedWith(id pgtype.UUID) (Run, bool, error) {
	row, err := p.stored(id)
	if err != nil {
		return Run{}, false, err
	}
	if !SharedPrivately(row) || !row.ThreadMessageID.Valid {
		return Run{}, false, nil
	}
	if hidden, err := p.hides(row); err != nil || hidden {
		return Run{}, false, err
	}
	if !p.threads()[row.ThreadMessageID] {
		return Run{}, false, nil
	}
	return row, true, nil
}

func (p runPage) proposed(id pgtype.UUID) (Run, bool, error) {
	row, err := p.stored(id)
	if err != nil || SourceOf(row) == SourceSuggest {
		return Run{}, false, err
	}
	if hidden, err := p.hides(row); err != nil || hidden {
		return Run{}, false, err
	}
	open, err := p.proposals()
	if err != nil {
		return Run{}, false, err
	}
	row.proposed = open[id]
	return row, row.proposed, nil
}

func (p runPage) view(row Run) runView {
	return audienceOf(row).viewFor(p.by, func() bool { return p.threads()[row.ThreadMessageID] })
}
