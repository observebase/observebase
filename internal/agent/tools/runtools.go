package tools

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"strings"

	"github.com/observebase/observebase/internal/auth"
	"github.com/observebase/observebase/internal/db"
)

const (
	codeOutOfScope = "out_of_scope"

	MaxCreatedIDs = 256
)

const (
	reasonClaims       = "a run token works a run and never claims one; only a claimer calls the claim tools"
	reasonComments     = "the server answers and resolves threads after a run"
	reasonRuns         = "a run never starts, retries, re-runs, continues or cancels a run, because the new run would escape the cost and call limits of this one"
	reasonConclude     = "concluding is the requester's control over a running investigation, and a run ends itself by saving its finding"
	reasonAnswer       = "a question waits for the user who started the run, and an agent that answered it would decide for them"
	reasonOpenChat     = "a chat is opened by the user it belongs to or the client acting for them, and a run opening one would start a conversation its requester never asked for"
	reasonChatScope    = "a chat's scope is its owner's choice for the turns to come, and a run that set it would widen what later runs read"
	reasonChatState    = "a chat's pin, archive, read and mute are its reader's own choice, and a run that set them would reorder or hide chats for the user it works for"
	reasonVersions     = "only the finished build becomes a version, one per request"
	reasonDraft        = "a run's cost is computed once by runsession, and draft_query makes model calls outside it"
	reasonApply        = "it posts in a thread and starts a run"
	reasonProposals    = "merging writes a dashboard version outside the build"
	reasonRunAnswer    = "a later turn of a chat could publish an earlier private ask's answer, so only the requester saves an answer"
	reasonApp          = "it draws a chart in an MCP Apps host, which a run does not have"
	reasonContext      = "what an MCP source returns is outside text a build must not act on, so only an investigation or a chat question reads it"
	reasonHealth       = "it checks every dashboard of the workspace, far outside what one run is about"
	reasonDraftAgent   = "a draft agent is a proposal for a user to save, and drafting makes model calls outside runsession, which would escape the cost and call limits of this run"
	reasonDrafts       = "only the server's own agent takes query drafts, over its claim connection"
	reasonModelLists   = "only the server's own agent lists a provider's models, over its claim connection"
	reasonModels       = "a run's model and effort are its requester's choice, and nothing in a run can change them"
	reasonCustomAgents = "custom agents are set up and run by users or by a client acting for them; an agent in a run never creates, changes or runs another agent, which would escape the limits of this run"
	reasonAgentList    = "the list of every agent with its owner, last run and spend is for users and the clients acting for them; a run works inside the scope its requester gave it"
	reasonAgentWait    = "how long runs wait for an outside agent is set by the user who connected it or an Admin; a run that set it would change how other users' runs are kept or failed"
	reasonChange       = "the agent that writes a code change checks it, and it works outside this server"
	reasonServices     = "who owns a service and where its links lead is decided by a user, or a client acting for them, and everyone in the workspace reads it"
	reasonPublic       = "a public link shows work to users outside the team, which a user decides, or a client acting for them; an agent in a run never does"
)

var leftOutOfRuns = map[string]string{
	nameClaimRun:                reasonClaims,
	nameReportRun:               reasonClaims,
	nameFinishRun:               reasonClaims,
	nameGetRunBrief:             reasonClaims,
	nameReleaseRun:              reasonClaims,
	nameClaimDraft:              reasonDrafts,
	nameFinishDraft:             reasonDrafts,
	nameClaimModelList:          reasonModelLists,
	nameFinishModelList:         reasonModelLists,
	nameOpenThread:              reasonComments,
	namePostMessage:             reasonComments,
	nameEditComment:             reasonComments,
	nameResolveThread:           reasonComments,
	nameReopenThread:            reasonComments,
	nameApplySuggestedChange:    reasonApply,
	nameStartRun:                reasonRuns,
	nameRetryRun:                reasonRuns,
	nameCancelRun:               reasonRuns,
	nameContinueRun:             reasonRuns,
	nameRerunRun:                reasonRuns,
	nameConcludeRun:             reasonConclude,
	nameAnswerQuestion:          reasonAnswer,
	nameSetChatScope:            reasonChatScope,
	nameOpenChat:                reasonOpenChat,
	nameSetChatState:            reasonChatState,
	nameDraftQuery:              reasonDraft,
	nameDraftAgent:              reasonDraftAgent,
	nameRestoreDashboardVersion: reasonVersions,
	nameMergeProposal:           reasonProposals,
	nameMakeDashboard:           reasonVersions,
	nameDuplicateDashboard:      reasonVersions,
	nameSaveRunAnswer:           reasonRunAnswer,
	nameRunDashboardHealth:      reasonHealth,
	nameShowPanel:               reasonApp,
	nameCreatePublicLink:        reasonPublic,
	nameCheckChange:             reasonChange,
	nameSaveService:             reasonServices,
	nameListPublicLinks:         reasonPublic,
	nameListModels:              reasonModels,
	nameListAgents:              reasonAgentList,
	nameSetAgentRunWait:         reasonAgentWait,
	nameListCustomAgents:        reasonCustomAgents,
	nameGetCustomAgent:          reasonCustomAgents,
	nameCreateCustomAgent:       reasonCustomAgents,
	nameUpdateCustomAgent:       reasonCustomAgents,
	nameMergeAgentDraft:         reasonCustomAgents,
	namePauseCustomAgent:        reasonCustomAgents,
	nameResumeCustomAgent:       reasonCustomAgents,
	nameRunCustomAgent:          reasonCustomAgents,
	nameListAgentTriggers:       reasonCustomAgents,
	nameCreateAgentTrigger:      reasonCustomAgents,
	nameUpdateAgentTrigger:      reasonCustomAgents,
	nameBacktestAgentTrigger:    reasonCustomAgents,
	nameListAgentWakes:          reasonCustomAgents,
	nameListAgentVersions:       reasonCustomAgents,
}

