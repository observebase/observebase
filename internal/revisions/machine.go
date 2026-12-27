package revisions

import (
	"slices"

	"github.com/jackc/pgx/v5/pgtype"

	"github.com/observebase/observebase/internal/activity"
	"github.com/observebase/observebase/internal/lifecycle"
)

type State string

const (
	StateQueued        State = "queued"
	StateRunning       State = "running"
	StateCanceling     State = "canceling"
	StateInputRequired State = "input_required"
	StateSucceeded     State = "succeeded"
	StateFailed        State = "failed"
	StateCanceled      State = "canceled"
)

type ResultKind string

const (
	ResultNone           ResultKind = "none"
	ResultVersion        ResultKind = "version"
	ResultPartialVersion ResultKind = "partial_version"
	ResultProposal       ResultKind = "proposal"
	ResultSuggestion     ResultKind = "suggestion"
	ResultObservation    ResultKind = "observation"
	ResultAnswer         ResultKind = "answer"
	ResultDraft          ResultKind = "draft"
)

var ResultKinds = []ResultKind{ResultNone, ResultVersion, ResultPartialVersion, ResultProposal, ResultSuggestion, ResultObservation, ResultAnswer, ResultDraft}

func ReportedResultKind(stored string, observation pgtype.UUID) ResultKind {
	if ResultKind(stored) == ResultObservation && !observation.Valid {
		return ResultAnswer
	}
	return ResultKind(stored)
}

type Action string

const (
	ActionEnqueue    Action = "enqueue"
	ActionClaim      Action = "claim"
	ActionRelease    Action = "release"
	ActionCancel     Action = "cancel"
	ActionSucceed    Action = "succeed"
	ActionFail       Action = "fail"
	ActionSettle     Action = "settle"
	ActionExhaust    Action = "exhaust"
	ActionExpire     Action = "expire"
	ActionKeepBuild  Action = "keep_build"
	ActionSaveDraft  Action = "save_draft"
	ActionDiscard    Action = "discard_draft"
	ActionContinue   Action = "continue"
	ActionRetry      Action = "retry"
	ActionRerun      Action = "rerun"
	ActionPin        Action = "pin"
	ActionArchive    Action = "archive"
	ActionConclude   Action = "conclude"
	ActionResume     Action = "resume"
	ActionAwaitInput Action = "await_input"
	ActionAnswer     Action = "answer"
)

var allStates = []State{StateQueued, StateRunning, StateCanceling, StateInputRequired, StateSucceeded, StateFailed, StateCanceled}

