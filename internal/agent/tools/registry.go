package tools

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"maps"
	"math"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/jackc/pgx/v5/pgtype"

	"github.com/observebase/observebase/internal/accessrequests"
	"github.com/observebase/observebase/internal/activity"
	"github.com/observebase/observebase/internal/actor"
	"github.com/observebase/observebase/internal/agent/route"
	"github.com/observebase/observebase/internal/annotations"
	"github.com/observebase/observebase/internal/answers"
	"github.com/observebase/observebase/internal/audit/trail"
	"github.com/observebase/observebase/internal/auth"
	"github.com/observebase/observebase/internal/conversations"
	"github.com/observebase/observebase/internal/dashboards"
	"github.com/observebase/observebase/internal/datasource"
	"github.com/observebase/observebase/internal/folders"
	"github.com/observebase/observebase/internal/forbidden"
	"github.com/observebase/observebase/internal/health"
	"github.com/observebase/observebase/internal/homedash"
	"github.com/observebase/observebase/internal/imports"
	"github.com/observebase/observebase/internal/links"
	"github.com/observebase/observebase/internal/llm/catalogue"
	"github.com/observebase/observebase/internal/logattrs"
	"github.com/observebase/observebase/internal/objects"
	"github.com/observebase/observebase/internal/observations"
	"github.com/observebase/observebase/internal/proposals"
	"github.com/observebase/observebase/internal/public"
	"github.com/observebase/observebase/internal/queryproxy"
	"github.com/observebase/observebase/internal/revisions"
	"github.com/observebase/observebase/internal/runresults"
	"github.com/observebase/observebase/internal/savedsearches"
	"github.com/observebase/observebase/internal/search"
	"github.com/observebase/observebase/internal/stars"
	"github.com/observebase/observebase/internal/studio"
	"github.com/observebase/observebase/internal/viewers"
	"github.com/observebase/observebase/pkg/spec"
)

const (
	maxContentBytes = 16 << 10
	listBudget      = 14 << 10

	codeUnknownTool    = "unknown_tool"
	codeInvalidRequest = "invalid_request"
	codeTooLarge       = "too_large"
	codeForbiddenRole  = "forbidden_role"

	MaxModelSpecBytes = 128 << 10
	maxSuggestResult  = 64 << 10
	maxSpecGuideBytes = 96 << 10
	maxBriefBytes     = 2*MaxModelSpecBytes + maxSpecGuideBytes + MaxAgentStateBytes + 32<<10
)

var (
	ErrResultTooLarge = errors.New("result too large")
	ErrPanicked       = errors.New("panicked")
	ErrInvariant      = errors.New("tool invariant broken")
)

const (
	FailureToolFailed     = "tool_failed"
	FailureResultTooLarge = "result_too_large"
	FailurePanicked       = "tool_panicked"
)

func FailureCode(err error) string {
	switch {
	case errors.Is(err, ErrResultTooLarge):
		return FailureResultTooLarge
	case errors.Is(err, ErrPanicked):
		return FailurePanicked
	}
	return FailureToolFailed
}

var resultLimits = map[string]int{nameGetDashboard: MaxModelSpecBytes, nameGetSpecGuide: maxSpecGuideBytes, nameUpdateDashboard: maxSuggestResult, nameGetPanels: MaxModelSpecBytes, nameUpdatePanels: maxSuggestResult, nameGetRunBrief: maxBriefBytes, nameGetProposal: MaxModelSpecBytes, nameReadSeries: maxReadSeriesBytes + 8<<10, nameClaimDraft: maxDraftJobBytes, nameFinishDraft: maxDraftJobBytes}

const defaultNarrowing = "narrow the request"

var narrowing = map[string]string{
	nameListMetrics:     "pass search, or a smaller limit and the next_offset as offset",
	nameListLabels:      "pass metric or table, search, or a smaller limit and the next_offset as offset",
	nameListLabelValues: "pass metric or table, search, or a smaller limit and the next_offset as offset",
	nameGetSchema:       "pass table, or page on with the next_offset as offset",
	nameSampleRows:      "pass a smaller limit",
	nameQueryRange:      "shorten from and to, lower max_data_points, or reduce the series with a label selector or an aggregation",
	nameQueryInstant:    "shorten from and to, or reduce the series with a label selector or an aggregation; to read one extreme or total over a window, use a window function such as max_over_time, min_over_time or sum_over_time instead of raw samples",
	nameGetDashboard:    "use get_panels with the panel ids you need",
	nameGetPanels:       "ask for fewer panel ids",
	nameListDashboards:  "pass a smaller limit and page on with next_cursor",
}

