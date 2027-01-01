package revisions

import (
	"context"
	"encoding/json"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/observebase/observebase/internal/db/dbsqlc"
)

type Run struct {
	proposed bool

	ID                     pgtype.UUID
	WorkspaceID            pgtype.UUID
	DashboardID            pgtype.UUID
	CommentID              pgtype.UUID
	Status                 string
	State                  string
	Attempts               int32
	CheckFailures          int32
	LeaseUntil             pgtype.Timestamptz
	WaitsUntil             pgtype.Timestamptz
	ResultVersion          pgtype.Int4
	ResultKind             string
	BuildSavedAt           pgtype.Timestamptz
	CommittedKind          pgtype.Text
	CommittedVersion       pgtype.Int4
	CommittedDashboardID   pgtype.UUID
	Error                  pgtype.Text
	FailureCode            pgtype.Text
	RequestedByKind        string
	RequestedByID          pgtype.UUID
	RequestedByName        string
	RequestedByEmail       pgtype.Text
	CreatedAt              pgtype.Timestamptz
	StartedAt              pgtype.Timestamptz
	FinishedAt             pgtype.Timestamptz
	RunUsage               []byte
	Draft                  []byte
	Suggestion             []byte
	CancelRequestedAt      pgtype.Timestamptz
	CanceledByKind         pgtype.Text
	CanceledByID           pgtype.UUID
	CanceledByName         pgtype.Text
	ConcludeRequestedAt    pgtype.Timestamptz
	ParentID               pgtype.UUID
	ContinuesID            pgtype.UUID
	DraftCarriedTo         pgtype.UUID
	RetriesID              pgtype.UUID
	RerunOf                pgtype.UUID
	AppliesFindingID       pgtype.UUID
	AppliesRunID           pgtype.UUID
	Title                  pgtype.Text
	PinnedAt               pgtype.Timestamptz
	ArchivedAt             pgtype.Timestamptz
	Trigger                string
	AssignedKind           string
	AssignedID             pgtype.UUID
	AgentID                pgtype.UUID
	AgentName              string
	ClaimEpoch             int32
	ObservationID          pgtype.UUID
	ThreadMessageID        pgtype.UUID
	ThreadRepliedAt        pgtype.Timestamptz
	ThreadReplyAbandonedAt pgtype.Timestamptz
	ChatID                 pgtype.UUID
	ClientID               pgtype.UUID
	ConversationID         pgtype.UUID
	MessageID              pgtype.UUID
	ThreadID               pgtype.UUID
	Intent                 string
	Kind                   string
	RunKind                string
	RunOrigin              string
	Investigation          bool
	ReadRestricted         bool
	Model                  pgtype.Text
	Effort                 pgtype.Text
	Input                  Input
}

