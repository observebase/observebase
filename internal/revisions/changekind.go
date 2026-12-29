package revisions

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/observebase/observebase/internal/auth"
	"github.com/observebase/observebase/internal/db/dbsqlc"
	"github.com/observebase/observebase/internal/httpapi"
)

const ChangeKindTool = "change_kind"

var (
	ErrKindSettled = errors.New("this run can no longer change its kind: go on with the request as it is")
	ErrNoSuchKind  = errors.New("this run cannot change to that kind")
)

var changedKindSteps = map[string]string{
	KindInvestigate: "Changed to an investigation",
	KindBuild:       "Changed to a new dashboard",
	KindRevise:      "Changed to a change of the dashboard",
}

type kindOpenKey struct{}

func withKindOpen(ctx context.Context, open bool) context.Context {
	return context.WithValue(ctx, kindOpenKey{}, open)
}

func kindOpen(ctx context.Context) bool {
	open, _ := ctx.Value(kindOpenKey{}).(bool)
	return open
}

func (r Request) KindChanges() []string {
	switch {
	case !r.KindOpen || r.BuildNew || r.ChatID == "" || r.Intent != IntentAsk || r.Investigation || r.Search:
		return nil
	case r.CustomAgent != nil:
		return []string{KindInvestigate}
	case r.DashboardID != "" && r.AsOf == nil:
		return []string{KindInvestigate, KindRevise}
	case r.Source == SourceObservebase && !r.InThread:
		return []string{KindInvestigate, KindBuild}
	}
	return []string{KindInvestigate}
}

func (s *Service) ChangeKind(ctx context.Context, by auth.Principal, id pgtype.UUID, claimEpoch int, kind string, opener ThreadOpener) error {
	opener, err := opener.checked()
	if err != nil {
		return err
	}
	row, err := LoadRun(ctx, s.db.Queries(), id)
	if err != nil {
		return fmt.Errorf("read the run that changes its kind: %w", err)
	}
	changed, target, err := s.kindChange(ctx, row, kind)
	if err != nil {
		return err
	}
	changed.ID, changed.ClaimEpoch = id, httpapi.Int32(claimEpoch)
	if err := s.checkRun(ctx, target, by); err != nil {
		return err
	}
	return s.db.InTx(ctx, func(q *dbsqlc.Queries) error {
		if err := checkRoomFor(ctx, q, kind, row); err != nil {
			return err
		}
		if err := writeKind(ctx, q, changed); err != nil {
			return err
		}
		if !row.ThreadID.Valid {
			if err := s.freeChat(ctx, q, row); err != nil {
				return err
			}
		}
		if err := q.DeleteRunTokens(ctx, id); err != nil {
			return fmt.Errorf("delete the tokens of a run that changed its kind: %w", err)
		}
		if err := seedStep(ctx, q, id, Step{At: time.Now().UTC(), Attempt: int(row.Attempts), Phase: "discover", Tool: ChangeKindTool, Status: "ok", Message: changedKindSteps[kind]}); err != nil {
			return err
		}
		queued, err := LoadRun(ctx, q, id)
		if err != nil {
			return fmt.Errorf("read the run that changed its kind: %w", err)
		}
		if !row.ThreadID.Valid {
			if err := openThread(ctx, q, queued, opener); err != nil {
				return err
			}
		}
		if err := recordRun(ctx, q, queued, ActionRelease); err != nil {
			return err
		}
		return notifyWorkers(ctx, q, id.String())
	})
}

func writeKind(ctx context.Context, q *dbsqlc.Queries, changed dbsqlc.ChangeRunKindParams) error {
	_, err := q.ChangeRunKind(ctx, changed)
	if errors.Is(err, pgx.ErrNoRows) {
		return ErrKindSettled
	}
	if err != nil {
		return fmt.Errorf("change the kind of a run: %w", err)
	}
	return nil
}

func (s *Service) kindChange(ctx context.Context, row Run, kind string) (dbsqlc.ChangeRunKindParams, RunTarget, error) {
	changed := dbsqlc.ChangeRunKindParams{FromStates: RunMachine.From(ActionRelease), Kind: kind, Intent: string(IntentAsk), BaseVersion: row.Input.BaseVersion}
	target := RunTarget{Intent: IntentAsk, DashboardID: row.DashboardID, ObservationID: row.Input.SubjectObservationID, Private: true}
	switch kind {
	case KindInvestigate, KindBuild:
	case KindRevise:
		latest, _, err := s.baseVersionFor(ctx, row.DashboardID, nil)
		if err != nil {
			return dbsqlc.ChangeRunKindParams{}, RunTarget{}, err
		}
		changed.Intent, changed.BaseVersion = string(IntentApply), pgtype.Int4{Int32: httpapi.Int32(latest), Valid: true}
		target = RunTarget{Intent: IntentApply, DashboardID: row.DashboardID}
	default:
		return dbsqlc.ChangeRunKindParams{}, RunTarget{}, ErrNoSuchKind
	}
	return changed, target, nil
}

func (s *Service) freeChat(ctx context.Context, q *dbsqlc.Queries, row Run) error {
	if err := notifyPlaced(ctx, q, runPlace{conversation: row.ChatID, message: row.MessageID, thread: row.MessageID}); err != nil {
		return err
	}
	return s.startQueuedOf(ctx, q, row.ChatID, pgtype.UUID{})
}

func checkRoomFor(ctx context.Context, q *dbsqlc.Queries, kind string, row Run) error {
	if kind == KindInvestigate {
		return checkInvestigateCaps(ctx, q, row.RequestedByID, row.ParentID.Valid)
	}
	if kind == KindBuild {
		return nil
	}
	if err := q.LockRunsForDashboard(ctx, row.DashboardID); err != nil {
		return fmt.Errorf("lock agent requests: %w", err)
	}
	active, err := q.CountActiveDashboardApplies(ctx, row.DashboardID)
	if err != nil {
		return fmt.Errorf("count active agent requests: %w", err)
	}
	if active >= MaxActive {
		return ErrTooManyRevisions
	}
	return nil
}