const datasourceSilent = "the datasource did not answer"

type Tool struct {
	Name        string
	Description string
	InputSchema json.RawMessage
	ReadOnly    bool
	MCPOnly     bool
	AgentOnly   bool
	OnlyIn      Mode
	AlsoInChats bool
	ChangesKind bool
	Claim       bool
	MinRole     auth.Role
	UserOnly    bool
	Destructive bool

	OutputSchema json.RawMessage

	Answers bool

	AgentDescription string
	AgentInputSchema json.RawMessage
}

type Refusal string

const RefusalOnePanel Refusal = "one_panel"

type Result struct {
	Content    any
	IsError    bool
	Step       string
	Discovered *Discovery
	Refusal    Refusal
	Edits      Edits
	Unchecked  string
	Created    []string
	App        json.RawMessage
	Ledger     []revisions.Hypothesis
	AllTools   bool
	Query      *revisions.StepQuery
	Evidence   []revisions.EvidenceQuery
	Source     string
	Existing   *ExistingCheck
	Reacted    bool
	OnlyRead   bool

	MaskedInput json.RawMessage
}

type ExistingCheck struct {
	Matches []ExistingMatch
}

type ExistingMatch struct {
	Kind  string       `json:"kind"`
	ID    string       `json:"id"`
	Grade string       `json:"grade"`
	Why   []search.Why `json:"why,omitempty"`
}

type Edits struct {
	Panels   []string
	Added    []string
	Deleted  []string
	Settings bool
}

type Discovery struct {
	Datasource string
	Of         string
	Names      []string
}

type Deps struct {
	Datasources    *datasource.Registry
	Runner         *queryproxy.Runner
	Dashboards     *dashboards.Service
	Threads        *conversations.Service
	Asks           *conversations.Asks
	Proposals      *proposals.Service
	Imports        *imports.Service
	Folders        *folders.Access
	Findings       *answers.Service
	Observations   *observations.Service
	SavedSearches  *savedsearches.Service
	CustomAgents   *studio.Service
	AgentList      AgentLister
	Objects        *objects.Registry
	Health         *health.Service
	StartHealthRun func(context.Context)
	Annotations    *annotations.Service
	Activity       *activity.Store
	Changes        ChangeReader
	Audit          *trail.Reader
	Results        *runresults.Store
	RecentSearches RecentSearches
	Runs           RunDesk
	RunControls    RunControls
	Claims         ClaimService
	RunSessions    RunSessions
	RunKinds       RunKinds
	LiveText       LiveText
	Search         *search.Service
	Stars          *stars.Service
	AccessRequests *accessrequests.Service
	Viewers        *viewers.Service
	Home           *homedash.Service
	Drafts         DraftModel
	DraftQueue     DraftQueue
	ModelListQueue ModelListQueue
	DraftAsker     DraftAsker
	MCPSources     MCPSources
	Models         catalogue.Source
	PublicLinks    *public.Service
	Links          links.Base
	Logger         *slog.Logger

	LedgerTool bool

	BuiltinAgentOff bool
	BuiltinAgent    func(context.Context) bool
	PublicLinksOn   func(context.Context) bool
	MCPSourcesOn    func(context.Context) bool
}

type Mode string

const (
	ModeCreate      Mode = "create"
	ModeRevise      Mode = "revise"
	ModeSuggest     Mode = "suggest"
	ModeInvestigate Mode = "investigate"
)

func (m Mode) ReadOnly() bool { return m != ModeCreate && m != ModeRevise }

func (t Tool) OfferedIn(mode Mode) bool {
	switch {
	case t.MCPOnly:
		return false
	case t.ChangesKind:
		return mode == ModeCreate || mode == ModeInvestigate
	case t.OnlyIn != "":
		return mode == t.OnlyIn
	case t.Answers, phaseOf(t) == PhaseWrite:
		return mode != ModeSuggest
	case mode == ModeInvestigate:
		return t.ReadOnly
	default:
		return true
	}
}

func (t Tool) onlyInWords() string {
	if t.AlsoInChats {
		return "an investigation or a chat question, not when a dashboard is built or revised or a panel is suggested"
	}
	return "an " + string(t.OnlyIn) + " run"
}

func (t Tool) OfferedInRun(run Run) bool {
	return t.OfferedInMode(run) && t.InTask(run) && t.OnAllowlist(run)
}

