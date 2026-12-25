package tools

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"strconv"
	"strings"

	"github.com/jackc/pgx/v5/pgtype"

	"github.com/observebase/observebase/internal/auth"
	"github.com/observebase/observebase/internal/dashboards"
	"github.com/observebase/observebase/internal/db"
	"github.com/observebase/observebase/internal/folders"
	"github.com/observebase/observebase/internal/forbidden"
	"github.com/observebase/observebase/internal/knowledge"
	"github.com/observebase/observebase/internal/lifecycle"
	"github.com/observebase/observebase/internal/proposals"
	"github.com/observebase/observebase/pkg/spec"
)

const (
	nameListProposals   = "list_proposals"
	nameGetProposal     = "get_proposal"
	nameMergeProposal   = "merge_proposal"
	nameDiscardProposal = "discard_proposal"

	codeProposeMode     = "propose_mode"
	codeProposalChanged = "proposal_changed"

	defaultListProposals = 20
	maxMergeChoices      = 400

	proposeModeMessage = "This connection is in propose mode, so it cannot merge; ask a user who can edit to merge it."

	descListProposals   = "List the proposals on a dashboard, newest first: open ones by default, or state merged, discarded or all. A proposal is a change waiting to be merged: a save by someone who cannot edit or through a connection in propose mode ends in one, and so does a revise run of a service account, of a connection in propose mode or of a health repair, and a draft that someone who may only propose saves. Pass next_cursor as cursor for the next page."
	descGetProposal     = "Read a proposal: its summary, the proposed spec, its changes against the version it was based on (`changes` by panel, variable and setting, and `diff` field by field with the old and new values), target_version, panel_counts and panel_changes (each panel's changed fields, and for a removed one the comments that stay on older versions), the conflicts a merge would hit on the latest version, and the allowed_actions you have now. `diff` is left out, with the step saying so, when it would take the result over 128 KiB; a spec over 128 KiB returns too_large. A proposal on knowledge has kind knowledge and carries entry, base, current, changed and conflicts instead."
	descMergeProposal   = "Merge an open proposal into its dashboard as a new version; only someone who can edit may, and not a connection in propose mode. A proposal on knowledge is merged by a person, in the app or the CLI, never with this tool. Send the revision you read with get_proposal, and a choice per conflict, ours for the dashboard's current unit or theirs for the proposal's. The merge runs the queries of the panels it changes before it saves."
	descDiscardProposal = "Close an open proposal without saving its change. Its author may, and so may an Editor whose connection is not in propose mode. Pass reason (up to 500 characters) to tell the author why; it is shown on the proposal."

	propProposalID = `"proposal_id":{"type":"string","format":"uuid","description":"The proposal, from list_proposals or a save that answered proposed."}`

	schemaListProposals   = `{"type":"object","properties":{` + propDashID + `,"state":{"type":"string","enum":["open","merged","discarded","all"],"description":"Which proposals to list. Default open."},"cursor":{"type":"string","description":"next_cursor from the previous page."}},"required":["dashboard_id"],"additionalProperties":false}`
	schemaGetProposal     = `{"type":"object","properties":{` + propProposalID + `},"required":["proposal_id"],"additionalProperties":false}`
	schemaMergeProposal   = `{"type":"object","properties":{` + propProposalID + `,"revision":{"type":"integer","minimum":1,"description":"The proposal's revision from get_proposal; a newer one answers proposal_changed."},"choices":{"type":"array","maxItems":400,"items":{"type":"object","additionalProperties":false,"required":["kind","id","take"],"properties":{"kind":{"type":"string","enum":["panel","variable","setting"]},"id":{"type":"string","description":"The panel id, variable name or setting name from the conflict."},"take":{"type":"string","enum":["ours","theirs"],"description":"ours keeps the dashboard's current unit, theirs takes the proposal's."}}},"description":"One choice per conflict get_proposal listed."}},"required":["proposal_id","revision"],"additionalProperties":false}`
	schemaDiscardProposal = `{"type":"object","properties":{` + propProposalID + `,"reason":{"type":"string","maxLength":500,"description":"Why the proposal is discarded; optional, shown on the proposal."}},"required":["proposal_id"],"additionalProperties":false}`
)

