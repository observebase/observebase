package actionrequests

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/observebase/observebase/internal/activity"
	"github.com/observebase/observebase/internal/actor"
	"github.com/observebase/observebase/internal/agent/tools"
	"github.com/observebase/observebase/internal/alerts"
	"github.com/observebase/observebase/internal/auth"
	"github.com/observebase/observebase/internal/datasource"
	"github.com/observebase/observebase/internal/db"
	"github.com/observebase/observebase/internal/db/dbsqlc"
	"github.com/observebase/observebase/internal/httpapi"
	"github.com/observebase/observebase/internal/inboundmcp"
	"github.com/observebase/observebase/internal/lifecycle"
	"github.com/observebase/observebase/internal/logattrs"
	"github.com/observebase/observebase/internal/usertext"
	"github.com/observebase/observebase/internal/workspace"
)

const (
	OpenFor        = time.Hour
	MaxWaiting     = 20
	MaxReasonRunes = 1000

	pruneBatch     = 500
	keptFor        = 90 * 24 * time.Hour
	abandonedAfter = 5 * time.Minute
	failureStopped = "server_stopped"
)

var (
	ErrNotFound  = tools.ErrActionNotFound
	ErrForbidden = errors.New("only a user with the Editor role or higher can approve an action")
	ErrChanged   = errors.New("this is not the action that was shown; read it again before you decide")
	ErrTooMany   = fmt.Errorf("%w: at most %d may; go on once some are decided", tools.ErrTooManyActions, MaxWaiting)
)

type Runs interface {
	MayReadRuns(ctx context.Context, by auth.Principal, ids []pgtype.UUID) (map[pgtype.UUID]bool, error)
}

type Request struct {
	ID          pgtype.UUID
	Action      inboundmcp.Action
	Digest      string
	Reason      string
	RequestedBy actor.Actor
	RunID       pgtype.UUID
	State       State
	CreatedAt   time.Time
	ExpiresAt   time.Time
	DecidedBy   *auth.Principal
	DecidedAt   *time.Time
	FinishedAt  *time.Time
	Failure     string
	Result      string
	ResultCut   bool
	Approvals   []Approval
	Rules       []RuleProgress

	approvalSpent bool
}

type Proposal struct {
	Source    string
	Tool      string
	Arguments json.RawMessage
	Reason    string
}

type Service struct {
	db      *db.DB
	sources *inboundmcp.Service
	runs    Runs
	policy  Policy
	logger  *slog.Logger
}

func New(database *db.DB, sources *inboundmcp.Service, runs Runs, logger *slog.Logger) *Service {
	return &Service{db: database, sources: sources, runs: runs, logger: logger}
}

func (s *Service) Propose(ctx context.Context, by auth.Principal, p Proposal) (Request, error) {
	reason, err := usertext.Clean("reason", p.Reason, usertext.Text(MaxReasonRunes))
	if err != nil {
		return Request{}, err
	}
	action, err := s.sources.PlanAction(ctx, p.Source, p.Tool, p.Arguments)
	if err != nil {
		return Request{}, err
	}
	requester, digest := activity.By(ctx, by), action.Digest()
	columns, err := requester.Columns()
	if err != nil {
		return Request{}, fmt.Errorf("propose an action: %w", err)
	}
	var row dbsqlc.ActionRequest
	err = s.db.InTx(ctx, func(q *dbsqlc.Queries) error {
		if err := q.LockActionRequester(ctx, workspace.LockKey(ctx, "action_requests:"+by.ID)); err != nil {
			return err
		}
		waiting, err := q.WaitingActionRequestsOf(ctx, dbsqlc.WaitingActionRequestsOfParams{RequestedByKind: columns.Kind, RequestedByID: columns.ID})
		if err != nil {
			return err
		}
		if i := slices.IndexFunc(waiting, func(r dbsqlc.ActionRequest) bool { return r.Digest == digest }); i >= 0 {
			row = waiting[i]
			return nil
		}
		if len(waiting) >= MaxWaiting {
			return ErrTooMany
		}
		row, err = q.InsertActionRequest(ctx, dbsqlc.InsertActionRequestParams{
			SourceID: action.SourceID, SourceUid: action.SourceUID, SourceName: action.SourceName, SourceUrl: action.SourceURL, SourceAudience: string(action.Audience),
			Tool: action.Tool, ToolHash: action.ToolHash, Destructive: action.Destructive, Arguments: action.Arguments, Digest: digest, Reason: reason,
			RequestedByKind: columns.Kind, RequestedByID: columns.ID, RequestedByName: columns.Name, Origin: columns.Origin, OriginClient: columns.Client, RunID: columns.RunID,
			OpenSeconds: httpapi.Int32(int(OpenFor / time.Second)),
		})
		if err != nil {
			return err
		}
		return recordState(ctx, q, requester, row)
	})
	if err != nil {
		return Request{}, err
	}
	return requestOf(row, false), nil
}