func (t Tool) OfferedInMode(run Run) bool {
	if t.ChangesKind {
		return len(run.KindChanges) > 0
	}
	return t.OfferedIn(run.Mode) || t.AlsoInChats && run.Chat()
}

type Run struct {
	Mode          Mode
	DashboardID   string
	ParentVersion int
	RequestID     string
	PanelID       string
	Prompt        string
	Base          *spec.Dashboard
	Build         bool
	ClaimEpoch    int
	From, To      time.Time
	TimeZone      string
	Access        datasource.Access
	Observations  []string
	WriteFolders  []pgtype.UUID
	Investigation bool
	Search        bool
	AsOf          time.Time
	ChatID        string
	ThreadAsk     bool
	Task          route.Task
	AllTools      bool
	BuiltIn       bool
	Datasources   []string
	Services      []string
	CustomAgent   string
	Tools         []string
	Folders       []pgtype.UUID

	KindChanges []string

	BuildNew        bool
	ExistingChecked bool
	Existing        []ExistingMatch

	PrivateInvestigation bool
}

func (run Run) asOf() *time.Time {
	if run.AsOf.IsZero() {
		return nil
	}
	return &run.AsOf
}

func Now(ctx context.Context) time.Time {
	if run, ok := RunFrom(ctx); ok && !run.AsOf.IsZero() {
		return run.AsOf
	}
	return time.Now()
}

func (run Run) about(id string) bool {
	return id != "" && (run.DashboardID == id || slices.Contains(run.Observations, id))
}

type runKey struct{}

type readsRefusedKey struct{}

func WithReadsRefused(ctx context.Context, n int) context.Context {
	return context.WithValue(ctx, readsRefusedKey{}, n)
}

func ReadsRefused(ctx context.Context) int {
	n, _ := ctx.Value(readsRefusedKey{}).(int)
	return n
}

type Unchecked struct {
	Datasource string
	Code       string
}

type uncheckedKey struct{}

func WithUnchecked(ctx context.Context, unchecked []Unchecked) context.Context {
	return context.WithValue(ctx, uncheckedKey{}, unchecked)
}

func UncheckedReads(ctx context.Context) []Unchecked {
	unchecked, _ := ctx.Value(uncheckedKey{}).([]Unchecked)
	return unchecked
}

type rangeNotes struct {
	mu     sync.Mutex
	ranges []datasource.TimeRange
}

type rangeNotesKey struct{}

func NotingRanges(ctx context.Context) (context.Context, func() []datasource.TimeRange) {
	notes := &rangeNotes{}
	return context.WithValue(ctx, rangeNotesKey{}, notes), func() []datasource.TimeRange {
		notes.mu.Lock()
		defer notes.mu.Unlock()
		return slices.Clone(notes.ranges)
	}
}

func noteRange(ctx context.Context, rng datasource.TimeRange) {
	if notes, ok := ctx.Value(rangeNotesKey{}).(*rangeNotes); ok {
		notes.mu.Lock()
		notes.ranges = append(notes.ranges, rng)
		notes.mu.Unlock()
	}
}

func callAccess(ctx context.Context, principal auth.Principal, run Run, inRun bool) context.Context {
	if inRun {
		return datasource.WithAccess(ctx, run.Access)
	}
	return datasource.WithAccess(ctx, datasource.Access{By: principal})
}

func (r *Registry) DatasourceTypes(ctx context.Context) []spec.DatasourceType {
	principal, _ := auth.FromContext(ctx)
	return configuredTypes(callAccess(ctx, principal, Run{}, false), r.deps.Datasources)
}

func WithRun(ctx context.Context, run Run) context.Context {
	if !run.AsOf.IsZero() {
		ctx = datasource.WithNow(ctx, run.AsOf)
	}
	return context.WithValue(ctx, runKey{}, run)
}

func RunFrom(ctx context.Context) (Run, bool) {
	run, ok := ctx.Value(runKey{}).(Run)
	return run, ok
}

func InReadOnlyRun(ctx context.Context) bool {
	run, inRun := RunFrom(ctx)
	return inRun && run.Mode.ReadOnly()
}

type handler func(ctx context.Context, input json.RawMessage) (Result, error)

type entry struct {
	tool   Tool
	handle handler
}

type surfaceFields struct{ mcp, agent []string }

type Registry struct {
	deps    Deps
	entries map[string]entry
	fields  map[string]surfaceFields
	aliases map[string]map[string]string
	tools   []Tool
}

