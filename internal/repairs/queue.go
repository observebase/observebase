package repairs

import (
	"context"
	"errors"
	"fmt"

	"github.com/jackc/pgx/v5/pgtype"

	"github.com/observebase/observebase/internal/auth"
	"github.com/observebase/observebase/internal/conversations/subject"
	"github.com/observebase/observebase/internal/db"
	"github.com/observebase/observebase/internal/db/dbsqlc"
	"github.com/observebase/observebase/internal/folders"
	"github.com/observebase/observebase/internal/revisions"
)

var errSkipped = errors.New("dashboard skipped")

type Planner func(ctx context.Context, q *dbsqlc.Queries, levels folders.Levels, id pgtype.UUID) (latest int, prompt, reason string, err error)

type Queue struct {
	db        *db.DB
	access    *folders.Access
	revisions *revisions.Service
}

func NewQueue(d *db.DB, access *folders.Access, revisions *revisions.Service) *Queue {
	return &Queue{db: d, access: access, revisions: revisions}
}

type Batch struct {
	queue  *Queue
	by     auth.Principal
	Levels folders.Levels
	plan   Planner
	seen   map[pgtype.UUID]bool
	out    Outcome
}

func (q *Queue) Begin(ctx context.Context, by auth.Principal, plan Planner) (*Batch, error) {
	if !q.revisions.BuiltIn(ctx) {
		return nil, revisions.ErrUnavailable
	}
	levels, err := q.access.Levels(ctx, by)
	if err != nil {
		return nil, err
	}
	return &Batch{queue: q, by: by, Levels: levels, plan: plan, seen: map[pgtype.UUID]bool{}, out: Outcome{Queued: []Queued{}, Skipped: []Skipped{}}}, nil
}

func (b *Batch) Outcome() Outcome { return b.out }

func (b *Batch) Each(ctx context.Context, ids []pgtype.UUID) error {
	for _, id := range ids {
		if err := b.Add(ctx, id); err != nil {
			return err
		}
	}
	return nil
}

func (b *Batch) Add(ctx context.Context, id pgtype.UUID) error {
	if b.seen[id] {
		return nil
	}
	b.seen[id] = true
	var reason string
	var queued revisions.Run
	err := b.queue.db.InTx(ctx, func(q *dbsqlc.Queries) error {
		conversation, err := openSharedChat(ctx, q, id)
		if err != nil {
			return err
		}
		if err := q.LockRunsForDashboard(ctx, id); err != nil {
			return fmt.Errorf("lock agent requests: %w", err)
		}
		latest, prompt, why, err := b.plan(ctx, q, b.Levels, id)
		if err != nil {
			return err
		}
		if why != "" {
			reason = why
			return errSkipped
		}
		queued, err = b.queue.revisions.Enqueue(revisions.WithPost(ctx, repairPost(conversation, b.by)), q, revisions.EnqueueParams{DashboardID: id, Prompt: prompt, BaseVersion: latest, By: b.by})
		if err != nil {
			return err
		}
		return q.TouchConversation(ctx, conversation)
	})
	switch {
	case errors.Is(err, errSkipped):
	case db.IsForeignKeyViolation(err), errors.Is(err, subject.ErrNotFound):
		reason = ReasonNotFound
	case err != nil:
		return err
	}
	if reason != "" {
		b.out.Skipped = append(b.out.Skipped, Skipped{DashboardID: id.String(), Reason: reason})
		return nil
	}
	b.out.Queued = append(b.out.Queued, Queued{DashboardID: id.String(), RequestID: queued.ID.String()})
	return nil
}

func Admit(ctx context.Context, q *dbsqlc.Queries, levels folders.Levels, id, folder pgtype.UUID, provisioned bool) (string, error) {
	abilities := levels.Of(folder)
	switch {
	case !abilities.View:
		return ReasonNotFound, nil
	case !abilities.Edit:
		return ReasonForbidden, nil
	case provisioned:
		return ReasonProvisioned, nil
	}
	active, err := q.CountActiveDashboardApplies(ctx, id)
	if err != nil {
		return "", fmt.Errorf("count active agent requests: %w", err)
	}
	if active > 0 {
		return ReasonActive, nil
	}
	return "", nil
}

func openSharedChat(ctx context.Context, q *dbsqlc.Queries, dashboard pgtype.UUID) (pgtype.UUID, error) {
	conversation, err := subject.OpenShared(ctx, q, subject.Dashboard, dashboard)
	if err != nil {
		return pgtype.UUID{}, err
	}
	_, err = subject.Lock(ctx, q, subject.Place{Kind: subject.Dashboard, ID: dashboard, Conversation: conversation}, subject.Shared)
	return conversation, err
}

func repairPost(conversation pgtype.UUID, by auth.Principal) revisions.Post {
	var author pgtype.UUID
	_ = author.Scan(by.ID)
	return revisions.Post{
		ConversationID: conversation, Kind: revisions.PostSystem,
		AuthorKind: string(by.Kind), AuthorID: author, AuthorName: by.Name, Body: "Repair requested",
	}
}