func (s *Service) Get(ctx context.Context, by auth.Principal, id pgtype.UUID) (Request, error) {
	found, err := s.read(ctx, by, id)
	if err != nil {
		return Request{}, err
	}
	out := []Request{found}
	if err := s.loadApprovals(ctx, by, out); err != nil {
		return Request{}, err
	}
	return out[0], nil
}

func (s *Service) read(ctx context.Context, by auth.Principal, id pgtype.UUID) (Request, error) {
	row, err := s.db.Queries().GetActionRequest(ctx, id)
	if errors.Is(err, pgx.ErrNoRows) {
		return Request{}, ErrNotFound
	}
	if err != nil {
		return Request{}, fmt.Errorf("get action request: %w", err)
	}
	r := row.ActionRequest
	visible, err := s.visible(ctx, by, []dbsqlc.ListActionRequestKeysRow{{
		ID: r.ID, CreatedAt: r.CreatedAt, RunID: r.RunID, RequestedByKind: r.RequestedByKind, RequestedByID: r.RequestedByID,
		SourceAudience: r.SourceAudience, Audience: row.Audience,
	}})
	if err != nil {
		return Request{}, err
	}
	if len(visible) == 0 {
		return Request{}, ErrNotFound
	}
	datasource.NoteRead(ctx, datasource.Audience(r.SourceAudience))
	datasource.NoteRead(ctx, datasource.Audience(row.Audience))
	return requestOf(r, row.Lapsed), nil
}

func (s *Service) loadApprovals(ctx context.Context, by auth.Principal, requests []Request) error {
	if err := s.withRules(ctx, requests); err != nil {
		return err
	}
	return withApprovals(ctx, s.db.Queries(), by, requests)
}

type Query struct {
	OnlyWaiting bool
	RunID       pgtype.UUID
	After       *httpapi.TimeCursor
	Offset      int
	Limit       int
}

type Page struct {
	Requests []Request
	Next     *httpapi.TimeCursor
	Total    int
}

func (s *Service) List(ctx context.Context, by auth.Principal, q Query) (Page, error) {
	columns, err := activity.By(ctx, by).Columns()
	if err != nil {
		return Page{}, fmt.Errorf("list action requests: %w", err)
	}
	keys, err := s.db.Queries().ListActionRequestKeys(ctx, dbsqlc.ListActionRequestKeysParams{
		Anyone: by.Role.AtLeast(auth.RoleEditor), RequestedByKind: columns.Kind, RequestedByID: columns.ID,
		OnlyWaiting: q.OnlyWaiting, RunID: q.RunID,
	})
	if err != nil {
		return Page{}, fmt.Errorf("list action requests: %w", err)
	}
	visible, err := s.visible(ctx, by, keys)
	if err != nil {
		return Page{}, err
	}
	start := min(q.Offset, len(visible))
	if q.After != nil {
		start = firstAfter(visible, *q.After)
	}
	end := min(start+q.Limit, len(visible))
	page := Page{Requests: []Request{}, Total: len(visible)}
	if start == end {
		return page, nil
	}
	if end < len(visible) {
		last := visible[end-1]
		page.Next = &httpapi.TimeCursor{Time: last.CreatedAt.Time, ID: last.ID}
	}
	ids := make([]pgtype.UUID, 0, end-start)
	for _, key := range visible[start:end] {
		ids = append(ids, key.ID)
	}
	rows, err := s.db.Queries().ListActionRequestsByID(ctx, ids)
	if err != nil {
		return Page{}, fmt.Errorf("read the listed action requests: %w", err)
	}
	for _, row := range rows {
		page.Requests = append(page.Requests, requestOf(row.ActionRequest, row.Lapsed))
	}
	return page, s.loadApprovals(ctx, by, page.Requests)
}