var contextReads = map[string]string{
	nameListMCPSources:   reasonContext,
	nameCallMCPTool:      reasonContext,
	nameFindMCPTools:     reasonContext,
	nameProposeAction:    reasonContext,
	nameGetActionRequest: reasonContext,
}

var creatingWrites = map[string]bool{
	nameCreateObservation: true,
	nameAddBlock:          true,
	nameCreateFolder:      true,
	nameSaveSearch:        true,
	nameCreateAnnotation:  true,
	nameSuggestKnowledge:  true,
}

type TargetKind int

const (
	TargetNew TargetKind = iota
	TargetDashboard
	TargetObservation
	TargetOwned
	TargetPageBlock
	TargetRun
	TargetUser
	TargetEveryDashboard
	TargetMessage
)

type Target struct {
	Kind  TargetKind
	ID    string
	Field string
}

type WriteScope struct {
	Created   []string
	Committed string
	Editable  string
}

type writeScopeKey struct{}

func WithWriteScope(ctx context.Context, scope WriteScope) context.Context {
	return context.WithValue(ctx, writeScopeKey{}, scope)
}

func WriteScopeFrom(ctx context.Context) WriteScope {
	scope, _ := ctx.Value(writeScopeKey{}).(WriteScope)
	return scope
}

func normalizeID(id string) string {
	return strings.ToLower(strings.TrimSpace(id))
}

func sameID(a, b string) bool {
	return a != "" && normalizeID(a) == normalizeID(b)
}

func (run Run) Chat() bool {
	return run.ChatID != "" && !run.ThreadAsk && !run.Investigation
}

func (run Run) privateAsk() bool {
	if run.Mode != ModeInvestigate || run.ChatID == "" || run.ThreadAsk {
		return false
	}
	if run.Investigation {
		return run.PrivateInvestigation
	}
	return run.DashboardID != "" || len(run.Observations) > 0
}

func (run Run) subjectIs(id string) bool {
	return sameID(run.DashboardID, id) || slices.ContainsFunc(run.Observations, func(o string) bool { return sameID(o, id) })
}

func (scope WriteScope) created(id string) bool {
	return slices.ContainsFunc(scope.Created, func(c string) bool { return sameID(c, id) })
}

func fieldTarget(kind TargetKind, field string) func(json.RawMessage) []Target {
	return func(input json.RawMessage) []Target {
		return []Target{{Kind: kind, ID: stringField(input, field), Field: field}}
	}
}

func stringField(input json.RawMessage, field string) string {
	var fields map[string]json.RawMessage
	if json.Unmarshal(input, &fields) != nil {
		return ""
	}
	var id string
	if json.Unmarshal(fields[field], &id) != nil {
		return ""
	}
	return normalizeID(id)
}

func newObject(json.RawMessage) []Target { return []Target{{Kind: TargetNew}} }

func userState(json.RawMessage) []Target { return []Target{{Kind: TargetUser}} }

func reactedMessage(input json.RawMessage) []Target {
	return []Target{{Kind: TargetMessage, ID: stringField(input, "message_id")}}
}

func annotationTarget(input json.RawMessage) []Target {
	if id := stringField(input, "dashboard_id"); id != "" {
		return []Target{{Kind: TargetDashboard, ID: id}}
	}
	return []Target{{Kind: TargetEveryDashboard}}
}

func pinObservationTarget(input json.RawMessage) []Target {
	return append(fieldTarget(TargetObservation, "observation_id")(input), fieldTarget(TargetDashboard, "dashboard_id")(input)...)
}