var errProposalsNotConfigured = errors.New("proposals are not configured")

func init() { registerEntries((*Registry).proposalEntries) }

func (r *Registry) proposalEntries() []entry {
	return []entry{
		{Tool{Name: nameListProposals, Description: descListProposals, InputSchema: json.RawMessage(schemaListProposals), ReadOnly: true, MinRole: auth.RoleViewer}, r.listProposals},
		{Tool{Name: nameGetProposal, Description: descGetProposal, InputSchema: json.RawMessage(schemaGetProposal), ReadOnly: true, MinRole: auth.RoleViewer}, r.getProposal},
		{Tool{Name: nameMergeProposal, Description: descMergeProposal, InputSchema: json.RawMessage(schemaMergeProposal), MinRole: auth.RoleViewer}, r.mergeProposal},
		{Tool{Name: nameDiscardProposal, Description: descDiscardProposal, InputSchema: json.RawMessage(schemaDiscardProposal), MinRole: auth.RoleViewer}, r.discardProposal},
	}
}

type proposalListOut struct {
	Proposals  []proposals.SummaryJSON `json:"proposals"`
	NextCursor *string                 `json:"next_cursor"`
}

type proposalChangedOut struct {
	Code     string `json:"code"`
	Message  string `json:"message"`
	Revision int    `json:"revision"`
}

type invalidTransitionOut struct {
	Code           string   `json:"code"`
	Message        string   `json:"message"`
	State          string   `json:"state"`
	AllowedActions []string `json:"allowed_actions"`
	Reason         string   `json:"reason,omitempty"`
}

type mergeChoiceInput struct {
	Kind spec.UnitKind `json:"kind"`
	ID   string        `json:"id"`
	Take spec.Side     `json:"take"`
}

func parseProposalID(raw string) (pgtype.UUID, Result, bool) {
	id, err := db.ParseUUID(raw)
	if err != nil {
		return pgtype.UUID{}, invalid("proposal_id must be a UUID from list_proposals or a save that answered proposed"), false
	}
	return id, Result{}, true
}

func (r *Registry) listProposals(ctx context.Context, input json.RawMessage) (Result, error) {
	var in struct {
		DashboardID string `json:"dashboard_id"`
		State       string `json:"state"`
		Cursor      string `json:"cursor"`
	}
	if res, ok := decodeInput(input, &in); !ok {
		return res, nil
	}
	id, res, ok := parseDashboardID(in.DashboardID)
	if !ok {
		return res, nil
	}
	if res, ok := checkLength("cursor", in.Cursor, maxNameBytes); !ok {
		return res, nil
	}
	if r.deps.Proposals == nil {
		return Result{}, errProposalsNotConfigured
	}
	principal, _ := auth.FromContext(ctx)
	if err := r.readDashboardContent(ctx, principal, id); err != nil {
		return r.proposalFailure(ctx, err)
	}
	limit := defaultListProposals
	for {
		page, err := r.deps.Proposals.List(ctx, principal, proposals.ListQuery{DashboardID: id, State: in.State, Limit: limit, Cursor: in.Cursor})
		if err != nil {
			return r.proposalFailure(ctx, err)
		}
		items := make([]proposals.SummaryJSON, len(page.Items))
		for i, item := range page.Items {
			items[i] = proposals.NewSummaryJSON(item)
		}
		kept, cut := fit(items, listBudget)
		if cut && limit > 1 {
			limit = max(len(kept), 1)
			continue
		}
		out := proposalListOut{Proposals: items}
		if page.NextCursor != "" {
			out.NextCursor = &page.NextCursor
		}
		return success("Listed "+plural(len(items), "proposal", "proposals"), out), nil
	}
}