func firstAfter(keys []dbsqlc.ListActionRequestKeysRow, cursor httpapi.TimeCursor) int {
	at := slices.IndexFunc(keys, func(key dbsqlc.ListActionRequestKeysRow) bool {
		order := key.CreatedAt.Time.Compare(cursor.Time)
		return order < 0 || order == 0 && bytes.Compare(key.ID.Bytes[:], cursor.ID.Bytes[:]) < 0
	})
	if at < 0 {
		return len(keys)
	}
	return at
}

func (s *Service) visible(ctx context.Context, by auth.Principal, keys []dbsqlc.ListActionRequestKeysRow) ([]dbsqlc.ListActionRequestKeysRow, error) {
	access, ok := datasource.AccessFrom(ctx)
	if !ok {
		return nil, datasource.ErrNoAccess
	}
	ownOrAdmin := func(key dbsqlc.ListActionRequestKeysRow) bool {
		return requestedBy(by, key) || by.Role.AtLeast(auth.RoleAdmin)
	}
	var runs []pgtype.UUID
	keys = slices.DeleteFunc(keys, func(key dbsqlc.ListActionRequestKeysRow) bool {
		if !access.Reads(datasource.Audience(key.Audience)) || !access.Reads(datasource.Audience(key.SourceAudience)) {
			return true
		}
		if ownOrAdmin(key) {
			return false
		}
		if key.RunID.Valid {
			runs = append(runs, key.RunID)
		}
		return !by.Role.AtLeast(auth.RoleEditor)
	})
	if len(runs) == 0 {
		return keys, nil
	}
	readable, err := s.runs.MayReadRuns(ctx, by, runs)
	if err != nil {
		return nil, err
	}
	return slices.DeleteFunc(keys, func(key dbsqlc.ListActionRequestKeysRow) bool {
		return !ownOrAdmin(key) && key.RunID.Valid && !readable[key.RunID]
	}), nil
}

func requestedBy(by auth.Principal, row dbsqlc.ListActionRequestKeysRow) bool {
	return string(by.Kind) == row.RequestedByKind && by.ID == row.RequestedByID.String()
}

func (r Request) AllowedTo(by auth.Principal) []Move {
	allowed := Machine.Allowed(r.State, r.heldBy(by))
	if r.approvalSpent {
		return slices.DeleteFunc(allowed, func(m Move) bool { return m == MoveApprove })
	}
	return allowed
}

func (r Request) heldBy(by auth.Principal) func(lifecycle.Who) bool {
	return func(who lifecycle.Who) bool {
		switch who {
		case lifecycle.Requester:
			return by.Kind == auth.KindUser && r.RequestedBy.Kind == by.Kind && r.RequestedBy.ID == by.ID
		case lifecycle.Editor, lifecycle.Admin:
			return by.Kind == auth.KindUser && by.Role.AtLeast(auth.RoleEditor)
		}
		return false
	}
}

func (s *Service) Approve(ctx context.Context, by auth.Principal, id pgtype.UUID, digest string) (Request, error) {
	var locked inboundmcp.LockedAction
	seen, err := s.Get(ctx, by, id)
	if err != nil {
		return Request{}, err
	}
	decided, err := s.decide(ctx, by, seen, digest, MoveApprove, func(q *dbsqlc.Queries, shown *Request) (State, error) {
		if shown.approvalSpent {
			return "", ErrNotApprover
		}
		var err error
		if locked, err = s.sources.LockAction(ctx, q, shown.Action); err != nil {
			return "", err
		}
		if _, err := q.ApproveActionRequest(ctx, dbsqlc.ApproveActionRequestParams{ActionRequestID: id, UserID: by.UserID(), UserName: activity.By(ctx, by).Name}); err != nil {
			return "", err
		}
		counted := []Request{*shown}
		if err := withApprovals(ctx, q, by, counted); err != nil {
			return "", err
		}
		*shown = counted[0]
		if shown.approved() {
			return StateRunning, nil
		}
		return StateWaiting, nil
	})
	if err != nil || decided.State == StateWaiting {
		return decided, err
	}
	return s.finish(context.WithoutCancel(ctx), by, decided, s.sources.RunAction(ctx, locked))
}