func runOf(row dbsqlc.GetRunsRow) (Run, error) {
	r := row.Run
	var input Input
	if len(r.Input) > 0 {
		if err := json.Unmarshal(r.Input, &input); err != nil {
			return Run{}, fmt.Errorf("decode the input of run %s: %w", r.ID, err)
		}
	}
	input.Prompt, input.BaseVersion, input.SubjectObservationID = row.Prompt, r.BaseVersion, r.SubjectObservationID
	var retries pgtype.UUID
	if input.Retry {
		retries = r.RerunOf
	}
	return Run{
		ID: r.ID, WorkspaceID: r.WorkspaceID, DashboardID: r.DashboardID, CommentID: row.CommentID,
		Status: string(State(r.State).Status()), State: r.State, Attempts: r.Attempt, CheckFailures: r.CheckFailures, LeaseUntil: r.LeaseUntil, WaitsUntil: row.WaitsUntil,
		ResultVersion: r.ResultVersion, ResultKind: r.ResultKind, BuildSavedAt: r.BuildSavedAt,
		CommittedKind: r.CommittedKind, CommittedVersion: r.CommittedVersion, CommittedDashboardID: r.CommittedDashboardID,
		Error: r.Error, FailureCode: r.FailureCode,
		RequestedByKind: r.RequestedByKind, RequestedByID: r.RequestedByID, RequestedByName: r.RequestedByName,
		RequestedByEmail: pgtype.Text{String: row.RequestedByEmail, Valid: row.RequestedByEmail != ""},
		CreatedAt:        r.CreatedAt, StartedAt: r.StartedAt, FinishedAt: r.FinishedAt,
		RunUsage: r.Usage, Draft: row.Draft, Suggestion: row.Suggestion,
		CancelRequestedAt: r.CancelRequestedAt, CanceledByKind: r.CanceledByKind, CanceledByID: r.CanceledByID, CanceledByName: r.CanceledByName,
		ConcludeRequestedAt: r.ConcludeRequestedAt,
		ParentID:            r.ParentID,
		ContinuesID:         r.ContinuesID, DraftCarriedTo: r.DraftCarriedTo, RetriesID: retries, RerunOf: row.RerunRoot,
		AppliesFindingID: row.AppliesFindingID, AppliesRunID: r.AppliesRunID,
		Title: r.Title, PinnedAt: row.PinnedAt, ArchivedAt: row.ArchivedAt, Trigger: row.Trigger,
		AssignedKind: row.AssignedKind, AssignedID: row.AssignedID, AgentID: r.AgentID, AgentName: r.AgentName.String, ClaimEpoch: r.ClaimEpoch,
		ObservationID: r.ObservationID, ThreadMessageID: row.ThreadMessageID,
		ThreadRepliedAt: r.ThreadRepliedAt, ThreadReplyAbandonedAt: r.ThreadReplyAbandonedAt,
		ChatID: row.ChatID, ClientID: row.ClientID, ConversationID: r.ConversationID, MessageID: r.MessageID, ThreadID: r.ThreadID,
		Intent: r.Intent, Kind: listedKind(r.Kind), RunKind: r.Kind, RunOrigin: r.Origin, Investigation: r.Kind == runKindInvestigate, ReadRestricted: r.ReadRestricted,
		Model: r.Model, Effort: r.Effort,
		Input: input,
	}, nil
}

func listedKind(runKind string) string {
	if runKind == runKindAsk || runKind == runKindInvestigate {
		return runKindInvestigate
	}
	return runKindBuild
}

func LoadRun(ctx context.Context, q *dbsqlc.Queries, id pgtype.UUID) (Run, error) {
	runs, err := LoadRuns(ctx, q, []pgtype.UUID{id})
	if err != nil {
		return Run{}, err
	}
	if len(runs) == 0 {
		return Run{}, pgx.ErrNoRows
	}
	return runs[0], nil
}

func LoadRunOf(ctx context.Context, q *dbsqlc.Queries, id pgtype.UUID, err error) (Run, error) {
	if err != nil {
		return Run{}, err
	}
	return LoadRun(ctx, q, id)
}

func LoadRuns(ctx context.Context, q *dbsqlc.Queries, ids []pgtype.UUID) ([]Run, error) {
	if len(ids) == 0 {
		return nil, nil
	}
	rows, err := q.GetRuns(ctx, ids)
	if err != nil {
		return nil, err
	}
	runs := make([]Run, len(rows))
	for i, row := range rows {
		if runs[i], err = runOf(row); err != nil {
			return nil, err
		}
	}
	return runs, nil
}

func loadRunsForAccess(ctx context.Context, q *dbsqlc.Queries, ids []pgtype.UUID) ([]Run, error) {
	rows, err := q.GetRunsForAccess(ctx, ids)
	if err != nil {
		return nil, err
	}
	runs := make([]Run, len(rows))
	for i, row := range rows {
		runs[i], err = runOf(dbsqlc.GetRunsRow{Run: row.Run, CommentID: row.CommentID, ThreadMessageID: row.ThreadMessageID, ChatID: row.ChatID})
		if err != nil {
			return nil, err
		}
	}
	return runs, nil
}

func LoadRunsOf(ctx context.Context, q *dbsqlc.Queries, ids []pgtype.UUID, err error) ([]Run, error) {
	if err != nil {
		return nil, err
	}
	return LoadRuns(ctx, q, ids)
}

const stepEvent = "step"

type Event struct {
	Kind   string
	Tool   string
	Status string
	Data   json.RawMessage
	At     time.Time
}

func (r Run) Events(ctx context.Context, q *dbsqlc.Queries) ([]Event, error) {
	events, err := eventsOfRuns(ctx, q, []pgtype.UUID{r.ID})
	return events[r.ID], err
}