func (r *Registry) getProposal(ctx context.Context, input json.RawMessage) (Result, error) {
	var in struct {
		ProposalID string `json:"proposal_id"`
	}
	if res, ok := decodeInput(input, &in); !ok {
		return res, nil
	}
	id, res, ok := parseProposalID(in.ProposalID)
	if !ok {
		return res, nil
	}
	if r.deps.Proposals == nil {
		return Result{}, errProposalsNotConfigured
	}
	principal, _ := auth.FromContext(ctx)
	if onKnowledge, err := r.deps.Proposals.OnKnowledge(ctx, id); err != nil {
		return r.proposalFailure(ctx, err)
	} else if onKnowledge {
		return r.getKnowledgeProposal(ctx, principal, id)
	}
	proposal, err := r.deps.Proposals.Get(ctx, principal, id)
	if err != nil {
		return r.proposalFailure(ctx, err)
	}
	dashboardID, err := db.ParseUUID(proposal.DashboardID)
	if err != nil {
		return Result{}, fmt.Errorf("parse proposal dashboard id: %w", err)
	}
	if err := r.readDashboardContent(ctx, principal, dashboardID); err != nil {
		return r.proposalFailure(ctx, err)
	}
	out := proposals.NewProposalJSON(proposal)
	step := "Read proposal revision " + strconv.Itoa(out.Revision)
	if jsonSize(out) > MaxModelSpecBytes {
		out.Diff = []spec.Change{}
		step += "; diff left out because the result would be over the size limit, read changes instead"
	}
	if size := jsonSize(out); size > MaxModelSpecBytes {
		return toolError(codeTooLarge, fmt.Sprintf("the proposal is %d bytes, over the %d byte tool result limit", size, MaxModelSpecBytes)), nil
	}
	return success(step, out), nil
}

func (r *Registry) getKnowledgeProposal(ctx context.Context, principal auth.Principal, id pgtype.UUID) (Result, error) {
	proposal, err := r.deps.Proposals.GetKnowledge(ctx, principal, id)
	if err != nil {
		return r.proposalFailure(ctx, err)
	}
	return success("Read proposal revision "+strconv.Itoa(proposal.Revision), proposals.NewKnowledgeJSON(proposal)), nil
}

func (r *Registry) mergeProposal(ctx context.Context, input json.RawMessage) (Result, error) {
	var in struct {
		ProposalID string             `json:"proposal_id"`
		Revision   *int               `json:"revision"`
		Choices    []mergeChoiceInput `json:"choices"`
	}
	if res, ok := decodeInput(input, &in); !ok {
		return res, nil
	}
	id, res, ok := parseProposalID(in.ProposalID)
	if !ok {
		return res, nil
	}
	if in.Revision == nil {
		return invalid("revision is required: the revision from get_proposal"), nil
	}
	revision, res, ok := boundedInt(in.Revision, 0, 1, math.MaxInt32, "revision")
	if !ok {
		return res, nil
	}
	if len(in.Choices) > maxMergeChoices {
		return invalid("choices takes at most %d items", maxMergeChoices), nil
	}
	choices := make([]spec.Choice, len(in.Choices))
	for i, c := range in.Choices {
		choices[i] = spec.Choice(c)
	}
	if r.deps.Proposals == nil {
		return Result{}, errProposalsNotConfigured
	}
	principal, _ := auth.FromContext(ctx)
	if onKnowledge, err := r.deps.Proposals.OnKnowledge(ctx, id); err != nil {
		return r.proposalFailure(ctx, err)
	} else if onKnowledge {
		if _, err := r.deps.Proposals.GetKnowledge(ctx, principal, id); err != nil {
			return r.proposalFailure(ctx, err)
		}
		return r.proposalFailure(ctx, knowledge.ErrPersonOnly)
	}
	merged, err := r.deps.Proposals.Merge(ctx, principal, id, revision, choices)
	if err != nil {
		return r.proposalFailure(ctx, err)
	}
	step := "Merged proposal; it saved no new version because the dashboard already had everything kept"
	if merged.MergedVersion != nil {
		step = "Merged proposal as version " + strconv.Itoa(*merged.MergedVersion)
	}
	if dropped := droppedUnits(choices); dropped != "" {
		step += "; the proposed change to " + dropped + " was dropped because the dashboard's own was kept"
	}
	return success(step, proposals.NewMergedJSON(merged)), nil
}