func (s *Service) Reject(ctx context.Context, by auth.Principal, id pgtype.UUID, digest string) (Request, error) {
	seen, err := s.read(ctx, by, id)
	if err != nil {
		return Request{}, err
	}
	return s.decide(ctx, by, seen, digest, MoveReject, func(*dbsqlc.Queries, *Request) (State, error) { return StateRejected, nil })
}

func (s *Service) decide(ctx context.Context, by auth.Principal, seen Request, digest string, move Move, apply func(*dbsqlc.Queries, *Request) (State, error)) (Request, error) {
	id := seen.ID
	var decided Request
	err := s.db.InTx(ctx, func(q *dbsqlc.Queries) error {
		current, err := q.LockActionRequest(ctx, id)
		if err != nil {
			return err
		}
		shown := requestOf(current.ActionRequest, current.Lapsed)
		shown.Rules, shown.approvalSpent = seen.Rules, seen.approvalSpent
		can := shown.heldBy(by)
		if !slices.Contains(Machine.Allowed(StateWaiting, can), move) {
			return ErrForbidden
		}
		if _, ok := Machine.Find(shown.State, move); !ok {
			return Machine.Refuse(shown.State, move, can)
		}
		if digest != shown.Digest || digest != shown.Action.Digest() {
			return ErrChanged
		}
		to, err := apply(q, &shown)
		if err != nil {
			return err
		}
		if to == StateWaiting {
			decided = shown
			return record(ctx, q, activity.By(ctx, by), activity.TypeActionRequestApprovalAdded, current.ActionRequest)
		}
		row, err := q.DecideActionRequest(ctx, dbsqlc.DecideActionRequestParams{ID: id, State: string(to), DecidedByID: by.UserID(), DecidedByName: activity.By(ctx, by).Name})
		if err != nil {
			return err
		}
		decided = requestOf(row, false)
		decided.Approvals = shown.Approvals
		return recordState(ctx, q, activity.By(ctx, by), row)
	})
	return decided, err
}

func (s *Service) finish(ctx context.Context, by auth.Principal, approved Request, result inboundmcp.ActionResult) (Request, error) {
	state := StateSucceeded
	switch {
	case result.Unanswered:
		state = StateUnknown
	case result.Failure != "":
		state = StateFailed
	}
	var finished Request
	err := s.db.InTx(ctx, func(q *dbsqlc.Queries) error {
		row, err := q.FinishActionRequest(ctx, dbsqlc.FinishActionRequestParams{ID: approved.ID, State: string(state), Failure: optional(result.Failure), Result: optional(result.Text), ResultCut: result.Cut})
		if err != nil {
			return err
		}
		finished = requestOf(row, false)
		finished.Approvals = approved.Approvals
		return recordState(ctx, q, activity.By(ctx, by), row)
	})
	if err != nil {
		s.logger.ErrorContext(ctx, "result of an approved action not stored", logattrs.Failure("action_result_not_stored", err, slog.String("action_request_id", approved.ID.String()))...)
		return Request{}, fmt.Errorf("store the result of an action: %w", err)
	}
	if state == StateSucceeded {
		s.checkAlerts(ctx, finished)
	}
	return finished, nil
}

func (s *Service) checkAlerts(ctx context.Context, done Request) {
	if err := alerts.CheckAfterAction(ctx, s.db.Queries(), done.RunID); err != nil {
		s.logger.ErrorContext(ctx, "alerts are not checked after an approved action", logattrs.Failure("action_check_not_planned", err, slog.String("action_request_id", done.ID.String()))...)
	}
}

