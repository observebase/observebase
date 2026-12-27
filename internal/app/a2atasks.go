package app

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"time"

	"github.com/jackc/pgx/v5/pgtype"

	"github.com/observebase/observebase/internal/a2a"
	"github.com/observebase/observebase/internal/a2a/inbound"
	a2aserve "github.com/observebase/observebase/internal/a2a/serve"
	"github.com/observebase/observebase/internal/answers"
	"github.com/observebase/observebase/internal/audit"
	"github.com/observebase/observebase/internal/auth"
	"github.com/observebase/observebase/internal/db"
	"github.com/observebase/observebase/internal/events"
	"github.com/observebase/observebase/internal/links"
	"github.com/observebase/observebase/internal/logattrs"
	"github.com/observebase/observebase/internal/mcpauth"
	"github.com/observebase/observebase/internal/revisions"
	"github.com/observebase/observebase/internal/sealed"
	"github.com/observebase/observebase/internal/server"
	"github.com/observebase/observebase/internal/workspace"
)

type a2aRuns struct {
	runs     *revisions.Service
	findings *answers.Service
	base     links.Base
	broker   *events.Broker
	key      sealed.Sealer
	logger   *slog.Logger
}

var _ inbound.Runs = a2aRuns{}

func (a a2aRuns) Start(ctx context.Context, s inbound.Start) (inbound.Run, error) {
	by, ok := auth.FromContext(ctx)
	if !ok {
		return inbound.Run{}, a2a.ErrUnauthenticated
	}
	kind := "ask"
	if s.Skill == inbound.SkillInvestigate {
		kind = "investigate"
	}
	req := revisions.StartRequest{Prompt: &s.Prompt, Kind: &kind}
	if s.Skill == inbound.SkillBuild {
		build := true
		req.BuildNew = &build
	}
	if s.DashboardID != "" {
		req.DashboardID = &s.DashboardID
	}
	if s.ObservationID != "" {
		req.ObservationID = &s.ObservationID
	}
	if s.ThreadID != "" {
		req.ThreadID = &s.ThreadID
	} else {
		fresh := true
		req.NewChat = &fresh
	}
	started, err := a.runs.Start(revisions.WithA2ATask(ctx), by, req)
	if err != nil {
		return inbound.Run{}, startRefusal(err)
	}
	run, err := a.runOf(ctx, by, started.Run, false)
	if err != nil || started.Replayed {
		return run, err
	}
	a.record(ctx, "a2a.task_start", run, map[string]any{"skill": s.Skill, "context_id": run.ThreadID})
	if s.Push != nil {
		push := *s.Push
		push.TaskID = run.ID
		if err := a.SetPush(ctx, push); err != nil {
			if _, cancelErr := a.Cancel(ctx, run.ID); cancelErr != nil {
				a.logger.WarnContext(ctx, "cancel an A2A task whose push config was not kept", append(logattrs.Failure("a2a_push_unset", cancelErr), slog.String("run_id", run.ID))...)
			}
			return inbound.Run{}, fmt.Errorf("keep the push config of an A2A task: %w", err)
		}
	}
	return run, nil
}

func (a a2aRuns) record(ctx context.Context, action audit.Action, run inbound.Run, data map[string]any) {
	err := audit.RecordNow(ctx, audit.Event{Action: action, Target: audit.Target{Kind: "run", ID: run.ID}, Data: data})
	if err != nil && !errors.Is(err, audit.ErrNotInstalled) {
		a.logger.WarnContext(ctx, "record an A2A task", append(logattrs.Failure("audit_record_failed", err), slog.String("run_id", run.ID))...)
	}
}

func startRefusal(err error) error {
	reply := revisions.StartReplyFor(err)
	switch {
	case reply.Status == http.StatusForbidden:
		return a2aserve.Forbidden(reply.Message)
	case reply.Status == http.StatusTooManyRequests, reply.Status == http.StatusServiceUnavailable:
		return a2aserve.Unavailable(reply.Message)
	case reply.Status < http.StatusInternalServerError:
		return a2aserve.Invalid(reply.Message)
	}
	return err
}