func New(d Deps) *Registry {
	if d.Logger == nil {
		d.Logger = slog.Default()
	}
	mcpWords, agentWords := mcpWording, agentWording
	if d.BuiltinAgentOff {
		mcpWords, agentWords = mcpWordingOff, agentWordingOff
	}
	r := &Registry{deps: d, entries: map[string]entry{}, fields: map[string]surfaceFields{}, aliases: map[string]map[string]string{}}
	all := r.baseEntries()
	for _, e := range all {
		if d.BuiltinAgentOff && e.tool.Module() {
			continue
		}
		if e.tool.MinRole == "" {
			panic("tools: " + e.tool.Name + " has no MinRole")
		}
		e.tool.Destructive = destructiveTools[e.tool.Name]
		e.tool.MCPOnly = leftOutOfRuns[e.tool.Name] != ""
		if contextReads[e.tool.Name] != "" {
			e.tool.OnlyIn, e.tool.AlsoInChats = ModeInvestigate, true
		}
		e.tool.OutputSchema = outputSchemas[e.tool.Name]
		if _, dup := r.entries[e.tool.Name]; dup {
			panic("tools: " + e.tool.Name + " registered twice")
		}
		e.tool.AgentDescription, e.tool.AgentInputSchema = agentWords.render(e.tool)
		e.tool.Description, e.tool.InputSchema = mcpWords.render(e.tool)
		r.fields[e.tool.Name] = surfaceFields{mcp: propertyNames(e.tool.InputSchema), agent: propertyNames(e.tool.AgentInputSchema)}
		r.aliases[e.tool.Name] = aliasesOf(e.tool.Name, r.fields[e.tool.Name].mcp)
		r.entries[e.tool.Name] = e
		r.tools = append(r.tools, e.tool)
	}
	slices.SortFunc(r.tools, func(a, b Tool) int { return strings.Compare(a.Name, b.Name) })
	return r
}

var entryBuilders []func(*Registry) []entry

func registerEntries(build func(*Registry) []entry) {
	entryBuilders = append(entryBuilders, build)
}

func (r *Registry) baseEntries() []entry {
	var all []entry
	for _, build := range entryBuilders {
		all = append(all, build(r)...)
	}
	return all
}

func (r *Registry) callable(ctx context.Context, e entry, claimOnly bool) bool {
	if claimOnly {
		return e.tool.Claim
	}
	return !r.switchedOff(ctx, e.tool.Name)
}

func (r *Registry) List() []Tool {
	out := make([]Tool, len(r.tools))
	for i, t := range r.tools {
		t.InputSchema = bytes.Clone(t.InputSchema)
		t.AgentInputSchema = bytes.Clone(t.AgentInputSchema)
		t.OutputSchema = bytes.Clone(t.OutputSchema)
		out[i] = t
	}
	return out
}

func roleRefusal(p auth.Principal, tool string) string {
	if p.Kind == auth.KindUser {
		return fmt.Sprintf("your role (%s) cannot use %s; an admin can change your role", p.Role, tool)
	}
	return fmt.Sprintf("this key's role (%s) cannot use %s; an admin can change the service account's role", p.Role, tool)
}

func (r *Registry) Call(ctx context.Context, name string, input json.RawMessage) (Result, error) {
	return r.call(ctx, name, input, false)
}

func (r *Registry) CallClaim(ctx context.Context, name string, input json.RawMessage) (Result, error) {
	return r.call(ctx, name, input, true)
}

func (r *Registry) call(ctx context.Context, name string, input json.RawMessage, claimOnly bool) (Result, error) {
	e, ok := r.entries[name]
	if !ok || !r.callable(ctx, e, claimOnly) {
		res := toolError(codeUnknownTool, fmt.Sprintf("unknown tool %q", clip(name, maxStepNameBytes)))
		res.Step = "Rejected an unknown tool"
		return res, nil
	}
	run, inRun := RunFrom(ctx)
	principal, hasPrincipal := auth.FromContext(ctx)
	if inRun && !hasPrincipal {
		return Result{}, fmt.Errorf("tool %s: %w: a run without a principal", name, ErrInvariant)
	}
	if !claimOnly && !allowed(principal, inRun, e.tool) {
		res := failure("", errorBody{Code: codeForbiddenRole, Message: roleRefusal(principal, name), NeededRole: string(e.tool.MinRole)})
		res.Step = "Refused " + name + ": " + codeForbiddenRole
		return res, nil
	}
	if res, ok := r.admitted(ctx, e.tool, run, inRun, input); !ok {
		return res, nil
	}
	ctx = withFolderScope(callAccess(ctx, principal, run, inRun), run, inRun)
	input, refused, ok := r.canonical(name, input, inRun)
	if !ok {
		return refused, nil
	}
	ctx = attributed(ctx, name, run, inRun)
	if inRun {
		ctx = actor.WithoutPrivateNames(ctx)
	}
	res, err := r.handle(ctx, e, name, input)
	if err != nil {
		return Result{}, err
	}
	res = r.namingFields(name, inRun, res)
	if res, err = r.capped(ctx, name, res); err != nil {
		return Result{}, err
	}
	if eb, ok := res.Content.(errorBody); ok && res.IsError && res.Step == "" {
		res.Step = callErrorStep(name, eb)
	}
	return res, nil
}