var writeTargets = map[string]func(json.RawMessage) []Target{
	nameCreateObservation:    newObject,
	nameAddBlock:             fieldTarget(TargetObservation, "observation_id"),
	nameUpdateBlock:          fieldTarget(TargetPageBlock, "block_id"),
	nameSuggestBlockChange:   fieldTarget(TargetObservation, "observation_id"),
	nameArrangeBlocks:        fieldTarget(TargetObservation, "observation_id"),
	nameKeepBlock:            fieldTarget(TargetOwned, "block_id"),
	nameDiscardBlock:         fieldTarget(TargetOwned, "block_id"),
	nameResolveObservation:   fieldTarget(TargetObservation, "observation_id"),
	nameReopenObservation:    fieldTarget(TargetObservation, "observation_id"),
	nameUpdateObservation:    fieldTarget(TargetObservation, "observation_id"),
	nameMoveObservation:      fieldTarget(TargetObservation, "observation_id"),
	namePublishRCA:           fieldTarget(TargetObservation, "observation_id"),
	namePinObservation:       pinObservationTarget,
	nameMoveDashboard:        fieldTarget(TargetDashboard, "dashboard_id"),
	nameCreateAnnotation:     annotationTarget,
	nameUpdateAnnotation:     fieldTarget(TargetOwned, "id"),
	namePinDashboard:         userState,
	nameUnpinDashboard:       userState,
	nameSetHomeDashboard:     userState,
	nameClearHomeDashboard:   userState,
	nameCreateFolder:         newObject,
	nameRenameFolder:         fieldTarget(TargetOwned, "folder_id"),
	nameSaveSearch:           newObject,
	nameSuggestKnowledge:     newObject,
	nameUpdateSavedSearch:    fieldTarget(TargetOwned, "id"),
	nameDiscardProposal:      fieldTarget(TargetOwned, "proposal_id"),
	nameSetInboxItemDone:     userState,
	nameRequestCommentAccess: userState,
	nameRenameRun:            fieldTarget(TargetRun, "id"),
	namePinRun:               fieldTarget(TargetRun, "id"),
	nameUnpinRun:             fieldTarget(TargetRun, "id"),
	nameArchiveRun:           fieldTarget(TargetRun, "id"),
	nameUnarchiveRun:         fieldTarget(TargetRun, "id"),
	nameReact:                reactedMessage,
	nameUnreact:              reactedMessage,
	nameProposeAction:        newObject,
	nameStartThreads:         newObject,
}

var userStateWrites = map[string]bool{
	namePinDashboard:         true,
	nameUnpinDashboard:       true,
	nameSetHomeDashboard:     true,
	nameClearHomeDashboard:   true,
	nameSetInboxItemDone:     true,
	nameRequestCommentAccess: true,
	nameRenameRun:            true,
	namePinRun:               true,
	nameUnpinRun:             true,
	nameArchiveRun:           true,
	nameUnarchiveRun:         true,
}

var webActions = map[string]string{
	nameCreateObservation:    "New observation",
	nameAddBlock:             "Add a block on the observation page",
	nameUpdateBlock:          "editing the block on the observation page",
	nameSuggestBlockChange:   "editing the block on the observation page",
	nameArrangeBlocks:        "dragging blocks on the observation page",
	nameKeepBlock:            "Keep on the block",
	nameDiscardBlock:         "Discard on the block",
	nameResolveObservation:   "Resolve on the observation page",
	nameReopenObservation:    "Reopen on the observation page",
	nameUpdateObservation:    "editing the observation's title or range",
	nameMoveObservation:      "Move on the observation page",
	namePublishRCA:           "Publish RCA on the observation page",
	namePinObservation:       "Pin on the observation page",
	nameMoveDashboard:        "Move on the dashboard's menu",
	nameCreateAnnotation:     "adding an annotation on the dashboard",
	nameUpdateAnnotation:     "editing the annotation on the dashboard",
	namePinDashboard:         "the pin on the dashboard",
	nameUnpinDashboard:       "the pin on the dashboard",
	nameSetHomeDashboard:     "Set as home on the dashboard's menu",
	nameClearHomeDashboard:   "Clear home in the settings",
	nameCreateFolder:         "New folder",
	nameRenameFolder:         "Rename on the folder's menu",
	nameSaveSearch:           "Save search on the search page",
	nameUpdateSavedSearch:    "editing the saved search",
	nameSuggestKnowledge:     "New entry on the Knowledge Base page",
	nameDiscardProposal:      "Discard on the proposal",
	nameSetInboxItemDone:     "Done in the inbox",
	nameRequestCommentAccess: "Request access on the page",
	nameRenameRun:            "Rename on the chat",
	namePinRun:               "Pin on the chat",
	nameUnpinRun:             "Unpin on the chat",
	nameArchiveRun:           "Archive on the chat",
}

