package conversations

import (
	"context"
	"errors"
	"fmt"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/observebase/observebase/internal/db"
	"github.com/observebase/observebase/internal/db/dbsqlc"
	"github.com/observebase/observebase/internal/revisions"
	"github.com/observebase/observebase/internal/usertext"
)

const (
	maxBodyRunes = revisions.MaxPromptRunes
	maxInt32     = 1<<31 - 1
)

type messageRefs struct {
	block   pgtype.UUID
	replyTo pgtype.UUID
}

func parseRefs(kind Kind, blockID, replyToID *string) (messageRefs, error) {
	var refs messageRefs
	if blockID != nil {
		if kind != KindObservation {
			return refs, errInvalidBlock
		}
		id, err := db.ParseUUID(*blockID)
		if err != nil {
			return refs, errInvalidBlock
		}
		refs.block = id
	}
	if replyToID != nil {
		id, err := db.ParseUUID(*replyToID)
		if err != nil {
			return refs, errInvalidReplyTo
		}
		refs.replyTo = id
	}
	return refs, nil
}

func (r messageRefs) lock(ctx context.Context, q *dbsqlc.Queries, target Target, threadID pgtype.UUID) error {
	if r.block.Valid {
		_, err := q.LockObservationBlock(ctx, dbsqlc.LockObservationBlockParams{ID: r.block, ObservationID: target.ID})
		if errors.Is(err, pgx.ErrNoRows) {
			return errInvalidBlock
		}
		if err != nil {
			return fmt.Errorf("lock observation block: %w", err)
		}
	}
	if r.replyTo.Valid {
		_, err := q.LockMessageInThread(ctx, dbsqlc.LockMessageInThreadParams{ID: r.replyTo, ThreadID: threadID})
		if errors.Is(err, pgx.ErrNoRows) {
			return errInvalidReplyTo
		}
		if err != nil {
			return fmt.Errorf("lock quoted message: %w", err)
		}
	}
	return nil
}

func validVersion(n int) bool {
	return n >= 1 && n <= maxInt32
}

func checkPanelID(panelID string) error {
	if err := revisions.ValidPanelID(panelID); err != nil {
		return &InvalidInputError{Code: CodeInvalidPanelID, Message: err.Error()}
	}
	return nil
}

func checkBody(body string) (string, []Mention, error) {
	cleaned, err := usertext.Clean("body", body, usertext.Text(maxBodyRunes))
	if err != nil {
		return "", nil, &InvalidInputError{Code: CodeInvalidBody, Message: err.Error(), Cause: err}
	}
	mentions, err := ParseMentions(cleaned)
	if err != nil {
		return "", nil, err
	}
	return cleaned, mentions, nil
}