func (r *Registry) canonical(name string, input json.RawMessage, inRun bool) (json.RawMessage, Result, bool) {
	if inRun {
		return input, Result{}, true
	}
	return r.canonicalInput(name, input)
}

func (r *Registry) namingFields(name string, inRun bool, res Result) Result {
	eb, ok := res.Content.(errorBody)
	if !ok || !eb.unknownField {
		return res
	}
	fields := r.fields[name].mcp
	if inRun {
		fields = r.fields[name].agent
	}
	eb.Message += "; " + name + " takes " + fieldList(fields)
	res.Content = eb
	return res
}

func (r *Registry) handle(ctx context.Context, e entry, name string, input json.RawMessage) (res Result, err error) {
	defer func() {
		if p := recover(); p != nil {
			r.deps.Logger.ErrorContext(ctx, "agent tool panicked",
				slog.String("tool", name),
				slog.String("panic_type", fmt.Sprintf("%T", p)))
			res, err = Result{}, fmt.Errorf("tool %s: %w: %w", name, ErrInvariant, ErrPanicked)
		}
	}()
	res, err = e.handle(ctx, input)
	switch {
	case err == nil:
		return res, nil
	case endsRun(ctx, err):
		return Result{}, fmt.Errorf("tool %s: %w: %w", name, ErrInvariant, err)
	}
	r.deps.Logger.WarnContext(ctx, "agent tool failed", logattrs.Failure(FailureToolFailed, err, slog.String("tool", name), runRequestAttr(ctx))...)
	return handlerFailed(name, err), nil
}

func (r *Registry) capped(ctx context.Context, name string, res Result) (Result, error) {
	body, err := json.Marshal(res.Content)
	if err != nil {
		return Result{}, fmt.Errorf("tool %s: %w: marshal result: %w", name, ErrInvariant, err)
	}
	limit := resultLimit(name)
	if len(body) <= limit {
		return res, nil
	}
	if trimmed, ok := trimmedSave(res.Content, limit); ok {
		res.Content = trimmed
		return res, nil
	}
	r.deps.Logger.ErrorContext(ctx, "agent tool result too large", slog.String("tool", name), slog.Int("bytes", len(body)))
	return tooLarge(name, len(body), limit)
}

func resultLimit(name string) int {
	if l, ok := resultLimits[name]; ok {
		return l
	}
	return maxContentBytes
}

func trimmedSave(content any, limit int) (any, bool) {
	switch c := content.(type) {
	case savedOut:
		panels, unverified := c.Panels, c.UnverifiedPanels
		c.Panels, c.UnverifiedPanels, c.Truncated = []panelOut{}, []string{}, true
		c.UnverifiedPanels, _ = fit(unverified, limit-jsonSize(c)-len(`,"unverified_panels":[]`))
		c.Panels, _ = fit(panels, limit-jsonSize(c))
		return c, jsonSize(c) <= limit
	case buildOut:
		changed, reverified := c.ChangedPanels, c.Reverified
		c.ChangedPanels, c.Reverified = []panelOut{}, nil
		if jsonSize(c) > limit {
			c.Layout = nil
		}
		c.ChangedPanels, _ = fit(changed, limit-jsonSize(c))
		c.Reverified, _ = fit(reverified, limit-jsonSize(c)-len(`,"reverified":[]`))
		return c, jsonSize(c) <= limit
	}
	return nil, false
}

func jsonSize(v any) int {
	raw, err := json.Marshal(v)
	if err != nil {
		return math.MaxInt
	}
	return len(raw)
}