func (a a2aRuns) Get(ctx context.Context, id string, results bool) (inbound.Run, error) {
	by, row, err := a.task(ctx, id)
	if err != nil {
		return inbound.Run{}, err
	}
	return a.runOf(ctx, by, row, results)
}

func (a a2aRuns) task(ctx context.Context, id string) (auth.Principal, revisions.Run, error) {
	by, ok := auth.FromContext(ctx)
	if !ok {
		return by, revisions.Run{}, a2a.ErrUnauthenticated
	}
	runID, err := db.ParseUUID(id)
	if err != nil {
		return by, revisions.Run{}, a2a.ErrTaskNotFound
	}
	row, err := a.runs.GetA2ATask(ctx, by, runID)
	if errors.Is(err, revisions.ErrNotA2ATask) {
		return by, revisions.Run{}, a2a.ErrTaskNotFound
	}
	return by, row, err
}

func (a a2aRuns) List(ctx context.Context, q inbound.Query) (inbound.Page, error) {
	by, ok := auth.FromContext(ctx)
	if !ok {
		return inbound.Page{}, a2a.ErrUnauthenticated
	}
	query := revisions.A2AQuery{States: q.States, After: q.After, Limit: q.Limit, Cursor: q.Cursor}
	if q.ThreadID != "" {
		thread, err := db.ParseUUID(q.ThreadID)
		if err != nil {
			return inbound.Page{}, nil
		}
		query.ThreadID = thread
	}
	page, err := a.runs.ListA2ATasks(ctx, by, query)
	if err != nil {
		return inbound.Page{}, startRefusal(err)
	}
	out := inbound.Page{Runs: make([]inbound.Run, 0, len(page.Runs)), Total: page.Total, Next: page.Next}
	for _, row := range page.Runs {
		run, err := a.runOf(ctx, by, row, q.Results)
		if err != nil {
			return inbound.Page{}, err
		}
		out.Runs = append(out.Runs, run)
	}
	return out, nil
}

func (a a2aRuns) Cancel(ctx context.Context, id string) (inbound.Run, error) {
	by, row, err := a.task(ctx, id)
	if err != nil {
		return inbound.Run{}, err
	}
	canceled, err := a.runs.Cancel(ctx, row.ID, by)
	if errors.Is(err, revisions.ErrRequestFinished) {
		return inbound.Run{}, a2a.ErrNotCancelable
	}
	if err != nil {
		return inbound.Run{}, err
	}
	run, err := a.runOf(ctx, by, canceled, false)
	if err == nil {
		a.record(ctx, "a2a.task_cancel", run, map[string]any{"context_id": run.ThreadID})
	}
	return run, err
}

func (a a2aRuns) Reply(ctx context.Context, id, text string) (inbound.Run, error) {
	by, row, err := a.task(ctx, id)
	if err != nil {
		return inbound.Run{}, err
	}
	resumed, err := a.runs.AnswerInWords(ctx, row.ID, by, text)
	if err != nil {
		if reply, ok := revisions.ReplyFor(err); ok {
			return inbound.Run{}, a2aserve.Invalid(reply.Message)
		}
		return inbound.Run{}, err
	}
	return a.runOf(ctx, by, resumed, false)
}

func (a a2aRuns) Changes(ctx context.Context) (<-chan struct{}, func(), error) {
	if a.broker == nil {
		return nil, func() {}, nil
	}
	follower, err := a.broker.Follow(ctx)
	if err != nil {
		return nil, func() {}, nil
	}
	return follower.Wakes(), follower.Close, nil
}

