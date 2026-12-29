package revisions

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/observebase/observebase/internal/auth"
	"github.com/observebase/observebase/internal/db"
	"github.com/observebase/observebase/internal/db/dbsqlc"
	"github.com/observebase/observebase/internal/origin"
)

const (
	runKindAsk         = "ask"
	runKindInvestigate = "investigate"
	runKindBuild       = "build"
	runKindRevise      = "revise"
	runKindSearch      = "search"

	runOriginUser    = "user"
	runOriginMention = "mention"
	runOriginAgent   = "agent"
	runOriginSystem  = "system"
)

type newRun struct {
	id         pgtype.UUID
	chat       pgtype.UUID
	thread     priorThread
	kind       string
	intent     Intent
	by         auth.Principal
	assignee   Assignee
	trigger    string
	dashboard  pgtype.UUID
	appliesRun pgtype.UUID
	continues  pgtype.UUID
	retries    pgtype.UUID
	model      pgtype.Text
	effort     pgtype.Text
	input      Input
	clientID   pgtype.UUID
	conclude   bool
	started    *startedThread
}

func askKind(investigation bool) string {
	if investigation {
		return runKindInvestigate
	}
	return runKindAsk
}

func runOrigin(trigger string, input Input) string {
	switch trigger {
	case runOriginMention:
		return runOriginMention
	case "schedule", "webhook":
		return runOriginAgent
	}
	if agent := decodeScope(input.Scope).Agent; agent != nil && agent.TriggerID != "" {
		return runOriginAgent
	}
	return runOriginUser
}

func checkAgentQueue(ctx context.Context, q *dbsqlc.Queries, agentID pgtype.UUID) error {
	waiting, err := q.CountRunsWaitingForAgent(ctx, agentID)
	if err != nil {
		return fmt.Errorf("count the runs waiting for the agent: %w", err)
	}
	if waiting >= MaxWaitingForAgent {
		return ErrAgentQueueFull
	}
	return nil
}

func insertRun(ctx context.Context, q *dbsqlc.Queries, p newRun) (Run, error) {
	requesterID, err := db.ParseUUID(p.by.ID)
	if err != nil {
		return Run{}, fmt.Errorf("requester id: %w", err)
	}
	agentID, err := agentOfRun(ctx, q, p.assignee, p.input)
	if err != nil {
		return Run{}, err
	}
	if !p.assignee.builtin() {
		if err := checkAgentQueue(ctx, q, agentID); err != nil {
			return Run{}, err
		}
	}
	id := p.id
	if !id.Valid {
		id = pgtype.UUID{Bytes: uuid.New(), Valid: true}
	}
	input := p.input
	input.Retry = p.retries.Valid
	if err := input.Validate(); err != nil {
		return Run{}, err
	}
	origin := runOrigin(p.trigger, input)
	if a2aTask(ctx) {
		origin = runOriginA2A
	}
	at, err := placeRun(ctx, q, p, id, requesterID, origin)
	if err != nil {
		return Run{}, err
	}
	if err := notifyPlaced(ctx, q, at); err != nil {
		return Run{}, err
	}
	if p.chat.Valid {
		input.Prompt = ""
	}
	encoded, err := json.Marshal(input)
	if err != nil {
		return Run{}, fmt.Errorf("encode run input: %w", err)
	}
	rerun := p.retries
	if !rerun.Valid {
		rerun = rerunOf(ctx)
	}
	if _, err := q.InsertRun(ctx, dbsqlc.InsertRunParams{
		ID:                   id,
		ConversationID:       at.conversation,
		MessageID:            at.message,
		ThreadID:             at.thread,
		Kind:                 p.kind,
		Intent:               string(p.intent),
		AgentID:              agentID,
		RequestedByKind:      string(p.by.Kind),
		RequestedByID:        requesterID,
		RequestedByName:      p.by.Name,
		Origin:               origin,
		DashboardID:          p.dashboard,
		AppliesRunID:         p.appliesRun,
		ContinuesID:          p.continues,
		ParentID:             p.started.parentID(),
		RerunOf:              rerun,
		Model:                p.model,
		Effort:               p.effort,
		Input:                encoded,
		Conclude:             p.conclude,
		BaseVersion:          input.BaseVersion,
		SubjectObservationID: input.SubjectObservationID,
	}); err != nil {
		return Run{}, err
	}
	run, err := LoadRun(ctx, q, id)
	if err != nil {
		return Run{}, err
	}
	return run, openThread(ctx, q, run, ThreadOpener{})
}

func insertChatTurn(ctx context.Context, q *dbsqlc.Queries, id pgtype.UUID, p newRun, requesterID pgtype.UUID) (pgtype.UUID, error) {
	refs, err := chatTurnRefs(p)
	if err != nil {
		return pgtype.UUID{}, err
	}
	author := dbsqlc.InsertChatTurnMessageParams{AuthorKind: string(p.by.Kind), AuthorID: requesterID, AuthorName: p.by.Name, AuthorEmail: pgtype.Text{String: p.by.Email, Valid: p.by.Email != ""}}
	if p.started != nil {
		author = p.started.author()
	}
	var client pgtype.Text
	if p.clientID.Valid {
		client = pgtype.Text{String: p.clientID.String(), Valid: true}
	}
	message, err := q.InsertChatTurnMessage(ctx, dbsqlc.InsertChatTurnMessageParams{
		ID:             id,
		ConversationID: p.chat,
		AuthorKind:     author.AuthorKind,
		AuthorID:       author.AuthorID,
		AuthorName:     author.AuthorName,
		AuthorEmail:    author.AuthorEmail,
		Origin:         p.input.Origin,
		OriginClient:   p.input.OriginClient,
		Body:           p.input.Prompt,
		Refs:           refs,
		ClientID:       client,
	})
	if err != nil {
		return pgtype.UUID{}, clientIDTaken(err, p.clientID, "record the chat turn")
	}
	return message, nil
}