var runEnding = []error{
	context.Canceled,
	context.DeadlineExceeded,
	dashboards.ErrBuildLost,
	answers.ErrRunLost,
	ErrPanicked,
	ErrInvariant,
	errInvalidRun,
	errCommentsNotConfigured,
	errFoldersNotConfigured,
	errImportsNotConfigured,
	errFindingsNotConfigured,
	errSavedSearchesNotConfigured,
	errCustomAgentsNotConfigured,
	errAgentListNotConfigured,
	errHealthNotConfigured,
	errAnnotationsNotConfigured,
	errClaimsNotConfigured,
	errRunKindsNotConfigured,
	errMCPSourcesNotConfigured,
}

func endsRun(ctx context.Context, err error) bool {
	return ctx.Err() != nil || slices.ContainsFunc(runEnding, func(target error) bool { return errors.Is(err, target) })
}

func runRequestAttr(ctx context.Context) slog.Attr {
	run, _ := RunFrom(ctx)
	return slog.String("agent_request_id", run.RequestID)
}

func handlerFailed(name string, err error) Result {
	return toolError(FailureToolFailed, name+" failed: "+safeText(err))
}

func safeText(err error) string {
	var parts []string
	for _, a := range logattrs.Safe(err) {
		attr, ok := a.(slog.Attr)
		if !ok || attr.Key == "error_type" {
			continue
		}
		parts = append(parts, attr.Key+" "+attr.Value.String())
	}
	if len(parts) == 0 {
		return datasourceSilent
	}
	return strings.Join(parts, ", ")
}

func tooLarge(name string, size, limit int) (Result, error) {
	hint, ok := narrowing[name]
	if !ok {
		hint = defaultNarrowing
	}
	res := failure("Result too large: "+name, errorBody{
		Code:    FailureResultTooLarge,
		Message: fmt.Sprintf("the %s result is %d bytes, over the %d byte limit; %s", name, size, limit, hint),
	})
	if _, err := json.Marshal(res.Content); err != nil {
		return Result{}, fmt.Errorf("tool %s: %w: %w: %d bytes, over the %d byte limit", name, ErrInvariant, ErrResultTooLarge, size, limit)
	}
	return res, nil
}

func offered(t Tool, run Run, inRun bool) (Result, bool) {
	var message string
	switch {
	case t.MCPOnly:
		return Result{}, true
	case inRun && run.Mode == ModeInvestigate && !t.OfferedInRun(run):
		message = "an investigate run never edits a dashboard's panels, variables or settings and ends with " + nameSaveAnswer + "; it cannot use " + t.Name + ", so if the request asks for such a change, say in the finding that it has to be asked for as a change on the dashboard, not as an investigation"
	case inRun && t.Answers && !t.OfferedInRun(run):
		message = t.Name + " cannot end a suggest run; propose the panel instead"
	case inRun && !t.OfferedInRun(run) && t.OnlyIn != "":
		message = t.Name + " works only in " + t.onlyInWords()
	case !inRun && t.AgentOnly:
		message = t.Name + " runs inside the agent; " + agentOnlyHint(t.Name)
	default:
		return Result{}, true
	}
	res := toolError(codeNotInThisRun, message)
	res.Step = "Refused " + t.Name + ": " + codeNotInThisRun
	return res, false
}

func agentOnlyHint(name string) string {
	switch name {
	case nameSaveAnswer:
		return "MCP clients use " + nameCreateObservation
	case nameNoteHypotheses:
		return "outside an investigate run, keep the hypotheses in your own notes"
	}
	return "MCP clients cannot call it"
}

func allowed(p auth.Principal, inRun bool, t Tool) bool {
	return (inRun && t.Answers) || p.Role.AtLeast(t.MinRole)
}

func errorStep(tool, code string) string {
	if code == codeInvalidRequest {
		return SentBackStep(tool, "")
	}
	return "Could not run " + tool + ": " + code
}

func callErrorStep(tool string, eb errorBody) string {
	if eb.Code == codeInvalidRequest {
		return SentBackStep(tool, sentBackDetail(eb))
	}
	return errorStep(tool, eb.Code)
}

type errorBody struct {
	Code    string `json:"code"`
	Message string `json:"message,omitempty"`
	Note    string `json:"note,omitempty"`

	NeededRole   string `json:"needed_role,omitempty"`
	NeededAccess string `json:"needed_access,omitempty"`

	unknownField bool
}

func success(step string, content any) Result {
	return Result{Content: content, Step: step}
}

func failure(step string, content any) Result {
	return Result{Content: content, IsError: true, Step: step}
}

func forbiddenBy(err error, message string) Result {
	body := forbidden.BodyOf(err)
	return failure("", errorBody{Code: codeForbiddenRole, Message: message, NeededRole: body.NeededRole, NeededAccess: body.NeededAccess})
}