var RunMachine = lifecycle.Machine[State, Action]{
	Name:     "run",
	States:   allStates,
	Terminal: []State{StateSucceeded, StateFailed, StateCanceled},
	Meaning: map[State]string{
		StateQueued:        "Waiting for a worker.",
		StateRunning:       "A worker holds its lease and runs the agent.",
		StateCanceling:     "The requester or a Superuser canceled it and its worker is stopping.",
		StateInputRequired: "The agent asked a question and waits for the answer; no worker holds a lease. An A2A agent keeps the run's task open until someone answers in the thread.",
		StateSucceeded:     "It saved its result: a version, a suggestion, or an answer written into the investigation's observation or kept on the run until its requester saves it.",
		StateFailed:        "It stopped without a result; a build it left can be kept or continued.",
		StateCanceled:      "The requester or a Superuser canceled it; a build it left can be kept or continued.",
	},
	Arrive: map[State]string{
		StateQueued:        activity.TypeRunQueued,
		StateRunning:       activity.TypeRunStarted,
		StateCanceling:     activity.TypeRunCanceling,
		StateInputRequired: activity.TypeRunInputRequested,
		StateSucceeded:     activity.TypeRunSucceeded,
		StateFailed:        activity.TypeRunFailed,
		StateCanceled:      activity.TypeRunCanceled,
	},
	Moves: []lifecycle.Move[State, Action]{
		{Action: ActionEnqueue, To: []State{StateQueued}, Who: []lifecycle.Who{lifecycle.Requester}},
		{Action: ActionClaim, From: []State{StateQueued, StateRunning}, To: []State{StateRunning}, Who: []lifecycle.Who{lifecycle.System}},
		{Action: ActionRelease, From: []State{StateRunning}, To: []State{StateQueued}, Event: activity.TypeRunReleased, Who: []lifecycle.Who{lifecycle.System}},
		{Action: ActionAwaitInput, From: []State{StateRunning}, To: []State{StateInputRequired}, Who: []lifecycle.Who{lifecycle.System}},
		{Action: ActionAnswer, From: []State{StateInputRequired}, To: []State{StateQueued}, Who: []lifecycle.Who{lifecycle.System}},
		{Action: ActionCancel, From: []State{StateQueued, StateRunning, StateCanceling, StateInputRequired}, To: []State{StateCanceling, StateCanceled, StateSucceeded}, Who: []lifecycle.Who{lifecycle.Requester, lifecycle.Superuser}},
		{Action: ActionConclude, From: []State{StateRunning, StateInputRequired, StateFailed}, Who: []lifecycle.Who{lifecycle.Requester, lifecycle.Superuser}},
		{Action: ActionSucceed, From: []State{StateRunning, StateCanceling}, To: []State{StateSucceeded}, Who: []lifecycle.Who{lifecycle.System}},
		{Action: ActionFail, From: []State{StateRunning}, To: []State{StateFailed}, Who: []lifecycle.Who{lifecycle.System}},
		{Action: ActionSettle, From: []State{StateQueued, StateCanceling}, To: []State{StateCanceled, StateSucceeded}, Who: []lifecycle.Who{lifecycle.System}},
		{Action: ActionExhaust, From: []State{StateRunning}, To: []State{StateFailed, StateSucceeded}, Who: []lifecycle.Who{lifecycle.System}},
		{Action: ActionExpire, From: []State{StateQueued, StateRunning, StateInputRequired}, To: []State{StateFailed, StateSucceeded}, Who: []lifecycle.Who{lifecycle.System}},
		{Action: ActionKeepBuild, From: []State{StateFailed, StateCanceled}, Event: activity.TypeRunKept, Who: []lifecycle.Who{lifecycle.Requester, lifecycle.Superuser}},
		{Action: ActionSaveDraft, From: []State{StateSucceeded, StateFailed, StateCanceled}, Who: []lifecycle.Who{lifecycle.Requester}},
		{Action: ActionDiscard, From: []State{StateSucceeded, StateFailed, StateCanceled}, Who: []lifecycle.Who{lifecycle.Requester}},
		{Action: ActionContinue, From: []State{StateFailed, StateCanceled}, Who: []lifecycle.Who{lifecycle.Requester, lifecycle.Superuser}},
		{Action: ActionResume, From: []State{StateFailed}, Who: []lifecycle.Who{lifecycle.Requester, lifecycle.Superuser}},
		{Action: ActionRetry, From: []State{StateSucceeded, StateFailed, StateCanceled}, Who: []lifecycle.Who{lifecycle.Starter}},
		{Action: ActionRerun, From: []State{StateSucceeded, StateFailed, StateCanceled}, Who: []lifecycle.Who{lifecycle.Requester, lifecycle.Superuser}},
		{Action: ActionPin, From: allStates, Who: []lifecycle.Who{lifecycle.Requester}},
		{Action: ActionArchive, From: allStates, Who: []lifecycle.Who{lifecycle.Requester}},
	},
}

func (s State) Terminal() bool {
	return slices.Contains(RunMachine.Terminal, s)
}

func (s State) Status() Status {
	switch s {
	case StateQueued:
		return StatusQueued
	case StateRunning, StateCanceling, StateInputRequired:
		return StatusRunning
	case StateSucceeded:
		return StatusSucceeded
	}
	return StatusFailed
}