func (s *Service) Sweep(ctx context.Context) error {
	return s.db.InTx(ctx, func(q *dbsqlc.Queries) error {
		expired, err := q.ExpireActionRequests(ctx)
		if err != nil {
			return fmt.Errorf("expire action requests: %w", err)
		}
		abandoned, err := q.AbandonActionRequests(ctx, dbsqlc.AbandonActionRequestsParams{Failure: failureStopped, RunningSeconds: httpapi.Int32(int(abandonedAfter / time.Second))})
		if err != nil {
			return fmt.Errorf("abandon action requests: %w", err)
		}
		for _, row := range slices.Concat(expired, abandoned) {
			if err := recordState(ctx, q, requesterOf(row), row); err != nil {
				return err
			}
		}
		return nil
	})
}

func (s *Service) Prune(ctx context.Context) error { return s.prune(ctx, pruneBatch) }

func (s *Service) prune(ctx context.Context, batch int32) error {
	for {
		deleted, err := s.db.Queries().PruneActionRequests(ctx, dbsqlc.PruneActionRequestsParams{KeptSeconds: httpapi.Int32(int(keptFor / time.Second)), Batch: batch})
		if err != nil {
			return fmt.Errorf("prune action requests: %w", err)
		}
		if deleted < int64(batch) {
			return nil
		}
	}
}

type eventData struct {
	Source  string `json:"source"`
	Tool    string `json:"tool"`
	Failure string `json:"failure,omitempty"`
}

func recordState(ctx context.Context, q *dbsqlc.Queries, by actor.Actor, row dbsqlc.ActionRequest) error {
	return record(ctx, q, by, Machine.Arrive[State(row.State)], row)
}

func record(ctx context.Context, q *dbsqlc.Queries, by actor.Actor, event string, row dbsqlc.ActionRequest) error {
	_, err := activity.Append(ctx, q, activity.Entry{
		Type: event, TargetID: row.ID, Actor: by,
		Data:      eventData{Source: row.SourceUid, Tool: row.Tool, Failure: row.Failure.String},
		AuditOnly: map[string]any{"arguments": actionOf(row).LoggedArguments(), "digest": row.Digest},
	}, nil)
	return err
}

func requesterOf(row dbsqlc.ActionRequest) actor.Actor {
	return actor.FromColumns(actor.Columns{Kind: row.RequestedByKind, ID: row.RequestedByID, Name: row.RequestedByName, Origin: row.Origin, Client: row.OriginClient, RunID: row.RunID})
}

func actionOf(row dbsqlc.ActionRequest) inboundmcp.Action {
	return inboundmcp.Action{
		SourceID: row.SourceID, SourceUID: row.SourceUid, SourceName: row.SourceName, SourceURL: row.SourceUrl, Audience: datasource.Audience(row.SourceAudience),
		Tool: row.Tool, ToolHash: row.ToolHash, Destructive: row.Destructive, Arguments: row.Arguments,
	}
}

func requestOf(row dbsqlc.ActionRequest, lapsed bool) Request {
	r := Request{
		ID: row.ID, Action: actionOf(row), Digest: row.Digest, Reason: row.Reason, RequestedBy: requesterOf(row), RunID: row.RunID, State: State(row.State),
		CreatedAt: row.CreatedAt.Time.UTC(), ExpiresAt: row.ExpiresAt.Time.UTC(), DecidedAt: optionalTime(row.DecidedAt), FinishedAt: optionalTime(row.FinishedAt),
		Failure: row.Failure.String, Result: row.Result.String, ResultCut: row.ResultCut,
	}
	if lapsed {
		r.State = StateExpired
	}
	if row.DecidedByID.Valid {
		r.DecidedBy = &auth.Principal{Kind: auth.KindUser, ID: row.DecidedByID.String(), Name: row.DecidedByName.String}
	}
	return r
}

func optional(s string) pgtype.Text { return pgtype.Text{String: s, Valid: s != ""} }

func optionalTime(t pgtype.Timestamptz) *time.Time {
	if !t.Valid {
		return nil
	}
	at := t.Time.UTC()
	return &at
}