func scopeRefusal(tool, reason string) string {
	action := webActions[tool]
	if action == "" {
		return fmt.Sprintf("%s cannot run here: %s", tool, reason)
	}
	return fmt.Sprintf("%s cannot run here: %s. A user does this with %s", tool, reason, action)
}

func writeScopeViolation(tool string, run Run, scope WriteScope, targets []Target, inChat func(runID string) bool) string {
	if run.Mode == ModeSuggest {
		return scopeRefusal(tool, "a suggest run proposes one panel and changes nothing else")
	}
	user := userStateWrites[tool]
	switch {
	case creatingWrites[tool] && len(scope.Created) >= MaxCreatedIDs:
		return scopeRefusal(tool, fmt.Sprintf("this run already created %d objects, the most it may track", MaxCreatedIDs))
	case user && !run.Chat():
		return scopeRefusal(tool, "it changes the requester's own pins, inbox or run list, which only a chat run may do")
	case !user && !IsReaction(tool) && tool != nameProposeAction && tool != nameStartThreads && run.privateAsk():
		return scopeRefusal(tool, "a private ask writes nothing shared; ask in a thread on the page, or do it on the page")
	}
	for _, target := range targets {
		if reason := targetViolation(run, scope, target, inChat); reason != "" {
			return scopeRefusal(tool, reason)
		}
	}
	return ""
}

func targetViolation(run Run, scope WriteScope, target Target, inChat func(runID string) bool) string {
	if target.ID == "" && target.Field != "" {
		return fmt.Sprintf("%s %s is empty, and inside a run a write names what it changes", missingTarget+":", target.Field)
	}
	switch target.Kind {
	case TargetEveryDashboard:
		return "without dashboard_id it would land on every dashboard"
	case TargetDashboard, TargetObservation:
		return objectViolation(run, scope, target.ID)
	case TargetOwned:
		return ownedViolation(scope, target.ID)
	case TargetPageBlock:
		return pageBlockViolation(scope, target.ID)
	case TargetRun:
		return runViolation(run, target.ID, inChat)
	}
	return ""
}

const missingTarget = "it names no target"

func objectViolation(run Run, scope WriteScope, id string) string {
	if id == "" {
		return missingTarget
	}
	if run.subjectIs(id) || scope.created(id) || sameID(scope.Committed, id) {
		return ""
	}
	return "a run may change only what it is about, what it created and the dashboard it built"
}

func ownedViolation(scope WriteScope, id string) string {
	if id == "" {
		return missingTarget
	}
	if scope.created(id) {
		return ""
	}
	return "a run may change only what it created"
}

func runViolation(run Run, id string, inChat func(runID string) bool) string {
	if id == "" {
		return missingTarget
	}
	if sameID(run.RequestID, id) || (run.ChatID != "" && inChat != nil && inChat(id)) {
		return ""
	}
	return "a run may change only runs of its own chat"
}

func (r *Registry) admitted(ctx context.Context, tool Tool, run Run, inRun bool, input json.RawMessage) (Result, bool) {
	if inRun && tool.OfferedInMode(run) && !tool.OnAllowlist(run) {
		return r.notOnAllowlist(tool, run), false
	}
	if inRun && tool.OfferedInMode(run) && !tool.InTask(run) {
		return r.notInTask(tool, run), false
	}
	if res, ok := offered(tool, run, inRun); !ok {
		return res, false
	}
	return r.withinWriteScope(ctx, tool, run, inRun, input)
}

func (r *Registry) withinWriteScope(ctx context.Context, tool Tool, run Run, inRun bool, input json.RawMessage) (Result, bool) {
	name := tool.Name
	if !inRun || tool.MCPOnly || Phase(name) != PhaseWrite {
		return Result{}, true
	}
	targetsOf, declared := writeTargets[name]
	if !declared {
		res := toolError(codeOutOfScope, name+" has no declared write scope")
		res.Step = "Refused " + name + ": " + codeOutOfScope
		return res, false
	}
	targets := targetsOf(input)
	message := writeScopeViolation(name, run, r.withEditableBlock(ctx, run, targets), targets, r.runInChat(ctx, run))
	if message == "" {
		return Result{}, true
	}
	res := toolError(codeOutOfScope, message)
	res.Step = "Refused " + name + ": " + codeOutOfScope
	return res, false
}

func (r *Registry) runInChat(ctx context.Context, run Run) func(runID string) bool {
	return func(runID string) bool {
		id, err := db.ParseUUID(runID)
		if err != nil || r.deps.Runs == nil {
			return false
		}
		principal, _ := auth.FromContext(ctx)
		raw, err := r.deps.Runs.Run(ctx, id, principal, 1)
		if err != nil {
			return false
		}
		var found struct {
			ChatID *string `json:"chat_id"`
		}
		return json.Unmarshal(raw, &found) == nil && found.ChatID != nil && sameID(*found.ChatID, run.ChatID)
	}
}
