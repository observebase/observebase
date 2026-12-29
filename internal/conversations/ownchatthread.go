package conversations

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/observebase/observebase/internal/actor"
	"github.com/observebase/observebase/internal/auth"
	"github.com/observebase/observebase/internal/db"
	"github.com/observebase/observebase/internal/db/dbsqlc"
	"github.com/observebase/observebase/internal/httpapi"
)

func (s *Service) SetOwnChatThreadStatus(ctx context.Context, by auth.Principal, id pgtype.UUID, status string, resolvedByVersion *int) (OwnChatThread, error) {
	owner, err := db.ParseUUID(by.ID)
	if err != nil {
		return OwnChatThread{}, fmt.Errorf("chat owner id: %w", err)
	}
	own := dbsqlc.LockOwnChatThreadParams{ID: id, OwnerKind: string(by.Kind), OwnerID: owner}
	var updated dbsqlc.LockOwnChatThreadRow
	err = s.db.InTx(ctx, func(q *dbsqlc.Queries) error {
		row, err := q.LockOwnChatThread(ctx, own)
		if err != nil {
			return threadLookup(err)
		}
		if resolvedByVersion != nil {
			return errVersionNeedsDashboard
		}
		params := dbsqlc.SetThreadRootStatusParams{ID: row.ID, Status: status}
		if status == StatusResolved {
			if params, err = resolvedBy(ctx, by, row.ID); err != nil {
				return err
			}
		}
		_, err = q.SetThreadRootStatus(ctx, params)
		if errors.Is(err, pgx.ErrNoRows) {
			updated = row
			return nil
		}
		if err != nil {
			return fmt.Errorf("set the status of a private chat's thread: %w", err)
		}
		if updated, err = q.LockOwnChatThread(ctx, own); err != nil {
			return threadLookup(err)
		}
		return notifyStored(ctx, q, row.ConversationID, row.ID, row.ID)
	})
	if err != nil {
		return OwnChatThread{}, err
	}
	thread := ownChatThread(updated)
	return thread, s.withAgents(ctx, s.db.Queries(), by, thread.resolvers()...)
}

type OwnChatThread struct {
	ID             string
	ChatID         string
	Status         string
	AllowedActions []string
	ResolvedAt     *time.Time
	ResolvedBy     *actor.Actor
}

func (t OwnChatThread) resolvers() []*actor.Actor {
	if t.ResolvedBy == nil {
		return nil
	}
	return []*actor.Actor{t.ResolvedBy}
}

func ownChatThread(row dbsqlc.LockOwnChatThreadRow) OwnChatThread {
	t := OwnChatThread{
		ID: row.ID.String(), ChatID: row.ConversationID.String(), Status: row.Status, ResolvedAt: timeOf(row.ResolvedAt),
		AllowedActions: allowedActions(row.Status, rights{Comment: true, Edit: true, Started: true}, false),
	}
	if row.ResolvedByKind.Valid {
		resolver := actor.FromColumns(actor.Columns{
			Kind: row.ResolvedByKind.String, ID: row.ResolvedByID, Name: row.ResolvedByName.String, Origin: optionalText(row.ResolvedOrigin), Client: optionalText(row.ResolvedOriginClient),
		})
		t.ResolvedBy = &resolver
	}
	return t
}

type ownChatThreadJSON struct {
	ID             string      `json:"id"`
	ChatID         string      `json:"chat_id"`
	Status         string      `json:"status"`
	AllowedActions []string    `json:"allowed_actions"`
	ResolvedAt     *string     `json:"resolved_at"`
	ResolvedActor  *actor.JSON `json:"resolved_actor"`
}

func (th *Threads) setOwnChatThreadStatus(c *gin.Context, id pgtype.UUID, status string, resolvedByVersion *int) {
	thread, err := th.service.SetOwnChatThreadStatus(c.Request.Context(), httpapi.Caller(c), id, status, resolvedByVersion)
	if err != nil {
		th.fail(c, "set the status of a private chat's thread", err)
		return
	}
	out := ownChatThreadJSON{ID: thread.ID, ChatID: thread.ChatID, Status: thread.Status, AllowedActions: thread.AllowedActions, ResolvedAt: formatOptional(thread.ResolvedAt)}
	if thread.ResolvedBy != nil {
		resolver := thread.ResolvedBy.JSON()
		out.ResolvedActor = &resolver
	}
	c.JSON(http.StatusOK, gin.H{"thread": out})
}

func optionalText(s string) pgtype.Text { return pgtype.Text{String: s, Valid: s != ""} }