func toolError(code, message string) Result {
	return failure("", errorBody{Code: code, Message: message})
}

func invalid(format string, args ...any) Result {
	return toolError(codeInvalidRequest, fmt.Sprintf(format, args...))
}

func decodeInput(input json.RawMessage, dst any) (Result, bool) {
	raw := bytes.TrimSpace(input)
	if len(raw) == 0 || bytes.Equal(raw, []byte("null")) {
		raw = []byte("{}")
	}
	dec := json.NewDecoder(bytes.NewReader(raw))
	var fields map[string]json.RawMessage
	if err := dec.Decode(&fields); err != nil {
		return invalid("%s", inputMessage(err)), false
	}
	if _, err := dec.Token(); !errors.Is(err, io.EOF) {
		return invalid("input must be a single JSON object"), false
	}
	known := jsonFields(reflect.TypeOf(dst).Elem())
	keys := slices.Sorted(maps.Keys(fields))
	var body bytes.Buffer
	body.WriteByte('{')
	for i, key := range keys {
		typ, ok := known[key]
		if !ok {
			return failure("", errorBody{Code: codeInvalidRequest, Message: fmt.Sprintf("unknown field %q", clip(key, maxStepNameBytes)), unknownField: true}), false
		}
		value := fields[key]
		if isIntegerType(typ) {
			n, ok := integralNumber(value)
			if !ok {
				return invalid("field %q must be an integer", key), false
			}
			value = n
		}
		if i > 0 {
			body.WriteByte(',')
		}
		name, _ := json.Marshal(key)
		body.Write(name)
		body.WriteByte(':')
		body.Write(value)
	}
	body.WriteByte('}')
	strict := json.NewDecoder(&body)
	strict.DisallowUnknownFields()
	if err := strict.Decode(dst); err != nil {
		if message, ok := nestedUnknownField(raw, reflect.TypeOf(dst).Elem()); ok {
			return invalid("%s", message), false
		}
		return invalid("%s", inputMessage(err)), false
	}
	return Result{}, true
}

type unknownField struct {
	parent string
	key    string
	known  []string
}

func nestedUnknownField(raw json.RawMessage, t reflect.Type) (string, bool) {
	found, ok := findUnknownField(raw, t, "")
	if !ok {
		return "", false
	}
	return fmt.Sprintf("unknown field %q; %s takes %s", joinPath(found.parent, found.key), found.parent, fieldList(found.known)), true
}

func findUnknownField(raw json.RawMessage, t reflect.Type, at string) (unknownField, bool) {
	for t.Kind() == reflect.Pointer {
		t = t.Elem()
	}
	switch t.Kind() {
	case reflect.Struct:
		var fields map[string]json.RawMessage
		if json.Unmarshal(raw, &fields) != nil {
			return unknownField{}, false
		}
		allowed := jsonFields(t)
		for _, key := range slices.Sorted(maps.Keys(fields)) {
			typ, known := allowed[key]
			if !known {
				return unknownField{parent: at, key: clip(key, maxStepNameBytes), known: slices.Sorted(maps.Keys(allowed))}, true
			}
			if found, ok := findUnknownField(fields[key], typ, joinPath(at, key)); ok {
				return found, true
			}
		}
	case reflect.Slice, reflect.Array:
		var items []json.RawMessage
		if json.Unmarshal(raw, &items) != nil {
			return unknownField{}, false
		}
		for i, item := range items {
			if found, ok := findUnknownField(item, t.Elem(), fmt.Sprintf("%s[%d]", at, i)); ok {
				return found, true
			}
		}
	case reflect.Map:
		var entries map[string]json.RawMessage
		if json.Unmarshal(raw, &entries) != nil {
			return unknownField{}, false
		}
		for _, key := range slices.Sorted(maps.Keys(entries)) {
			if found, ok := findUnknownField(entries[key], t.Elem(), joinPath(at, clip(key, maxStepNameBytes))); ok {
				return found, true
			}
		}
	}
	return unknownField{}, false
}

func joinPath(parent, key string) string {
	if parent == "" {
		return key
	}
	return parent + "." + key
}

func jsonFields(t reflect.Type) map[string]reflect.Type {
	out := map[string]reflect.Type{}
	for i := range t.NumField() {
		f := t.Field(i)
		name, _, _ := strings.Cut(f.Tag.Get("json"), ",")
		if name == "-" {
			continue
		}
		if f.Anonymous && name == "" && f.Type.Kind() == reflect.Struct {
			maps.Copy(out, jsonFields(f.Type))
			continue
		}
		if !f.IsExported() {
			continue
		}
		if name == "" {
			name = f.Name
		}
		out[name] = f.Type
	}
	return out
}