type runFacts struct {
	state       State
	source      Source
	onDashboard bool
	requester   bool
	superuser   bool
	shared      bool
	mayStart    bool
	mayEdit     bool
	asOfBarred  bool
	buildPanels int
	buildSaved  bool
	draftHeld   bool
	stale       bool
	archived    bool
	continued   bool
	retried     bool
	concluding  bool
	outsideWait bool
	failure     FailureCode
	inChat      bool
	madeCalls   bool
	system      bool
}

func (f runFacts) retryable() bool {
	return !f.continued && !f.retried && (f.source == SourceObservebase || f.source == SourceInvestigate || (f.source == SourcePrompt && f.onDashboard))
}

func (f runFacts) concludable() bool {
	if f.source != SourceInvestigate {
		return false
	}
	if f.state == StateFailed {
		return !f.asOfBarred && !f.continued && !f.retried && slices.Contains(moreCallsFailures, f.failure)
	}
	return !f.concluding && !f.outsideWait
}

var (
	moreCallsFailures = []FailureCode{FailureCallCeiling, FailureModelCallLimit, FailureBudgetExhausted, FailureNothingNew}
	resumeFailures    = []FailureCode{FailureRateLimited, FailureProviderError, FailureCallTimeout}
	questionFailures  = []FailureCode{FailureRateLimited, FailureProviderError, FailureCallTimeout, FailureModelCallLimit, FailureBudgetExhausted, FailureRunTimeout}
)

func (f runFacts) chatQuestion(hasBuild bool) bool {
	return f.source == SourceObservebase && f.inChat && !hasBuild
}

func (f runFacts) resumeFailures() []FailureCode {
	if f.source == SourceInvestigate {
		return resumeFailures
	}
	return questionFailures
}

func (f runFacts) continuable(hasBuild bool) bool {
	if f.asOfBarred || f.continued || f.retried {
		return false
	}
	if f.source == SourceInvestigate {
		return f.state == StateFailed && slices.Contains(moreCallsFailures, f.failure)
	}
	return hasBuild
}

func (f runFacts) resumable(hasBuild bool) bool {
	if f.asOfBarred || f.continued || f.retried || !slices.Contains(f.resumeFailures(), f.failure) {
		return false
	}
	return f.source == SourceInvestigate || (f.chatQuestion(hasBuild) && f.madeCalls)
}

func (f runFacts) rerunnable() bool {
	return f.inChat && (f.source == SourceObservebase || f.source == SourceInvestigate)
}

func (f runFacts) keepsPlace(a Action) bool {
	return a == ActionKeepBuild || a == ActionContinue || a == ActionResume || (a == ActionConclude && f.state == StateFailed)
}

func (f runFacts) hidesFromRequester(a Action) bool {
	return !f.requester && !f.shared && f.keepsPlace(a)
}

func (f runFacts) takesSomeonesDraft() bool {
	return f.draftHeld && !f.requester
}

func (f runFacts) keepsBuild(hasBuild bool) bool {
	return hasBuild && f.mayEdit && !f.stale && !f.draftHeld
}

var startsAnotherRun = []Action{ActionContinue, ActionResume, ActionRetry, ActionRerun}

func (f runFacts) refuses(a Action) bool {
	if f.system && slices.Contains(startsAnotherRun, a) {
		return true
	}
	hasBuild := f.buildPanels >= 1 && !f.buildSaved
	switch a {
	case ActionCancel:
		return f.source == SourceSuggest
	case ActionConclude:
		return !f.concludable()
	case ActionPin:
		return f.archived
	case ActionKeepBuild:
		return !f.keepsBuild(hasBuild)
	case ActionSaveDraft, ActionDiscard:
		return !f.draftHeld
	case ActionContinue:
		return !f.continuable(hasBuild) || f.takesSomeonesDraft()
	case ActionResume:
		return !f.resumable(hasBuild)
	case ActionRetry:
		return f.asOfBarred || !f.retryable()
	case ActionRerun:
		return !f.rerunnable()
	}
	return false
}

