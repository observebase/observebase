package studio

import (
	"context"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5/pgtype"

	"github.com/observebase/observebase/internal/auth"
	"github.com/observebase/observebase/internal/db"
	"github.com/observebase/observebase/internal/db/dbsqlc"
	"github.com/observebase/observebase/internal/httpapi"
)

const (
	ShowAll       = "all"
	ShowFindings  = "findings"
	ShowQuiet     = "quiet"
	ShowNotWoken  = "not_woken"
	ThreadItem    = "thread"
	NotWokenItem  = "not_woken"
	maxRunThreads = 100
)

var Shows = []string{ShowAll, ShowFindings, ShowQuiet, ShowNotWoken}

type ThreadFinding struct {
	Title      string
	NoIncident bool
}

type RunThread struct {
	Kind        string
	ThreadID    string
	FiringID    string
	RootKind    string
	At          time.Time
	Text        string
	By          string
	TriggerID   string
	TriggerKind string
	Reason      string
	RunID       string
	RunState    string
	Finding     *ThreadFinding
	Replies     int
	Question    string
}

func (s *Service) RunThreads(ctx context.Context, by auth.Principal, agentID pgtype.UUID, show, cursor string, limit int) ([]RunThread, string, error) {
	if _, err := s.openKept(ctx, by, agentID); err != nil {
		return nil, "", err
	}
	after, ok := httpapi.DecodeTimeCursor(cursor)
	if !ok {
		return nil, "", ErrInvalidCursor
	}
	callerID, err := db.ParseUUID(by.ID)
	if err != nil {
		return nil, "", fmt.Errorf("caller id: %w", err)
	}
	params := dbsqlc.ListCustomAgentRunThreadsParams{
		AgentID: agentID, RowLimit: httpapi.Int32(limit + 1),
		CallerKind: string(by.Kind), CallerID: callerID, CallerAdmin: by.Role.AtLeast(auth.RoleAdmin),
	}
	if show != "" && show != ShowAll {
		params.Show = pgtype.Text{String: show, Valid: true}
	}
	if after != nil {
		params.CursorAt = pgtype.Timestamptz{Time: after.Time, Valid: true}
		params.CursorID = after.ID
	}
	rows, err := s.store.db.Queries().ListCustomAgentRunThreads(ctx, params)
	if err != nil {
		return nil, "", fmt.Errorf("list the runs of a custom agent: %w", err)
	}
	next := ""
	if len(rows) > limit {
		rows = rows[:limit]
		next = httpapi.EncodeTimeCursor(rows[limit-1].At.Time, rows[limit-1].ID.String())
	}
	out := make([]RunThread, len(rows))
	for i, r := range rows {
		out[i] = runThreadOf(r)
	}
	return out, next, nil
}

func runThreadOf(r dbsqlc.ListCustomAgentRunThreadsRow) RunThread {
	out := RunThread{
		Kind: r.ItemKind, RootKind: r.RootKind, At: r.At.Time, Text: r.Text, By: r.AuthorName,
		TriggerID: r.TriggerID, TriggerKind: r.TriggerKind, Reason: r.Reason, RunState: r.RunState, Replies: int(r.Replies), Question: r.Question,
	}
	if r.ItemKind == NotWokenItem {
		out.FiringID = r.ID.String()
	} else {
		out.ThreadID = r.ID.String()
	}
	if r.RunID.Valid {
		out.RunID = r.RunID.String()
	}
	if r.HasFinding {
		out.Finding = &ThreadFinding{Title: r.FindingTitle, NoIncident: r.NoIncident}
	}
	return out
}