func chatTurnRefs(p newRun) ([]byte, error) {
	refs := map[string]any{}
	if len(p.input.Context) > 0 {
		refs["objects"] = json.RawMessage(p.input.Context)
	}
	if p.started != nil {
		refs["started"] = p.started.refs()
	}
	encoded, err := json.Marshal(refs)
	if err != nil {
		return nil, fmt.Errorf("encode chat turn references: %w", err)
	}
	return encoded, nil
}

func agentOfRun(ctx context.Context, q *dbsqlc.Queries, assignee Assignee, input Input) (pgtype.UUID, error) {
	if agent := decodeScope(input.Scope).Agent; agent != nil {
		id, err := db.ParseUUID(agent.ID)
		if err != nil {
			return pgtype.UUID{}, fmt.Errorf("custom agent id: %w", err)
		}
		return id, nil
	}
	if assignee.builtin() {
		return pgtype.UUID{}, nil
	}
	return AgentOf(ctx, q, assignee)
}

func AgentOf(ctx context.Context, q *dbsqlc.Queries, assignee Assignee) (pgtype.UUID, error) {
	params := dbsqlc.AgentOfAssigneeParams{Kind: string(assignee.Kind), ID: assignee.ID}
	id, err := q.AgentOfAssignee(ctx, params)
	if err == nil {
		return id, nil
	}
	if !errors.Is(err, pgx.ErrNoRows) {
		return pgtype.UUID{}, fmt.Errorf("read the agent of the assignee: %w", err)
	}
	if assignee.Kind == AssignA2A {
		return pgtype.UUID{}, ErrAssigneeUnavailable
	}
	for _, suffixed := range []bool{false, true} {
		id, err = q.InsertAgentOfAssignee(ctx, dbsqlc.InsertAgentOfAssigneeParams{ID: params.ID, Kind: params.Kind, Suffixed: suffixed})
		if errors.Is(err, pgx.ErrNoRows) {
			id, err = q.AgentOfAssignee(ctx, params)
		}
		if !errors.Is(err, pgx.ErrNoRows) {
			break
		}
	}
	if err != nil {
		return pgtype.UUID{}, fmt.Errorf("give the assignee an agent: %w", err)
	}
	return id, nil
}

func requestInput(ctx context.Context, prompt string) Input {
	originKind, originClient := origin.From(ctx).Columns()
	return Input{
		Prompt: prompt, Origin: originKind, OriginClient: originClient,
		TimeZone: timeZoneColumn(ctx), AsOf: asOfColumn(ctx), Scope: scopeColumn(ctx), Context: contextColumn(ctx), AgentID: pickedAgentOf(ctx), KindOpen: kindOpen(ctx),
	}
}

func runOfFinding(ctx context.Context, q *dbsqlc.Queries, finding pgtype.UUID) (pgtype.UUID, error) {
	if !finding.Valid {
		return pgtype.UUID{}, nil
	}
	run, err := q.RunOfFinding(ctx, finding)
	if errors.Is(err, pgx.ErrNoRows) {
		return pgtype.UUID{}, ErrFindingNotFound
	}
	if err != nil {
		return pgtype.UUID{}, fmt.Errorf("read the run of the applied answer: %w", err)
	}
	return run, nil
}

func endRuns(ctx context.Context, q *dbsqlc.Queries, ids []pgtype.UUID, state State, message string, code FailureCode, usage []byte) ([]Run, error) {
	if len(ids) == 0 {
		return nil, nil
	}
	ended, err := q.EndRuns(ctx, dbsqlc.EndRunsParams{
		Ids: ids, EndedState: string(state), Error: pgtype.Text{String: message, Valid: true}, FailureCode: failureText(code), Usage: usage,
	})
	if err != nil {
		return nil, fmt.Errorf("end runs: %w", err)
	}
	return LoadRuns(ctx, q, ended)
}

func settleHeld(ctx context.Context, q *dbsqlc.Queries, claimed Run, usage []byte) (Run, error) {
	id, err := q.LockHeldRunToSettle(ctx, dbsqlc.LockHeldRunToSettleParams{ID: claimed.ID, ClaimEpoch: claimed.ClaimEpoch, FromStates: RunMachine.From(ActionSettle)})
	if err != nil {
		return Run{}, err
	}
	ended, err := endRuns(ctx, q, []pgtype.UUID{id}, StateCanceled, CanceledMessage, FailureCanceled, usage)
	if err != nil {
		return Run{}, err
	}
	if len(ended) == 0 {
		return Run{}, pgx.ErrNoRows
	}
	return ended[0], nil
}

func releaseHeld(ctx context.Context, q *dbsqlc.Queries, claimed Run, checkFailed bool) (Run, error) {
	id, err := q.ReleaseRun(ctx, dbsqlc.ReleaseRunParams{ID: claimed.ID, ClaimEpoch: claimed.ClaimEpoch, FromStates: RunMachine.From(ActionRelease), CheckFailed: checkFailed})
	if err != nil {
		return Run{}, err
	}
	return LoadRun(ctx, q, id)
}

type ListedRun struct {
	dbsqlc.ListRunsByRow
	Input Input
}

func listedRuns(rows []dbsqlc.ListRunsByRow) ([]ListedRun, error) {
	listed := make([]ListedRun, len(rows))
	for i, row := range rows {
		listed[i] = ListedRun{ListRunsByRow: row}
		if len(row.Input) == 0 {
			continue
		}
		if err := json.Unmarshal(row.Input, &listed[i].Input); err != nil {
			return nil, fmt.Errorf("decode the input of run %s: %w", row.ID, err)
		}
	}
	return listed, nil
}
