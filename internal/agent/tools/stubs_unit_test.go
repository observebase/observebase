package tools

import (
	"context"
	"encoding/json"
	"time"

	"github.com/jackc/pgx/v5/pgtype"

	"github.com/observebase/observebase/internal/activity"
	"github.com/observebase/observebase/internal/auth"
	"github.com/observebase/observebase/internal/claims"
	"github.com/observebase/observebase/internal/httpapi"
	"github.com/observebase/observebase/internal/revisions"
	"github.com/observebase/observebase/internal/transcript"
)

type failingRuns struct{ err error }

func (f failingRuns) Run(context.Context, pgtype.UUID, auth.Principal, int) (json.RawMessage, error) {
	return nil, f.err
}

func (f failingRuns) Start(context.Context, auth.Principal, revisions.StartRequest) (json.RawMessage, error) {
	return nil, f.err
}

func (f failingRuns) Cancel(context.Context, pgtype.UUID, auth.Principal) (json.RawMessage, error) {
	return nil, f.err
}

func (f failingRuns) Retry(context.Context, pgtype.UUID, auth.Principal) (json.RawMessage, error) {
	return nil, f.err
}

func (f failingRuns) Build(context.Context, pgtype.UUID, auth.Principal) (json.RawMessage, error) {
	return nil, f.err
}

func (f failingRuns) List(context.Context, auth.Principal, revisions.ListFilter, int, string) (json.RawMessage, error) {
	return nil, f.err
}

func (f failingRuns) Update(context.Context, pgtype.UUID, auth.Principal, *string, bool, *bool) (json.RawMessage, error) {
	return nil, f.err
}

func (f failingRuns) Archive(context.Context, pgtype.UUID, auth.Principal) error { return f.err }

func (f failingRuns) Unarchive(context.Context, pgtype.UUID, auth.Principal) error { return f.err }

func (f failingRuns) Chats(context.Context, auth.Principal, revisions.ChatFilter, httpapi.PageRequest) (json.RawMessage, error) {
	return nil, f.err
}

func (f failingRuns) Chat(context.Context, auth.Principal, pgtype.UUID) (json.RawMessage, error) {
	return nil, f.err
}

func (f failingRuns) OpenChat(context.Context, auth.Principal, revisions.OpenChatInput) (json.RawMessage, bool, error) {
	return nil, false, f.err
}

func (f failingRuns) SetChatState(context.Context, auth.Principal, pgtype.UUID, revisions.ChatStateInput) (json.RawMessage, error) {
	return nil, f.err
}

func (f failingRuns) SetChatScope(context.Context, auth.Principal, pgtype.UUID, revisions.ScopeInput) (json.RawMessage, error) {
	return nil, f.err
}

func (f failingRuns) Conclude(context.Context, pgtype.UUID, auth.Principal) (revisions.Run, error) {
	return revisions.Run{}, f.err
}

func (f failingRuns) ContinueWith(context.Context, pgtype.UUID, auth.Principal, string, int) (revisions.Run, error) {
	return revisions.Run{}, f.err
}

func (f failingRuns) Rerun(context.Context, pgtype.UUID, auth.Principal, revisions.RerunParams) (revisions.Run, error) {
	return revisions.Run{}, f.err
}

type failingClaims struct{ err error }

func (f failingClaims) Claim(context.Context, claims.Claimer, time.Duration) (claims.Offer, error) {
	return claims.Offer{}, f.err
}

func (f failingClaims) ClaimedRun(ctx context.Context, _ claims.Claimer, _ string, _, _ int) (context.Context, revisions.Request, error) {
	return ctx, revisions.Request{}, f.err
}

func (f failingClaims) Report(context.Context, claims.Claimer, claims.ReportInput) (claims.ReportAnswer, error) {
	return claims.ReportAnswer{}, f.err
}

func (f failingClaims) Release(context.Context, claims.Claimer, string, int, int) (claims.ReleaseAnswer, error) {
	return claims.ReleaseAnswer{}, f.err
}

func (f failingClaims) Append(context.Context, string, int, string) error { return f.err }

func (f failingClaims) Brief(context.Context, revisions.Request, string) (BriefAnswer, error) {
	return BriefAnswer{}, f.err
}

func (f failingClaims) Input(context.Context, revisions.Request) *transcript.RunInput { return nil }

func (f failingClaims) NoteUsage(context.Context, revisions.Request, revisions.Usage) (bool, error) {
	return false, f.err
}

func (f failingClaims) Finish(context.Context, revisions.Request, RunFinish) (RunFinished, error) {
	return RunFinished{}, f.err
}

func (f failingClaims) Progress(context.Context, revisions.Request) (*BuildProgress, error) {
	return nil, f.err
}

func (f failingClaims) NoteAgent(context.Context, revisions.Request, AgentReport) error { return f.err }

type failingDrafts struct{ err error }

func (f failingDrafts) Available() bool { return true }

func (f failingDrafts) Start(context.Context, DraftRequest) (DraftSession, error) { return nil, f.err }

func (f failingDrafts) Claim(context.Context, time.Duration) (*DraftJob, error) { return nil, f.err }

func (f failingDrafts) Finish(context.Context, DraftReport) (DraftReply, error) {
	return DraftReply{}, f.err
}

func (f failingDrafts) AskQuery(context.Context, DraftInput) (Draft, error) { return Draft{}, f.err }

func (f failingDrafts) AskAgent(context.Context, AgentDraftInput) (AgentDraftResult, error) {
	return AgentDraftResult{}, f.err
}

func (f failingDrafts) Offers(context.Context) ([]ContextOffer, error) { return nil, f.err }

func (f failingDrafts) Find(context.Context, string, string, int) (ContextFound, error) {
	return ContextFound{}, f.err
}

func (f failingDrafts) Since(context.Context, transcript.Reading, activity.Position, time.Time, int) (transcript.Summary, error) {
	return transcript.Summary{}, f.err
}

func (f failingDrafts) Call(context.Context, string, string, json.RawMessage) (ContextResult, error) {
	return ContextResult{}, f.err
}

func failingDeps(err error) Deps {
	runs, claimed, drafts := failingRuns{err}, failingClaims{err}, failingDrafts{err}
	return Deps{
		Runs: runs, RunControls: runs, Claims: claimed, RunSessions: claimed, LiveText: claimed,
		Drafts: drafts, DraftQueue: drafts, DraftAsker: drafts, MCPSources: drafts, Changes: drafts,
		StartHealthRun: func(context.Context) {},
	}
}