func (a a2aRuns) runOf(ctx context.Context, by auth.Principal, row revisions.Run, results bool) (inbound.Run, error) {
	run := inbound.Run{ID: row.ID.String(), ThreadID: row.ThreadID.String(), State: row.State, At: latest(row)}
	if !row.ThreadID.Valid {
		run.ThreadID = row.ID.String()
	}
	if row.Error.Valid {
		run.Error = row.Error.String
	}
	if row.State == inbound.RunWaiting {
		var err error
		if run.Question, err = a.runs.OpenQuestionText(ctx, row.ID); err != nil {
			return inbound.Run{}, err
		}
	}
	if !results {
		return run, nil
	}
	base := a.base.For(ctx)
	run.Links = []inbound.Link{{Name: "chat", URL: links.Chat(base, row.ID.String())}}
	if row.CommittedDashboardID.Valid {
		run.Links = append(run.Links, inbound.Link{Name: "dashboard", URL: links.Dashboard(base, row.CommittedDashboardID.String(), "")})
	}
	f, found, err := a.findings.ForRequest(ctx, by, row.ID)
	if err != nil || !found {
		return run, err
	}
	url := ""
	if f.Saved() {
		url = links.Observation(base, f.ObservationID)
		run.Links = append(run.Links, inbound.Link{Name: "observation", URL: url})
	}
	raw, err := json.Marshal(answers.JSONOf(f, url))
	if err != nil {
		return inbound.Run{}, err
	}
	run.Answer = &inbound.Answer{Title: f.Title, Markdown: f.Markdown, JSON: raw}
	return run, nil
}

func latest(row revisions.Run) time.Time {
	for _, t := range []pgtype.Timestamptz{row.FinishedAt, row.StartedAt, row.CreatedAt} {
		if t.Valid {
			return t.Time
		}
	}
	return time.Time{}
}

type a2aCallers struct {
	keys  *auth.Service
	oauth *mcpauth.Server
}

var _ inbound.Callers = a2aCallers{}

func (c a2aCallers) Authenticate(ctx context.Context, header string) (inbound.Caller, bool, error) {
	if p, ok, err := c.keys.BearerPrincipal(ctx, header); err != nil || ok {
		return inbound.Caller{Principal: p}, ok, err
	}
	access, ok, err := c.oauth.Authenticate(ctx, header)
	if err != nil || !ok {
		return inbound.Caller{}, ok, err
	}
	return inbound.Caller{Principal: access.Principal, Workspace: &access.Workspace, OAuth: true}, true, nil
}

func (c a2aCallers) TakesTasks(ctx context.Context, serviceAccountID string) (bool, error) {
	return c.keys.TakesA2ATasks(ctx, serviceAccountID)
}

func stillTakesTasks(callers inbound.Callers) func(context.Context) (bool, error) {
	return func(ctx context.Context) (bool, error) {
		by, ok := auth.FromContext(ctx)
		if !ok || by.Kind != auth.KindServiceAccount {
			return ok, nil
		}
		return callers.TakesTasks(ctx, by.ID)
	}
}

func a2aMounts(publicURL string, module agentModule, runs inbound.Runs, callers inbound.Callers, logger *slog.Logger) []server.Mount {
	handlers := a2aserve.New(inbound.New(runs, inbound.WithStillAllowed(stillTakesTasks(callers))), logger)
	whileOn := func(next http.Handler) http.Handler { return inbound.WhileOn(next, module.enabled) }
	card := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		cfg := a2aserve.CardConfig{PublicURL: publicURL, Version: Version, Push: true}
		if named, ok := workspace.Named(r.Context()); ok {
			cfg.Workspace = named.Slug
		}
		a2aserve.CardHandler(cfg).ServeHTTP(w, r)
	})
	return []server.Mount{
		{Path: a2a.CardPath, InWorkspace: true, Handler: whileOn(card)},
		{Path: a2aserve.JSONRPCPath, InWorkspace: true, Handler: whileOn(inbound.Guard(handlers.JSONRPC, callers, logger))},
		{Path: a2aserve.RESTPath + "/*rest", InWorkspace: true, Handler: whileOn(inbound.Guard(handlers.REST, callers, logger))},
	}
}