func droppedUnits(choices []spec.Choice) string {
	var units []string
	for _, c := range choices {
		if c.Take == spec.SideOurs {
			units = append(units, string(c.Kind)+" "+strconv.Quote(c.ID))
		}
	}
	return strings.Join(units, ", ")
}

func (r *Registry) discardProposal(ctx context.Context, input json.RawMessage) (Result, error) {
	var in struct {
		ProposalID string `json:"proposal_id"`
		Reason     string `json:"reason"`
	}
	if res, ok := decodeInput(input, &in); !ok {
		return res, nil
	}
	id, res, ok := parseProposalID(in.ProposalID)
	if !ok {
		return res, nil
	}
	if r.deps.Proposals == nil {
		return Result{}, errProposalsNotConfigured
	}
	principal, _ := auth.FromContext(ctx)
	if onKnowledge, err := r.deps.Proposals.OnKnowledge(ctx, id); err != nil {
		return r.proposalFailure(ctx, err)
	} else if onKnowledge {
		discarded, err := r.deps.Proposals.DiscardKnowledge(ctx, principal, id, in.Reason)
		if err != nil {
			return r.proposalFailure(ctx, err)
		}
		return success("Discarded proposal", proposals.NewKnowledgeSummaryJSON(discarded)), nil
	}
	discarded, err := r.deps.Proposals.Discard(ctx, principal, id, in.Reason)
	if err != nil {
		return r.proposalFailure(ctx, err)
	}
	return success("Discarded proposal", proposals.NewSummaryJSON(discarded.Item)), nil
}

func (r *Registry) proposalFailure(ctx context.Context, err error) (Result, error) {
	var refusal *lifecycle.Refusal
	var changed *proposals.ChangedError
	var invalidInput *dashboards.InvalidInputError
	switch {
	case errors.As(err, &refusal):
		allowed := refusal.Allowed
		if allowed == nil {
			allowed = []string{}
		}
		return failure("", invalidTransitionOut{
			Code:           codeInvalidTransition,
			Message:        fmt.Sprintf("%s is not allowed while the %s is %s%s", refusal.Action, refusal.Machine, refusal.State, allowedNow(refusal.Allowed)),
			State:          refusal.State,
			AllowedActions: allowed,
		}), nil
	case errors.Is(err, proposals.ErrNotFound):
		return toolError(codeNotFound, "proposal not found"), nil
	case errors.Is(err, dashboards.ErrNotFound), errors.Is(err, folders.ErrNoAccess):
		return toolError(codeNotFound, "dashboard not found"), nil
	case errors.Is(err, proposals.ErrProposeMode):
		return toolError(codeProposeMode, proposeModeMessage), nil
	case errors.Is(err, proposals.ErrForbidden):
		return forbiddenBy(err, forbidden.RoleMessage), nil
	case errors.As(err, &changed):
		return failure("", proposalChangedOut{
			Code:     codeProposalChanged,
			Message:  fmt.Sprintf("the proposal has a newer revision; read it with %s and merge that revision", nameGetProposal),
			Revision: changed.Revision,
		}), nil
	case errors.Is(err, dashboards.ErrInvalidCursor):
		return invalid("cursor is not valid"), nil
	case errors.As(err, &invalidInput):
		return invalid("%s", invalidInput.Message), nil
	}
	if errors.Is(err, proposals.ErrTooManySuggestions) {
		return toolError(codeTooManySuggestions, err.Error()), nil
	}
	if res, ok := knowledgeFailure(err); ok {
		return res, nil
	}
	return saveFailure(ctx, err)
}
