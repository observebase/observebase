package notifications

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"time"

	"github.com/jackc/pgx/v5/pgtype"

	"github.com/observebase/observebase/internal/audit"
	"github.com/observebase/observebase/internal/db"
	"github.com/observebase/observebase/internal/db/dbsqlc"
	"github.com/observebase/observebase/internal/egress"
	"github.com/observebase/observebase/internal/httpapi"
	"github.com/observebase/observebase/internal/sealed"
	"github.com/observebase/observebase/internal/workspace"
)

type Kind string

const (
	KindTest     Kind = "test"
	KindAlert    Kind = "alert"
	KindQuestion Kind = "question"

	alertWait    = 30 * time.Second
	questionWait = 5 * time.Minute
)

var ErrNobody = errors.New("nobody to notify: the user or user group does not exist, or has no active member")

type Deps struct {
	DB      *db.DB
	Domains egress.Allowlist
	Private egress.PrivateTargets
	Key     sealed.Sealer
	Logger  *slog.Logger
}

type Service struct {
	db       *db.DB
	domains  egress.Allowlist
	mayReach func(context.Context, string, egress.Saving) (bool, error)
	key      sealed.Sealer
	logger   *slog.Logger
}

func NewService(d Deps) *Service {
	return &Service{db: d.DB, domains: d.Domains, mayReach: d.Private.Grant, key: sealed.OrUnset(d.Key), logger: d.Logger}
}

type To struct {
	UserID      pgtype.UUID
	UserGroupID pgtype.UUID
}

type Notification struct {
	ID            string
	UserID        string
	UserName      string
	UserEmail     string
	Channel       string
	Kind          string
	State         string
	Attempts      int
	NextAttemptAt time.Time
	ErrorCode     string
	StatusCode    *int
	CreatedAt     time.Time
	FinishedAt    time.Time
}

func Enqueue(ctx context.Context, q *dbsqlc.Queries, to To, kind Kind) (int, error) {
	if to.UserID.Valid == to.UserGroupID.Valid {
		return 0, errors.New("a notification goes to one user or one user group")
	}
	var ids []pgtype.UUID
	var err error
	if to.UserID.Valid {
		ids, err = q.NotifyUser(ctx, dbsqlc.NotifyUserParams{UserID: to.UserID, Kind: string(kind)})
	} else {
		ids, err = q.NotifyUserGroup(ctx, dbsqlc.NotifyUserGroupParams{TeamID: to.UserGroupID, Kind: string(kind)})
	}
	if err != nil {
		return 0, fmt.Errorf("enqueue notifications: %w", err)
	}
	return len(ids), nil
}

func EnqueueAlerts(ctx context.Context, q *dbsqlc.Queries, opened []pgtype.UUID) error {
	if len(opened) == 0 {
		return nil
	}
	if err := q.LockAlertNotifications(ctx, workspace.LockKey(ctx, "alert_notifications")); err != nil {
		return fmt.Errorf("lock the notifications of alerts: %w", err)
	}
	if _, err := q.NotifyServiceOwners(ctx, dbsqlc.NotifyServiceOwnersParams{AlertIds: opened, WaitSeconds: alertWait.Seconds()}); err != nil {
		return fmt.Errorf("notify the owners of a service: %w", err)
	}
	return nil
}

func EnqueueQuestion(ctx context.Context, q *dbsqlc.Queries, question pgtype.UUID) error {
	if err := q.NotifyAskedPerson(ctx, dbsqlc.NotifyAskedPersonParams{QuestionID: question, WaitSeconds: questionWait.Seconds()}); err != nil {
		return fmt.Errorf("notify the person an agent asked: %w", err)
	}
	return nil
}

func (s *Service) Test(ctx context.Context, to To) (int, error) {
	count := 0
	err := s.db.InTx(ctx, func(q *dbsqlc.Queries) error {
		if _, err := q.GetMailServer(ctx); err != nil {
			return noRowsAs(err, ErrNoMailServer)
		}
		var err error
		if count, err = Enqueue(ctx, q, to, KindTest); err != nil {
			return err
		}
		if count == 0 {
			return ErrNobody
		}
		target := audit.Target{Kind: "user", ID: to.UserID.String()}
		if to.UserGroupID.Valid {
			target = audit.Target{Kind: "team", ID: to.UserGroupID.String()}
		}
		return audit.Record(ctx, q, audit.Event{Action: "notification.test", Target: target, Data: map[string]any{"count": count}})
	})
	if err != nil {
		return 0, wrap("send test notification", err)
	}
	return count, nil
}

func (s *Service) List(ctx context.Context, window httpapi.OffsetPage) ([]Notification, int, error) {
	lim, offset := db.LimitOffset(window)
	rows, err := s.db.Queries().ListNotifications(ctx, dbsqlc.ListNotificationsParams{Lim: lim, RowOffset: offset})
	if err != nil {
		return nil, 0, fmt.Errorf("list notifications: %w", err)
	}
	total, err := s.db.Queries().CountNotifications(ctx)
	if err != nil {
		return nil, 0, fmt.Errorf("count notifications: %w", err)
	}
	out := make([]Notification, len(rows))
	for i, row := range rows {
		out[i] = Notification{
			ID: row.ID.String(), UserID: row.UserID.String(), UserName: row.UserName, UserEmail: row.UserEmail, Channel: row.Channel, Kind: row.Kind, State: row.State,
			Attempts: int(row.Attempts), NextAttemptAt: row.NextAttemptAt.Time, ErrorCode: row.ErrorCode.String, CreatedAt: row.CreatedAt.Time, FinishedAt: row.FinishedAt.Time,
		}
		if row.StatusCode.Valid {
			status := int(row.StatusCode.Int32)
			out[i].StatusCode = &status
		}
	}
	return out, int(total), nil
}
