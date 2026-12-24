package studio

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/observebase/observebase/internal/auth"
	"github.com/observebase/observebase/internal/db"
	"github.com/observebase/observebase/internal/db/dbsqlc"
	"github.com/observebase/observebase/internal/httpapi"
)

const CodeDraftChanged = "draft_changed"

var ErrDraftNotFound = errors.New("draft not found")

type NewDraft struct {
	AgentID     pgtype.UUID
	BaseVersion int
	Body        json.RawMessage
}

type StoredDraft struct {
	RunID       string
	AgentID     string
	BaseVersion int
	Body        json.RawMessage
	UpdatedAt   time.Time
}

func (s *Service) RecordDraft(ctx context.Context, by auth.Principal, d NewDraft) (string, error) {
	requester, err := db.ParseUUID(by.ID)
	if err != nil {
		return "", fmt.Errorf("requester id: %w", err)
	}
	params := dbsqlc.InsertAgentDraftParams{
		AgentID:         d.AgentID,
		Body:            d.Body,
		RequestedByKind: string(by.Kind),
		RequestedByID:   requester,
		RequestedByName: by.Name,
	}
	if d.AgentID.Valid {
		params.BaseVersion = pgtype.Int4{Int32: httpapi.Int32(d.BaseVersion), Valid: true}
	}
	var runID pgtype.UUID
	err = s.store.db.InTx(ctx, func(q *dbsqlc.Queries) error {
		if d.AgentID.Valid {
			if _, err := q.LockCustomAgent(ctx, d.AgentID); err != nil {
				if errors.Is(err, pgx.ErrNoRows) {
					return ErrNotFound
				}
				return err
			}
		}
		var err error
		runID, err = q.InsertAgentDraft(ctx, params)
		return err
	})
	switch {
	case errors.Is(err, ErrNotFound):
		return "", err
	case err != nil:
		return "", fmt.Errorf("record a draft: %w", err)
	}
	return runID.String(), nil
}

func (s *Service) ReadDraft(ctx context.Context, by auth.Principal, runID pgtype.UUID) (StoredDraft, error) {
	requester, err := db.ParseUUID(by.ID)
	if err != nil {
		return StoredDraft{}, ErrDraftNotFound
	}
	row, err := s.store.db.Queries().GetAgentDraft(ctx, dbsqlc.GetAgentDraftParams{RunID: runID, RequestedByKind: string(by.Kind), RequestedByID: requester})
	switch {
	case errors.Is(err, pgx.ErrNoRows):
		return StoredDraft{}, ErrDraftNotFound
	case err != nil:
		return StoredDraft{}, fmt.Errorf("read a draft: %w", err)
	}
	out := StoredDraft{RunID: row.RunID.String(), BaseVersion: int(row.BaseVersion.Int32), Body: row.Body, UpdatedAt: row.UpdatedAt.Time}
	if row.AgentID.Valid {
		out.AgentID = row.AgentID.String()
	}
	return out, nil
}

func (s *Service) WriteDraft(ctx context.Context, from StoredDraft, body json.RawMessage) error {
	runID, err := db.ParseUUID(from.RunID)
	if err != nil {
		return ErrDraftNotFound
	}
	changed, err := s.store.db.Queries().UpdateAgentDraft(ctx, dbsqlc.UpdateAgentDraftParams{
		Body: body, RunID: runID, ExpectedUpdatedAt: pgtype.Timestamptz{Time: from.UpdatedAt, Valid: true},
	})
	switch {
	case err != nil:
		return fmt.Errorf("write a draft: %w", err)
	case changed == 0:
		return &InvalidInputError{Code: CodeDraftChanged, Message: "this draft was edited by someone else after you read it; read it again"}
	}
	return nil
}
