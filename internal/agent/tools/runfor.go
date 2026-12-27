package tools

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"

	"github.com/jackc/pgx/v5/pgtype"

	"github.com/observebase/observebase/internal/agent/route"
	"github.com/observebase/observebase/internal/auth"
	"github.com/observebase/observebase/internal/datasource"
	"github.com/observebase/observebase/internal/db"
	"github.com/observebase/observebase/internal/revisions"
	"github.com/observebase/observebase/internal/transcript"
)

const CodeAdminsOnlyDatasource = "admins_only_datasource"

var (
	ErrInvalidReason      = errors.New("reason is not one the brief knows")
	ErrInvalidFailureCode = errors.New("failure_code is not one the agent reports")
	ErrCommitNeedsSuccess = errors.New("commit applies only to a succeeded outcome")
	ErrRunEnded           = errors.New("the run has ended")
)

type BuildProgress struct {
	Saves         int `json:"saves"`
	Panels        int `json:"panels"`
	PlannedPanels int `json:"planned_panels"`
}

type BriefAnswer struct {
	Reason string         `json:"reason"`
	Build  *BuildProgress `json:"build"`
	Brief  *RunBrief      `json:"brief"`

	AgentState *AgentState  `json:"agent_state"`
	Resume     *BriefResume `json:"resume"`
}

const (
	MaxAgentStateBytes = 1 << 20
	MaxReportedSteps   = 20
)

type AgentState struct {
	Session   json.RawMessage `json:"session,omitempty"`
	Carry     json.RawMessage `json:"carry,omitempty"`
	Continued bool            `json:"continued,omitempty"`
}

type ReportedStep struct {
	Phase   string      `json:"phase"`
	Tool    string      `json:"tool"`
	Status  string      `json:"status"`
	Message string      `json:"message"`
	Budget  *StepBudget `json:"budget"`
}

type StepBudget struct {
	From       int      `json:"from"`
	To         int      `json:"to"`
	Ceiling    int      `json:"ceiling"`
	Hypotheses []string `json:"hypotheses"`
}

type AgentReport struct {
	State *AgentState
	Steps []ReportedStep
	Task  *route.Task
}

type RunFinish struct {
	Outcome     string
	FailureCode string
	Message     string
	Commit      bool
	Usage       *revisions.Usage
}

type RunFinished struct {
	State         string  `json:"state"`
	ResultKind    string  `json:"result_kind"`
	ResultVersion *int    `json:"result_version"`
	FailureCode   *string `json:"failure_code"`
	Restarted     bool    `json:"restarted"`
}

type RunSessions interface {
	Brief(ctx context.Context, req revisions.Request, reason string) (BriefAnswer, error)
	Input(ctx context.Context, req revisions.Request) *transcript.RunInput
	NoteUsage(ctx context.Context, req revisions.Request, u revisions.Usage) (stop bool, err error)
	Finish(ctx context.Context, req revisions.Request, in RunFinish) (RunFinished, error)
	Progress(ctx context.Context, req revisions.Request) (*BuildProgress, error)
	NoteAgent(ctx context.Context, req revisions.Request, in AgentReport) error
}

type RunWrites struct {
	Shared     bool
	AdminsOnly bool
	Folders    []pgtype.UUID
}

func RunAudience(w RunWrites) datasource.Audience {
	switch {
	case !w.Shared:
		return datasource.AudienceCaller
	case w.AdminsOnly:
		return datasource.AudienceAdmins
	}
	return datasource.AudienceEveryone
}

func RunAccess(req revisions.Request, w RunWrites) datasource.Access {
	return datasource.Access{By: req.RequestedBy, Audience: RunAudience(w)}
}

func Withheld(a datasource.Access) bool {
	return a.By.Role.AtLeast(auth.RoleAdmin) && a.Audience == datasource.AudienceEveryone
}

func privateInvestigation(req revisions.Request) bool {
	return req.Investigation && req.ChatID != "" && req.ObservationID == "" && !req.ThreadAsk
}

func RunFor(req revisions.Request) (Run, error) {
	run := Run{RequestID: req.ID, ClaimEpoch: req.ClaimEpoch, Prompt: req.Prompt, TimeZone: req.TimeZone, Investigation: req.Investigation, Search: req.Search, ChatID: req.ChatID, ThreadAsk: req.ThreadAsk, BuiltIn: req.Assignee == revisions.AssignBuiltin}
	run, err := withMode(run, req)
	if err != nil {
		return Run{}, err
	}
	if req.Intent == revisions.IntentAsk && req.From != nil && req.To != nil {
		run.From, run.To = *req.From, *req.To
	}
	if req.AsOf != nil {
		run.AsOf = *req.AsOf
	}
	run.Datasources, run.Services = req.DatasourceUIDs, req.Services
	run.BuildNew = req.BuildNew
	run.KindChanges = req.KindChanges()
	run.StartsThreads = req.MayStartThreads()
	run.MayAsk = req.MayAsk
	if err := run.withCustomAgent(req.CustomAgent); err != nil {
		return Run{}, err
	}
	run.PrivateInvestigation = privateInvestigation(req)
	if req.Investigation && req.ObservationID != "" {
		run.Observations = append(run.Observations, req.ObservationID)
	}
	if req.SubjectObservationID != "" {
		run.Observations = append(run.Observations, req.SubjectObservationID)
	}
	if req.DashboardID == "" {
		return run, nil
	}
	if _, err := db.ParseUUID(req.DashboardID); err != nil {
		return Run{}, fmt.Errorf("%w: run dashboard id: %w", ErrInvariant, err)
	}
	run.DashboardID = req.DashboardID
	return run, nil
}

func withMode(run Run, req revisions.Request) (Run, error) {
	switch {
	case req.Intent == revisions.IntentSuggest:
		return Run{Mode: ModeSuggest, RequestID: req.ID, PanelID: req.PanelID}, nil
	case req.Intent == revisions.IntentApply:
		run.Mode, run.Build = ModeRevise, true
	case req.Intent != revisions.IntentAsk:
		return Run{}, fmt.Errorf("%w: run intent %q", ErrInvariant, req.Intent)
	case req.Search:
		run.Mode, run.Task = ModeInvestigate, route.Search
	case req.Source == revisions.SourceObservebase:
		run.Mode, run.Build = ModeCreate, true
	default:
		run.Mode, run.PanelID = ModeInvestigate, req.PanelID
	}
	return run, nil
}

func (r *Run) withCustomAgent(agent *revisions.AgentScope) error {
	if agent == nil {
		return nil
	}
	folders, err := customAgentFolders(agent.FolderIDs)
	if err != nil {
		return err
	}
	r.CustomAgent, r.AlertID, r.Tools, r.Folders = agent.ID, agent.AlertID, agent.Tools, folders
	return nil
}

func customAgentFolders(ids []string) ([]pgtype.UUID, error) {
	out := make([]pgtype.UUID, len(ids))
	for i, raw := range ids {
		id, err := db.ParseUUID(raw)
		if err != nil {
			return nil, fmt.Errorf("%w: custom agent folder id: %w", ErrInvariant, err)
		}
		out[i] = id
	}
	return out, nil
}