const (
	ReasonNoBuild            = "no_build"
	ReasonKept               = "kept"
	ReasonContinued          = "continued"
	ReasonRetried            = "retried"
	ReasonInvestigation      = "investigation"
	ReasonLostRace           = "lost_race"
	ReasonNotAnInvestigation = "not_investigation"
	ReasonFailureCode        = "failure_code"
	ReasonNoCalls            = "no_calls"
)

func (f runFacts) kindReason(a Action) string {
	switch {
	case f.source == SourceInvestigate:
		return ""
	case a == ActionConclude, a == ActionResume && !f.chatQuestion(f.buildPanels >= 1 && !f.buildSaved):
		return ReasonNotAnInvestigation
	}
	return ""
}

func (f runFacts) reasonAgainst(a Action) string {
	if _, movable := RunMachine.Find(f.state, a); !movable {
		return ""
	}
	if reason := f.kindReason(a); reason != "" {
		return reason
	}
	switch a {
	case ActionContinue:
		return f.continueReason()
	case ActionConclude:
		if f.state != StateFailed {
			return ""
		}
		if !slices.Contains(moreCallsFailures, f.failure) {
			return ReasonFailureCode
		}
		return f.successorReason()
	case ActionResume:
		return f.resumeReason()
	case ActionRetry:
		return f.successorReason()
	}
	return ""
}

func (f runFacts) resumeReason() string {
	if !slices.Contains(f.resumeFailures(), f.failure) {
		return ReasonFailureCode
	}
	if reason := f.successorReason(); reason != "" || f.source == SourceInvestigate || f.madeCalls {
		return reason
	}
	return ReasonNoCalls
}

func (f runFacts) continueReason() string {
	investigation := f.source == SourceInvestigate
	switch {
	case investigation && !slices.Contains(moreCallsFailures, f.failure):
		return ReasonInvestigation
	case f.buildSaved:
		return ReasonKept
	}
	if reason := f.successorReason(); reason != "" {
		return reason
	}
	if !investigation && f.buildPanels < 1 {
		return ReasonNoBuild
	}
	return ""
}

func (f runFacts) successorReason() string {
	switch {
	case f.continued:
		return ReasonContinued
	case f.retried:
		return ReasonRetried
	}
	return ""
}

type refusalWire struct {
	code  string
	cause error
}

var refusalWires = map[Action]refusalWire{
	ActionCancel:   {CodeRequestFinished, ErrRequestFinished},
	ActionContinue: {CodeNotContinuable, ErrNotContinuable},
	ActionConclude: {CodeNotConcludable, ErrNotConcludable},
	ActionResume:   {CodeNotContinuable, ErrNotContinuable},
}

func refusalOf(f runFacts, a Action, reason string) *lifecycle.Refusal {
	if reason == "" {
		reason = f.reasonAgainst(a)
	}
	wire := refusalWires[a]
	return &lifecycle.Refusal{
		Machine: RunMachine.Name,
		State:   string(f.state),
		Action:  string(a),
		Allowed: actionStrings(allowedActions(f)),
		Code:    wire.code,
		Reason:  reason,
		Cause:   wire.cause,
	}
}

func allowedActions(f runFacts) []Action {
	can := func(w lifecycle.Who) bool {
		return (w == lifecycle.Requester && f.requester) || (w == lifecycle.Superuser && f.superuser) || (w == lifecycle.Starter && f.mayStart)
	}
	out := []Action{}
	for _, a := range RunMachine.Allowed(f.state, can) {
		if !f.refuses(a) && !f.hidesFromRequester(a) {
			out = append(out, a)
		}
	}
	return out
}

func actionStrings(actions []Action) []string {
	out := make([]string, len(actions))
	for i, a := range actions {
		out[i] = string(a)
	}
	return out
}