func eventsOfRuns(ctx context.Context, q *dbsqlc.Queries, ids []pgtype.UUID) (map[pgtype.UUID][]Event, error) {
	rows, err := q.ListEventsOfRuns(ctx, ids)
	if err != nil {
		return nil, fmt.Errorf("read the events of runs: %w", err)
	}
	events := make(map[pgtype.UUID][]Event, len(ids))
	for _, row := range rows {
		events[row.RunID] = append(events[row.RunID], Event{Kind: row.Kind, Tool: row.Tool, Status: row.Status, Data: row.Data, At: row.At.Time})
	}
	return events, nil
}

func (e Event) Step() (Step, error) {
	var step Step
	if err := json.Unmarshal(e.Data, &step); err != nil {
		return Step{}, fmt.Errorf("decode a step event: %w", err)
	}
	step.Tool, step.Status, step.At = e.Tool, e.Status, e.At
	return step, nil
}

func (r Run) Steps(ctx context.Context, q *dbsqlc.Queries) ([]Step, error) {
	events, err := r.Events(ctx, q)
	if err != nil {
		return nil, err
	}
	return StepsOf(events)
}

func (r Run) StepsWithCalls(ctx context.Context, q *dbsqlc.Queries) ([]Step, error) {
	events, err := r.Events(ctx, q)
	if err != nil {
		return nil, err
	}
	return stepsWithCallsOf(events)
}

func stepsWithCallsOf(events []Event) ([]Step, error) {
	return stepsOf(events, true)
}

func StepsOf(events []Event) ([]Step, error) {
	return stepsOf(events, false)
}

func stepsOf(events []Event, withCalls bool) ([]Step, error) {
	steps := make([]Step, 0, len(events))
	for _, event := range events {
		if event.Kind != stepEvent {
			continue
		}
		step, err := event.Step()
		if err != nil {
			return nil, err
		}
		if !withCalls {
			step.StepCall = StepCall{}
		}
		steps = append(steps, step)
	}
	return latestStepsOfEachAttempt(steps, MaxSteps), nil
}

func latestStepsOfEachAttempt(steps []Step, limit int) []Step {
	seen := map[int]int{}
	keep := make([]bool, len(steps))
	for i := len(steps) - 1; i >= 0; i-- {
		attempt := steps[i].Attempt
		if seen[attempt] < limit {
			seen[attempt]++
			keep[i] = true
		}
	}
	kept := steps[:0:0]
	for i, step := range steps {
		if keep[i] {
			kept = append(kept, step)
		}
	}
	return kept
}

type stepColumns struct {
	tool   pgtype.Text
	status pgtype.Text
	data   []byte
}

func stepEventOf(st Step) (stepColumns, error) {
	encoded, err := json.Marshal(st)
	if err != nil {
		return stepColumns{}, fmt.Errorf("encode a step: %w", err)
	}
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(encoded, &fields); err != nil {
		return stepColumns{}, fmt.Errorf("encode a step: %w", err)
	}
	delete(fields, "tool")
	delete(fields, "status")
	delete(fields, "at")
	data, err := json.Marshal(fields)
	if err != nil {
		return stepColumns{}, fmt.Errorf("encode a step: %w", err)
	}
	return stepColumns{
		tool:   pgtype.Text{String: st.Tool, Valid: st.Tool != ""},
		status: pgtype.Text{String: st.Status, Valid: st.Status != ""},
		data:   data,
	}, nil
}

func (r Run) SavedVersion() bool { return r.CommittedKind.String == committedVersion }

func seedStep(ctx context.Context, q *dbsqlc.Queries, run pgtype.UUID, st Step) error {
	columns, err := stepEventOf(st)
	if err != nil {
		return err
	}
	if _, err := q.SeedRunStep(ctx, dbsqlc.SeedRunStepParams{ID: run, Tool: columns.tool, Status: columns.status, Data: columns.data}); err != nil {
		return fmt.Errorf("seed a step: %w", err)
	}
	return nil
}

func appendStep(ctx context.Context, q *dbsqlc.Queries, run pgtype.UUID, epoch int32, st Step) error {
	columns, err := stepEventOf(st)
	if err != nil {
		return err
	}
	if _, err := q.AppendRunStep(ctx, dbsqlc.AppendRunStepParams{ID: run, ClaimEpoch: epoch, Tool: columns.tool, Status: columns.status, Data: columns.data}); err != nil {
		return fmt.Errorf("append a step: %w", err)
	}
	return nil
}
