package transcript

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	threaddigest "github.com/observebase/observebase/internal/conversations/digest"
	"github.com/observebase/observebase/internal/db/dbsqlc"
	"github.com/observebase/observebase/internal/folders"
	"github.com/observebase/observebase/internal/objects"
)

const (
	openThreads  = 10
	recentWakes  = 5
	triggerWakes = 5
)

var lastUUID = [16]byte{0xff, 0xff, 0xff, 0xff, 0xff, 0xff, 0xff, 0xff, 0xff, 0xff, 0xff, 0xff, 0xff, 0xff, 0xff, 0xff}

type SiblingReads interface {
	NoteReads
	GetSiblingChat(ctx context.Context, id pgtype.UUID) (dbsqlc.GetSiblingChatRow, error)
	ListOpenThreadDigests(ctx context.Context, arg dbsqlc.ListOpenThreadDigestsParams) ([]dbsqlc.ListOpenThreadDigestsRow, error)
	ListWakeDigests(ctx context.Context, arg dbsqlc.ListWakeDigestsParams) ([]dbsqlc.ListWakeDigestsRow, error)
	ListTriggerWakeDigests(ctx context.Context, arg dbsqlc.ListTriggerWakeDigestsParams) ([]dbsqlc.ListTriggerWakeDigestsRow, error)
}

type SiblingRequest struct {
	Place        PlaceRequest
	TriggerID    pgtype.UUID
	Levels       folders.Levels
	WriteFolders []pgtype.UUID
}

type rootRow struct {
	ID     pgtype.UUID
	Body   string
	Digest []byte
}

func ReadSiblings(ctx context.Context, q SiblingReads, in SiblingRequest) ([]Digest, error) {
	if !in.Place.ConversationID.Valid {
		return []Digest{}, nil
	}
	if in.Place.Before.IsZero() {
		return nil, ErrNoCutoff
	}
	chat, err := q.GetSiblingChat(ctx, in.Place.ConversationID)
	switch {
	case errors.Is(err, pgx.ErrNoRows):
		return []Digest{}, nil
	case err != nil:
		return nil, fmt.Errorf("read the subject of the run's chat: %w", err)
	}
	if !chat.SharedID.Valid {
		return []Digest{}, nil
	}
	if chat.SubjectKind == "agent" {
		return readRunSiblings(ctx, q, chat, in)
	}
	rows, err := q.ListOpenThreadDigests(ctx, dbsqlc.ListOpenThreadDigestsParams{
		ConversationID: chat.SharedID, ThreadID: in.Place.ThreadID, Before: timestamp(in.Place.Before), Most: openThreads,
	})
	if err != nil {
		return nil, fmt.Errorf("read the open threads beside the run: %w", err)
	}
	roots := make([]rootRow, len(rows))
	for i, row := range rows {
		roots[i] = rootRow(row)
	}
	return siblingDigests(roots), nil
}

func readRunSiblings(ctx context.Context, q SiblingReads, chat dbsqlc.GetSiblingChatRow, in SiblingRequest) ([]Digest, error) {
	if chat.Private {
		notebook, readable, err := openNotebook(ctx, q, NotesRequest{AgentID: chat.AgentID, Asked: true, WriteFolders: in.WriteFolders}, in.Levels)
		if err != nil {
			return nil, err
		}
		if !readable || notebook.keptWithAdmins {
			return []Digest{}, nil
		}
	}
	conversation := chat.SharedID
	recent, err := q.ListWakeDigests(ctx, dbsqlc.ListWakeDigestsParams{
		RunNow: chat.Private, ConversationID: conversation, ThreadID: in.Place.ThreadID, Before: timestamp(in.Place.Before), Most: recentWakes,
	})
	if err != nil {
		return nil, fmt.Errorf("read the agent's last wakes: %w", err)
	}
	roots := make([]rootRow, 0, len(recent)+triggerWakes)
	for _, row := range recent {
		roots = append(roots, rootRow{ID: row.ID, Body: row.Body, Digest: row.Digest})
	}
	if in.TriggerID.Valid {
		before, beforeID := timestamp(in.Place.Before), pgtype.UUID{Bytes: lastUUID, Valid: true}
		if len(recent) == recentWakes {
			before, beforeID = recent[len(recent)-1].CreatedAt, recent[len(recent)-1].ID
		}
		earlier, err := q.ListTriggerWakeDigests(ctx, dbsqlc.ListTriggerWakeDigestsParams{
			TriggerID: in.TriggerID, ConversationID: conversation, ThreadID: in.Place.ThreadID, Before: before, BeforeID: beforeID, Most: triggerWakes,
		})
		if err != nil {
			return nil, fmt.Errorf("read the earlier wakes of the trigger: %w", err)
		}
		for _, row := range earlier {
			if !slices.ContainsFunc(roots, func(r rootRow) bool { return r.ID == row.ID }) {
				roots = append(roots, rootRow(row))
			}
		}
	}
	return siblingDigests(roots), nil
}

func siblingDigests(newestFirst []rootRow) []Digest {
	out := make([]Digest, 0, len(newestFirst))
	for _, row := range slices.Backward(newestFirst) {
		var d threaddigest.Digest
		if len(row.Digest) == 0 || json.Unmarshal(row.Digest, &d) != nil || d.V != threaddigest.Version {
			d = threaddigest.Digest{V: threaddigest.Version, Root: objects.Cut(row.Body, threaddigest.MaxText)}
		}
		out = append(out, digestOf(uuidText(row.ID), d))
	}
	return out
}