func isIntegerType(t reflect.Type) bool {
	if t.Kind() == reflect.Pointer {
		t = t.Elem()
	}
	return t.Kind() == reflect.Int
}

func integralNumber(raw json.RawMessage) (json.RawMessage, bool) {
	s := string(raw)
	if s == "" || (s[0] != '-' && (s[0] < '0' || s[0] > '9')) || !strings.ContainsAny(s, ".eE") {
		return raw, true
	}
	f, err := strconv.ParseFloat(s, 64)
	if err != nil || f != math.Trunc(f) || math.Abs(f) > 1<<53 {
		return nil, false
	}
	return json.RawMessage(strconv.FormatInt(int64(f), 10)), true
}

func inputMessage(err error) string {
	var typeErr *json.UnmarshalTypeError
	var syntaxErr *json.SyntaxError
	switch {
	case errors.As(err, &typeErr):
		if typeErr.Field == "" {
			return "input must be a JSON object"
		}
		if want, got := jsonTypeName(typeErr.Type), jsonValueName(typeErr.Value); want != "" && got != "" {
			return fmt.Sprintf("field %q must be %s, not %s", typeErr.Field, want, got)
		}
		return fmt.Sprintf("field %q has the wrong type", typeErr.Field)
	case errors.As(err, &syntaxErr), errors.Is(err, io.ErrUnexpectedEOF):
		return "input is not valid JSON"
	}
	if msg, ok := strings.CutPrefix(err.Error(), "json: unknown field "); ok {
		return "unknown field " + msg
	}
	return "input is not valid"
}

func propertyNames(schema json.RawMessage) []string {
	var parsed struct {
		Properties map[string]json.RawMessage `json:"properties"`
	}
	if err := json.Unmarshal(schema, &parsed); err != nil {
		return nil
	}
	return slices.Sorted(maps.Keys(parsed.Properties))
}

func fieldList(names []string) string {
	switch len(names) {
	case 0:
		return "no fields"
	case 1:
		return names[0]
	}
	return strings.Join(names[:len(names)-1], ", ") + " and " + names[len(names)-1]
}

func jsonTypeName(t reflect.Type) string {
	if t == nil {
		return ""
	}
	for t.Kind() == reflect.Pointer {
		t = t.Elem()
	}
	switch t.Kind() {
	case reflect.Slice, reflect.Array:
		return "an array"
	case reflect.Map, reflect.Struct:
		return "an object"
	case reflect.String:
		return "a string"
	case reflect.Bool:
		return "a boolean"
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64,
		reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64:
		return "an integer"
	case reflect.Float32, reflect.Float64:
		return "a number"
	}
	return ""
}

func jsonValueName(v string) string {
	word, _, _ := strings.Cut(v, " ")
	switch word {
	case "object":
		return "an object"
	case "array":
		return "an array"
	case "string":
		return "a string"
	case "number":
		return "a number"
	case "bool":
		return "a boolean"
	}
	return ""
}

func fit[T any](items []T, budget int) ([]T, bool) {
	size := 0
	for i, item := range items {
		b, err := json.Marshal(item)
		if err != nil {
			return items[:i], true
		}
		size += len(b) + 1
		if size > budget {
			return items[:i], true
		}
	}
	return items, false
}

type truncation struct {
	Truncated   bool   `json:"truncated"`
	TruncatedBy string `json:"truncated_by,omitempty"`
	NextOffset  *int   `json:"next_offset,omitempty"`
}

const (
	truncatedByBytes = "bytes"
	truncatedByLimit = "limit"
)

func page[T any](items []T, offset int, upstreamCut bool, budget int) ([]T, truncation) {
	kept, cut := fit(items[min(offset, len(items)):], budget)
	next := offset + len(kept)
	switch {
	case cut:
		return kept, truncation{Truncated: true, TruncatedBy: truncatedByBytes, NextOffset: &next}
	case upstreamCut:
		t := truncation{Truncated: true, TruncatedBy: truncatedByLimit}
		if next < queryproxy.MaxNamesLimit {
			t.NextOffset = &next
		}
		return kept, t
	}
	return kept, truncation{}
}

func clip(s string, n int) string { return queryproxy.ClipBytes(s, n) }

func plural(n int, one, many string) string {
	if n == 1 {
		return fmt.Sprintf("%d %s", n, one)
	}
	return fmt.Sprintf("%d %s", n, many)
}
