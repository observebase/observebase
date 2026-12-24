package transcript

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/observebase/observebase/internal/db"
	"github.com/observebase/observebase/internal/db/dbsqlc"
)

type CauseReads interface {
	GetCauseMessage(ctx context.Context, id pgtype.UUID) (dbsqlc.GetCauseMessageRow, error)
	GetWakeFiring(ctx context.Context, id pgtype.UUID) (dbsqlc.GetWakeFiringRow, error)
}

type CauseRequest struct {
	MessageID     pgtype.UUID
	ObservationID string
	ThreadAsk     bool
	ContinueNote  string
}

type storedRefs struct {
	Objects []Ref           `json:"objects"`
	Anchor  json.RawMessage `json:"anchor"`
	Wake    *storedWake     `json:"wake"`
}

type storedWake struct {
	FiringID    string `json:"firing_id"`
	TriggerKind string `json:"trigger_kind"`
	Hop         int    `json:"hop"`
}

func ReadCause(ctx context.Context, q CauseReads, in CauseRequest) (Cause, error) {
	row, err := q.GetCauseMessage(ctx, in.MessageID)
	switch {
	case errors.Is(err, pgx.ErrNoRows):
		return Cause{Refs: []Ref{}, ContinueNote: in.ContinueNote, Pointer: pointerOf(nil, in)}, nil
	case err != nil:
		return Cause{}, fmt.Errorf("read the start message: %w", err)
	}
	var refs storedRefs
	if len(row.Refs) > 0 {
		if err := json.Unmarshal(row.Refs, &refs); err != nil {
			return Cause{}, fmt.Errorf("read the start message refs: %w", err)
		}
	}
	cause := Cause{
		Kind: row.Kind,
		Message: Message{
			ID: uuidText(row.ID), Author: row.AuthorName, Kind: row.Kind, CreatedAt: row.CreatedAt.Time, Body: row.Body,
		},
		Refs:         unnamed(refs.Objects),
		ContinueNote: in.ContinueNote,
		Pointer:      pointerOf(refs.Anchor, in),
	}
	if refs.Wake != nil {
		wake, err := readWake(ctx, q, *refs.Wake, row)
		if err != nil {
			return Cause{}, err
		}
		cause.Wake = &wake
	}
	return cause, nil
}

func readWake(ctx context.Context, q CauseReads, stored storedWake, message dbsqlc.GetCauseMessageRow) (Wake, error) {
	wake := Wake{Trigger: message.Body, Rule: stored.TriggerKind, At: message.CreatedAt.Time, Hop: stored.Hop}
	if stored.FiringID == "" {
		return wake, nil
	}
	id, err := db.ParseUUID(stored.FiringID)
	if err != nil {
		return wake, nil
	}
	firing, err := q.GetWakeFiring(ctx, id)
	switch {
	case errors.Is(err, pgx.ErrNoRows):
		return wake, nil
	case err != nil:
		return Wake{}, fmt.Errorf("read the firing of a wake: %w", err)
	}
	wake.Trigger, wake.Value = splitRuleSummary(firing.Summary)
	wake.Rule, wake.At, wake.Hop = firing.TriggerKind, firing.FiredAt.Time, int(firing.Hop)
	return wake, nil
}

func splitRuleSummary(summary string) (string, string) {
	const open = " (now "
	i := strings.LastIndex(summary, open)
	if i < 0 || !strings.HasSuffix(summary, ")") {
		return summary, ""
	}
	return summary[:i], summary[i+len(open) : len(summary)-1]
}

func pointerOf(anchor json.RawMessage, in CauseRequest) Pointer {
	p := Pointer{ThreadAsk: in.ThreadAsk}
	if in.ObservationID != "" {
		id := in.ObservationID
		p.ObservationID = &id
	}
	if len(anchor) == 0 || string(anchor) == "null" {
		return p
	}
	var fields map[string]json.RawMessage
	if json.Unmarshal(anchor, &fields) != nil {
		p.Anchor = anchor
		return p
	}
	if raw, ok := fields["block_id"]; ok {
		var id string
		if json.Unmarshal(raw, &id) == nil && id != "" {
			p.BlockID = &id
		}
		delete(fields, "block_id")
	}
	delete(fields, "panel_id")
	delete(fields, "annotation_id")
	if len(fields) > 0 {
		p.Anchor, _ = json.Marshal(fields)
	}
	return p
}

func unnamed(refs []Ref) []Ref {
	out := make([]Ref, len(refs))
	for i, r := range refs {
		r.Name = ""
		out[i] = r
	}
	return out
}

func uuidText(id pgtype.UUID) string {
	return uuid.UUID(id.Bytes).String()
}
