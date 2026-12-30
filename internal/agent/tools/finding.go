package tools

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/jackc/pgx/v5/pgtype"

	"github.com/observebase/observebase/internal/alerts"
	"github.com/observebase/observebase/internal/answers"
	"github.com/observebase/observebase/internal/auth"
	"github.com/observebase/observebase/internal/db"
	"github.com/observebase/observebase/internal/links"
	"github.com/observebase/observebase/internal/observations"
	"github.com/observebase/observebase/internal/queryproxy"
	"github.com/observebase/observebase/internal/revisions"
	"github.com/observebase/observebase/internal/search"
	"github.com/observebase/observebase/pkg/spec"
)

const (
	nameSaveAnswer  = "save_answer"
	stepSavedAnswer = "Saved the answer"

	CodeFindingTooLong = "finding_too_long"
	codeNotInThisRun   = "not_in_this_run"

	defaultWindow = time.Hour

	descFindingBase     = "Save your answer and end the run: markdown of at most 400 words answering with the names and numbers that show it, plus, with counts, 1 to 8 evidence panels whose queries return data. Call it once, after checking each evidence query. Open with a plain sentence, no query jargon. Write times in the context's time zone with its label, else in UTC; never mention another product. Give only counts you read; say what you did not check unless the request names a length or a form; before saying a signal is missing, list its metrics scoped to the service; a failed read is not empty. Batch your reads, and name a refused read in the finding as not read. Cite an observation as a titled /o/<id> link."
	descFindingAskOn    = " A request on Home to change an existing dashboard is made from its own chat: find it with list_dashboards; when exactly one matches, say so and pass its id as ask_on_dashboard_id, else list the candidates by title."
	descFindingExisting = " When find_existing listed a dashboard or observation that already covers the request, answer with it instead of building another: pass up to 5 of them as existing."
	descFindingFields   = " For an investigation also fill causes, onset (absolute time), impact (with numbers), confidence, ruled_out and next_steps, each in one or two sentences, or set no_incident when nothing was wrong; they must agree with the markdown."
	descSaveFinding     = descFindingBase + descFindingFields + descFindingAskOn + descFindingExisting
	propFindingMarkdown = `"markdown":{"type":"string","minLength":1,"maxLength":4000,"description":"The finding as Markdown, at most 400 words: a one-sentence answer first, then the evidence unless the request names a length or form."}`
	propFindingTitle    = `"title":{"type":"string","maxLength":120,"description":"Three to eight words naming the answer's subject, such as Checkout 5xx errors by pod; not the question."}`
	propFindingEvidence = `"evidence":{"type":"array","maxItems":8,"items":{"type":"object"},"description":"1 to 8 data panels in ObserveSpec form whose queries returned data; gridPos and ids are set for you. A table whose columns differ in unit sets each one in overrides, such as {\"match\":{\"field\":\"p95_ms\"},\"unit\":\"ms\"}, never in the panel's unit, which would show its counts as durations too. A panel may add its own from and to when it shows another window than the finding's."}`
	propFindingFrom     = `"from":{"type":"string","description":"Start of the evidence window: now-1h or an RFC 3339 time."}`
	propFindingTo       = `"to":{"type":"string","description":"End of the evidence window: now or an RFC 3339 time."}`

	propFindingAskOn = `"ask_on_dashboard_id":{"type":"string","description":"On Home: the id of the one existing dashboard the request asks to change."}`

	propFindingExisting = `"existing":{"type":"array","maxItems":5,"items":{"type":"object","properties":{"kind":{"type":"string","enum":["dashboard","observation"]},"id":{"type":"string"}},"required":["kind","id"],"additionalProperties":false},"description":"On Home: the dashboards or observations from this run's find_existing that already cover the request, best first."}`

	propFindingSuggestedChange = `"suggested_change":{"type":"string","maxLength":500,"description":"Asked about a dashboard only: the change the user asked for, in their terms, or the nearest safe one; omitted when none is needed, never repeated in markdown; a user with Comment applies it with Revise the dashboard, an agent over MCP."}`
	propFindingObserveWorthy   = `"observe_worthy":{"type":"boolean","description":"True when the answer shows a jump, drop or error spike."}`
	propFindingAnswers         = `"answers":{"type":"array","maxItems":10,"items":{"type":"object","properties":{"quantity":{"type":"string"},"fact":{"type":"string"}},"required":["quantity","fact"]},"description":"When results gave fact ids: each quantity asked, in a few words, with the one fact id answering it, cited in markdown as {{f1}}."}`

	propFindingClaims = `"claims":{"type":"array","maxItems":8,"description":"The answer as claims, one sentence each, in the markdown's order, figures written as in the markdown. evidence lists the panels that show it, evidence-1 being the first you send; a claim with none is shown as Inferred.","items":{"type":"object","properties":{"text":{"type":"string","maxLength":300},"evidence":{"type":"array","maxItems":8,"items":{"type":"string","pattern":"^evidence-[1-8]$"}}{claim_figures_prop}},"required":["text"],"additionalProperties":false}}`

	propFindingNotChecked = `"not_checked":{"type":"array","maxItems":8,"description":"Each store, signal or service the question touches that you did not read, or read without an answer, with why.","items":{"type":"object","properties":{"name":{"type":"string","maxLength":80},"datasource":{"type":"string","maxLength":40},"reason":{"type":"string","enum":["unreachable","no_access","no_match","timed_out","out_of_scope","not_a_source"]},"note":{"type":"string","maxLength":200}},"required":["reason"],"additionalProperties":false}}`

	propFindingThreads = `"threads":{"type":"array","maxItems":10,"items":{"type":"string","format":"uuid"},"description":"In a chat: the ids of the chat's threads whose results this answer uses."}`

	propFindingOnset    = `"onset":{"type":"string","description":"Absolute RFC 3339 time."}`
	propFindingImpact   = `"impact":{"type":"string","maxLength":300}`
	propFindingConf     = `"confidence":{"type":"string","enum":["high","medium","low"]}`
	propFindingRuledOut = `"ruled_out":{"type":"array","maxItems":5,"items":{"type":"string","maxLength":200}}`
	propFindingNext     = `"next_steps":{"type":"array","maxItems":3,"items":{"type":"string","maxLength":200}}`
	propFindingNoInc    = `"no_incident":{"type":"boolean"}`
	propFindingHyps     = `"hypotheses":{"type":"array","maxItems":6,"description":"The possible causes you tested, confirmed or ruled out, each with the evidence panels that decided it; ruled_out is filled from them when left out.","items":{"type":"object","properties":{"text":{"type":"string","maxLength":160},"status":{"type":"string","enum":["confirmed","ruled_out"]},"evidence":{"type":"array","maxItems":8,"items":{"type":"string","pattern":"^evidence-[1-8]$"}},"detail":{"type":"string","maxLength":200}},"required":["text","status"],"additionalProperties":false}}`

	descFindingVerdict = " An alert started this run, so end with a verdict on that alert."
	propFindingVerdict = `"verdict":{"type":"object","description":"Only when an alert started this run, and then required: what the alert needs. act_now: users are affected or soon will be. act_later: a real problem that can wait. fix_alert: nothing needs action, so the alert itself is wrong or too noisy.","properties":{"action":{"type":"string","enum":["act_now","act_later","fix_alert"]},"reason":{"type":"string","minLength":1,"maxLength":300,"description":"One sentence with the fact that decides it."}},"required":["action","reason"],"additionalProperties":false}`

	propCauseComponent = `{"type":"object","properties":{"kind":{"type":"string","enum":["service","pod","deployment","config","flag","datastore","dependency","node","other"]},"name":{"type":"string","maxLength":120},"namespace":{"type":"string","maxLength":120}},"required":["kind","name"],"additionalProperties":false}`
	propFindingCauses  = `"causes":{"type":"array","maxItems":6,"description":"Each cause the evidence supports, most confident first; none added to be safe. A service failing only on another listed cause's calls sets knock_on_of to that cause's index. estimate is your own confidence.","items":{"type":"object","properties":{` +
		`"component":` + propCauseComponent + `,"kind":{"type":"string","enum":["deploy","config_or_flag","dependency","resource","data","traffic","infrastructure","unknown"]},` +
		`"mechanism":{"type":"string","maxLength":300,"description":"One sentence: how it failed, with the changed value."},` +
		`"trigger":{"type":"object","properties":{"kind":{"type":"string","enum":["feature_flag","config_value","deploy","traffic","dependency","unknown"]},"key":{"type":"string","maxLength":200,"description":"Flag key, setting, version or name exactly as the system spells it."},"value":{"type":"string","maxLength":200}},"required":["kind","key"],"additionalProperties":false},` +
		`"onset":{"type":"string"},"affected":{"type":"array","maxItems":8,"items":` + propCauseComponent + `},"knock_on_of":{"type":"integer","minimum":0,"maximum":5},` +
		`"evidence":{"type":"object","properties":{"panels":{"type":"array","maxItems":8,"items":{"type":"string","pattern":"^evidence-[1-8]$"}},"facts":{"type":"array","maxItems":12,"items":{"type":"string"}},"trace_ids":{"type":"array","maxItems":4,"items":{"type":"string"}}},"additionalProperties":false},` +
		`"estimate":{"type":"string","enum":["high","medium","low"]}{cause_agent_props}},"required":["component","kind","mechanism"],"additionalProperties":false}}`

	maxSuggestedChangeRunes = 500

	schemaFindingHead       = `{"type":"object","properties":{` + propFindingTitle + `,` + propFindingMarkdown + `,` + propFindingEvidence + `,` + propFindingFrom + `,` + propFindingTo + `,`
	schemaFindingPlain      = propFindingSuggestedChange + `,` + propFindingObserveWorthy + `,` + propFindingAnswers + `,` + propFindingClaims + `,` + propFindingNotChecked + `,` + propFindingThreads + `{checked_prop}{finding_agent_props}`
	schemaFindingStructured = `,` + propFindingCauses + `,` + propFindingOnset + `,` + propFindingImpact + `,` + propFindingConf + `,` + propFindingRuledOut + `,` + propFindingNext + `,` + propFindingNoInc + `,` + propFindingHyps
	schemaFindingEnd        = `},"required":["markdown"],"additionalProperties":false}`
	schemaFindingEndOnAlert = `},"required":["markdown","verdict"],"additionalProperties":false}`

	schemaSaveFinding = schemaFindingHead + propFindingAskOn + `,` + propFindingExisting + `,` + schemaFindingPlain + schemaFindingStructured + `,` + propFindingVerdict + schemaFindingEnd

	noteStructuredDropped = "causes, root_cause, onset, impact, confidence, ruled_out, next_steps and no_incident were dropped because this run is not an investigation; the finding is saved without them."
)

var errFindingsNotConfigured = errors.New("findings are not configured")

func init() { registerEntries((*Registry).findingEntries) }

func findingForRun(t Tool, mode Mode, investigation, onAlert bool) Tool {
	askOn := mode == ModeCreate
	desc, schema := descFindingBase, schemaFindingHead
	if askOn {
		schema += propFindingAskOn + "," + propFindingExisting + ","
		desc += descFindingExisting
	}
	schema += schemaFindingPlain
	if investigation {
		desc += descFindingFields
		schema += schemaFindingStructured
	}
	if askOn {
		desc += descFindingAskOn
	}
	end := schemaFindingEnd
	if onAlert {
		desc += descFindingVerdict
		schema += "," + propFindingVerdict
		end = schemaFindingEndOnAlert
	}
	t.Description, t.InputSchema = desc, json.RawMessage(agentWording.replacer.Replace(schema+end))
	return t
}

func (r *Registry) findingEntries() []entry {
	return []entry{
		{Tool{Name: nameSaveAnswer, Description: descSaveFinding, InputSchema: json.RawMessage(schemaSaveFinding), AgentOnly: true, Answers: true, MinRole: auth.RoleEditor}, r.saveFinding},
	}
}

type findingInput struct {
	Title    string            `json:"title"`
	Markdown string            `json:"markdown"`
	Evidence []json.RawMessage `json:"evidence"`
	From     string            `json:"from"`
	To       string            `json:"to"`
	AskOn    string            `json:"ask_on_dashboard_id"`
	Existing []existingRef     `json:"existing"`
	Threads  []string          `json:"threads"`

	SuggestedChange string                    `json:"suggested_change"`
	ObserveWorthy   bool                      `json:"observe_worthy"`
	Answers         []json.RawMessage         `json:"answers"`
	Claims          []answers.ClaimInput      `json:"claims"`
	Checked         []string                  `json:"checked"`
	NotChecked      []answers.NotCheckedInput `json:"not_checked"`

	Verdict *alerts.Verdict `json:"verdict"`

	answers.StructuredInput
	agentFinding
}

type answerSavedOut struct {
	AnswerID string `json:"answer_id"`
	URL      string `json:"url"`
	Replayed bool   `json:"replayed"`
	Evidence int    `json:"evidence"`
	Note     string `json:"note,omitempty"`

	Causes []causeOut `json:"causes,omitempty"`
}

type causeOut struct {
	Component  string   `json:"component"`
	Confidence *float64 `json:"confidence"`
	Band       *string  `json:"band"`
	Stated     bool     `json:"stated"`
}

func causesOut(causes []answers.Cause) []causeOut {
	out := make([]causeOut, len(causes))
	for i, c := range causes {
		out[i] = causeOut{Component: c.Component.Text(), Confidence: c.Score, Stated: c.Stated}
		if c.Band != "" {
			out[i].Band = &c.Band
		}
	}
	return out
}

func scoredCauses(ctx context.Context, s *answers.Structured, agent agentFindingFields) string {
	if len(s.Causes) == 0 {
		return ""
	}
	signals, given, ok := agent.scoring(s)
	if !ok {
		return ""
	}
	return answers.ScoreNote(s.ScoreGiven(signals, given))
}

func (r *Registry) saveFinding(ctx context.Context, input json.RawMessage) (Result, error) {
	if r.deps.Findings == nil {
		return Result{}, errFindingsNotConfigured
	}
	var in findingInput
	if res, ok := decodeInput(input, &in); !ok {
		return res, nil
	}
	run, _ := RunFrom(ctx)
	agent := agentFindingOf(in.agentFinding, in.CauseInputs(), run)
	ctx = agent.into(ctx)
	principal, _ := auth.FromContext(ctx)
	requestID, err := optionalUUID(run.RequestID)
	if err != nil {
		return Result{}, fmt.Errorf("run request id: %w", err)
	}
	dashboardID, err := optionalUUID(run.DashboardID)
	if err != nil {
		return Result{}, fmt.Errorf("run dashboard id: %w", err)
	}
	from, to := runWindow(ctx, run)
	extras, res, ok := checkedExtras(in, run)
	if !ok {
		return res, nil
	}
	suggested := extras.suggested
	in.Markdown = markdownWithoutSuggestedChange(in.Markdown, suggested)
	save, res, ok, err := r.checkFinding(ctx, principal, in, from, to, answers.TitleFrom(in.Title, run.titleSource(in.Markdown), run.Investigation))
	if err != nil || !ok {
		return res, err
	}
	if res, wrong := zoneMismatch(save.Markdown, run.TimeZone, save.From, save.To); wrong {
		return res, nil
	}
	save.AgentRequestID, save.DashboardID, save.AskDashboardID = requestID, dashboardID, extras.askOn
	save.Existing, save.Verdict, save.Threads = extras.existing, extras.verdict, extras.threads
	save.SuggestedChange, save.ObserveWorthy = suggested, in.ObserveWorthy
	scoreNote := scoredCauses(ctx, &extras.structured, agent)
	save.Structured = extras.structured
	if err := save.CheckEvidenceRefs(); err != nil {
		return invalid("%s", err), nil
	}
	save.SettleReads()
	if agent.hasUnverify {
		save.Unverified = agent.unverified
	}
	save.AsOf = run.asOf()
	save.ClaimEpoch = run.ClaimEpoch
	f, replayed, err := r.deps.Findings.Save(ctx, principal, save)
	if res, ok := saveRefusal(ctx, err); ok {
		return res, nil
	}
	if err != nil {
		return Result{}, err
	}
	out := answerSavedOut{AnswerID: f.ID, URL: r.findingURL(ctx, f), Replayed: replayed, Evidence: len(f.Evidence), Causes: causesOut(f.Structured.Causes)}
	if extras.droppedStructured {
		out.Note = noteStructuredDropped
	} else {
		out.Note = scoreNote
	}
	res = success(stepSavedAnswer, out)
	res.Evidence = r.evidenceQueries(ctx, f.Evidence)
	r.showEvidence(ctx, run, requestID, f)
	return res, nil
}

func saveRefusal(ctx context.Context, err error) (Result, bool) {
	switch {
	case errors.Is(err, answers.ErrNotFound):
		return toolError(codeNotFound, "dashboard not found"), true
	case errors.Is(err, answers.ErrThreadNotInChat):
		return invalid("%s", answers.ErrThreadNotInChat), true
	}
	return restrictedRefusal(ctx, err)
}

func (r *Registry) evidenceQueries(ctx context.Context, panels []spec.Panel) []revisions.EvidenceQuery {
	var out []revisions.EvidenceQuery
	uids := map[string]string{}
	for _, p := range panels {
		for _, q := range p.Queries {
			ref := cmp.Or(q.Datasource, p.Datasource)
			if q.Query == "" || ref == "" {
				continue
			}
			if _, seen := uids[ref]; !seen {
				uids[ref] = ref
				if inst, err := r.deps.Datasources.For(ctx, ref); err == nil {
					uids[ref] = inst.UID
				}
			}
			out = append(out, revisions.EvidenceQuery{PanelID: p.ID, DatasourceUID: uids[ref], Text: q.Query})
		}
	}
	return out
}

func runWindow(ctx context.Context, run Run) (time.Time, time.Time) {
	if run.From.IsZero() || run.To.IsZero() {
		to := Now(ctx)
		return to.Add(-defaultWindow), to
	}
	return run.From, run.To
}

func (r *Registry) findingURL(ctx context.Context, f answers.Answer) string {
	if f.Saved() {
		return links.Observation(r.deps.Links.For(ctx), f.ObservationID)
	}
	return links.Chat(r.deps.Links.For(ctx), f.AgentRequestID)
}

func askOnTarget(raw string, run Run) (pgtype.UUID, Result, bool) {
	if raw == "" {
		return pgtype.UUID{}, Result{}, true
	}
	if run.Mode != ModeCreate {
		return pgtype.UUID{}, invalid("ask_on_dashboard_id applies only to a request on Home that names no dashboard"), false
	}
	id, err := db.ParseUUID(raw)
	if err != nil {
		return pgtype.UUID{}, invalid("ask_on_dashboard_id must be the id of a dashboard from list_dashboards"), false
	}
	return id, Result{}, true
}

type existingRef struct {
	Kind string `json:"kind"`
	ID   string `json:"id"`
}

type findingExtras struct {
	askOn             pgtype.UUID
	existing          []answers.ExistingItem
	threads           []pgtype.UUID
	suggested         string
	structured        answers.Structured
	verdict           *alerts.VerdictOn
	droppedStructured bool
}

func checkedExtras(in findingInput, run Run) (findingExtras, Result, bool) {
	var out findingExtras
	var res Result
	var ok bool
	if out.askOn, res, ok = askOnTarget(in.AskOn, run); !ok {
		return findingExtras{}, res, false
	}
	if out.existing, res, ok = existingCited(in.Existing, run); !ok {
		return findingExtras{}, res, false
	}
	if out.threads, res, ok = usedThreads(in.Threads, run); !ok {
		return findingExtras{}, res, false
	}
	if out.suggested, res, ok = suggestedChange(in.SuggestedChange, run); !ok {
		return findingExtras{}, res, false
	}
	if out.verdict, res, ok = checkedVerdict(in.Verdict, run); !ok {
		return findingExtras{}, res, false
	}
	if !run.Investigation {
		out.droppedStructured = in.Provided()
		return out, Result{}, true
	}
	structured, err := in.Check()
	if err != nil {
		return findingExtras{}, invalid("%s", err), false
	}
	out.structured = structured
	return out, Result{}, true
}

func checkedVerdict(given *alerts.Verdict, run Run) (*alerts.VerdictOn, Result, bool) {
	switch {
	case run.AlertID == "" && given == nil:
		return nil, Result{}, true
	case run.AlertID == "":
		return nil, invalid("verdict applies only to a run that an alert started; leave it out here"), false
	case given == nil:
		return nil, invalid("verdict is required, because an alert started this run"), false
	}
	alert, err := db.ParseUUID(run.AlertID)
	if err != nil {
		return nil, Result{}, true
	}
	verdict, err := given.Check()
	if err != nil {
		return nil, invalid("%s", err), false
	}
	return &alerts.VerdictOn{AlertID: alert, Verdict: verdict}, Result{}, true
}

func existingCited(refs []existingRef, run Run) ([]answers.ExistingItem, Result, bool) {
	if len(refs) == 0 {
		return nil, Result{}, true
	}
	if run.Mode != ModeCreate {
		return nil, invalid("existing applies only to a request on Home that builds a new dashboard; leave it out here"), false
	}
	if len(refs) > answers.MaxExisting {
		return nil, invalid("existing takes at most %d items", answers.MaxExisting), false
	}
	var out []answers.ExistingItem
	for _, ref := range refs {
		at := slices.IndexFunc(run.Existing, func(m ExistingMatch) bool { return m.Kind == ref.Kind && m.ID == ref.ID })
		if at < 0 {
			return nil, invalid("existing names %s %s, which find_existing did not list in this run; cite only what it listed", clip(ref.Kind, maxStepNameBytes), clip(ref.ID, maxStepNameBytes)), false
		}
		if slices.ContainsFunc(out, func(i answers.ExistingItem) bool { return string(i.Kind) == ref.Kind && i.ID == ref.ID }) {
			continue
		}
		m := run.Existing[at]
		out = append(out, answers.ExistingItem{Kind: search.Kind(m.Kind), ID: m.ID, Grade: search.Grade(m.Grade), Why: m.Why})
	}
	return out, Result{}, true
}

func usedThreads(raw []string, run Run) ([]pgtype.UUID, Result, bool) {
	switch {
	case len(raw) > answers.MaxThreads:
		return nil, invalid("threads takes at most %d ids", answers.MaxThreads), false
	case len(raw) > 0 && run.ChatID == "":
		return nil, invalid("threads applies only to an answer in a chat; leave it out here"), false
	}
	ids := make([]pgtype.UUID, 0, len(raw))
	for _, text := range raw {
		id, err := db.ParseUUID(text)
		if err != nil {
			return nil, invalid("threads takes the ids of threads in this chat"), false
		}
		if !slices.Contains(ids, id) {
			ids = append(ids, id)
		}
	}
	return ids, Result{}, true
}

func suggestedChange(raw string, run Run) (string, Result, bool) {
	text := strings.TrimSpace(raw)
	switch {
	case text == "":
		return "", Result{}, true
	case run.Mode != ModeInvestigate || run.DashboardID == "":
		return "", invalid("suggested_change applies only to a question about a dashboard; leave it out here"), false
	case utf8.RuneCountInString(text) > maxSuggestedChangeRunes:
		return "", invalid("suggested_change takes at most %d characters; describe the change in one sentence", maxSuggestedChangeRunes), false
	case strings.ContainsFunc(text, unicode.IsControl):
		return "", invalid("suggested_change is one plain sentence with no line breaks"), false
	}
	return text, Result{}, true
}

var (
	suggestedChangeLabel = regexp.MustCompile(`(?i)^ {0,3}[*_]{0,3}(?:suggested changes?|suggested_change)[*_]{0,3}\s*:`)
	codeFence            = regexp.MustCompile("^ {0,3}(```+|~~~+)")
)

func markdownWithoutSuggestedChange(markdown, suggested string) string {
	if suggested == "" {
		return markdown
	}
	return withoutSuggestedChange(markdown)
}

func withoutSuggestedChange(markdown string) string {
	lines := strings.Split(markdown, "\n")
	cut, fence := -1, ""
	for i, line := range lines {
		if m := codeFence.FindStringSubmatch(line); m != nil {
			switch {
			case fence == "":
				fence = m[1][:1]
			case strings.HasPrefix(m[1], fence):
				fence = ""
			}
			continue
		}
		if fence == "" && suggestedChangeLabel.MatchString(line) {
			cut = i
		}
	}
	if cut < 0 {
		return markdown
	}
	kept := lines[:cut]
	for len(kept) > 0 && strings.TrimSpace(kept[len(kept)-1]) == "" {
		kept = kept[:len(kept)-1]
	}
	if len(kept) == 0 {
		return markdown
	}
	return strings.Join(kept, "\n")
}

func (r *Registry) checkFinding(ctx context.Context, principal auth.Principal, in findingInput, defaultFrom, defaultTo time.Time, title string) (answers.SaveInput, Result, bool, error) {
	markdown, res, ok := findingMarkdown(in.Markdown, ReadsRefused(ctx), UncheckedReads(ctx))
	if !ok {
		return answers.SaveInput{}, res, false, nil
	}
	if len(in.Evidence) > answers.MaxEvidence {
		return answers.SaveInput{}, invalid("evidence takes at most %d panels", answers.MaxEvidence), false, nil
	}
	now := Now(ctx)
	from, to, res, ok := findingWindow(in, defaultFrom, defaultTo, now)
	if !ok {
		return answers.SaveInput{}, res, false, nil
	}
	save := answers.SaveInput{Title: title, Markdown: markdown, From: from, To: to}
	evidence, windows, res, ok := evidenceWindows(in.Evidence, from, to, now)
	if !ok {
		return answers.SaveInput{}, res, false, nil
	}
	save.Windows = windows
	if len(evidence) > 0 {
		d, res, ok, err := r.evidenceDashboard(ctx, principal, save, evidence, now)
		if err != nil || !ok {
			return answers.SaveInput{}, res, false, err
		}
		save.Evidence = d.Panels
	}
	save, res, ok, err := withClaims(save, in.Claims)
	if err != nil || !ok {
		return answers.SaveInput{}, res, false, err
	}
	return withCoverage(ctx, save, in)
}

func withCoverage(ctx context.Context, save answers.SaveInput, in findingInput) (answers.SaveInput, Result, bool, error) {
	coverage, err := answers.CheckCoverage(in.Checked, in.NotChecked)
	if err != nil {
		return answers.SaveInput{}, invalid("%s", err), false, nil
	}
	save.Coverage = coverage.WithUnfinished(unfinishedReads(UncheckedReads(ctx)))
	save.Coverage.ReadsRefused = ReadsRefused(ctx)
	return save, Result{}, true, nil
}

var unfinishedReasons = map[string]string{
	string(queryproxy.CodeQueryTimeout):    answers.NotCheckedTimedOut,
	string(queryproxy.CodeDatasourceDown):  answers.NotCheckedUnreachable,
	string(queryproxy.CodeTooManyRequests): answers.NotCheckedTimedOut,
}

func unfinishedReads(unchecked []Unchecked) []answers.NotChecked {
	out := make([]answers.NotChecked, 0, len(unchecked))
	for _, u := range unchecked {
		reason := cmp.Or(unfinishedReasons[u.Code], answers.NotCheckedUnreachable)
		out = append(out, answers.NotChecked{Name: u.Datasource, Datasource: u.Datasource, Reason: reason, Note: cmp.Or(uncheckedReasons[u.Code], "a read failed")})
	}
	return out
}

func withClaims(save answers.SaveInput, raw []answers.ClaimInput) (answers.SaveInput, Result, bool, error) {
	claims, err := answers.CheckClaims(raw)
	if err == nil {
		save.Claims = claims
		err = save.CheckEvidenceRefs()
	}
	if err != nil {
		return answers.SaveInput{}, invalid("%s", err), false, nil
	}
	return save, Result{}, true, nil
}

func readsCaveat(refused int) string {
	if refused == 0 {
		return ""
	}
	return fmt.Sprintf("\n\n_Reading stopped early: %s refused because the run was to answer with what it had, so the counts above may be partial. Ask again about the part that matters to read it fully._", plural(refused, "read was", "reads were"))
}

var uncheckedReasons = map[string]string{
	string(queryproxy.CodeQueryTimeout):    "a read timed out",
	string(queryproxy.CodeDatasourceDown):  "the datasource did not answer",
	string(queryproxy.CodeTooManyRequests): "the server was too busy to ask it",
}

func uncheckedCaveat(unchecked []Unchecked) string {
	if len(unchecked) == 0 {
		return ""
	}
	parts := make([]string, len(unchecked))
	for i, u := range unchecked {
		parts[i] = fmt.Sprintf("%s (%s)", clip(u.Datasource, maxStepNameBytes), cmp.Or(uncheckedReasons[u.Code], "a read failed"))
	}
	return "\n\n_Could not check " + strings.Join(parts, ", ") + ": those reads did not finish, so this answer does not show that their data is missing._"
}

func findingMarkdown(raw string, refused int, unchecked []Unchecked) (string, Result, bool) {
	markdown := strings.TrimSpace(raw)
	if markdown == "" {
		return "", invalid("markdown is required"), false
	}
	caveat := readsCaveat(refused) + uncheckedCaveat(unchecked)
	maxWords := answers.MaxWords - answers.Words(caveat)
	maxRunes := answers.MaxMarkdownRunes - utf8.RuneCountInString(caveat)
	if n := answers.Words(markdown); n > maxWords {
		res := toolError(CodeFindingTooLong, fmt.Sprintf("the finding is %d words and the limit is %d; shorten the text by %s, keeping every figure the question asks for", n, maxWords, plural(n-maxWords, "word", "words")))
		res.Step = fmt.Sprintf("Finding was %d words, over the %d word limit; the agent must shorten it", n, maxWords)
		return "", res, false
	}
	switch _, textErr := revisions.CheckPrompt("markdown", markdown); {
	case utf8.RuneCountInString(markdown) > maxRunes:
		return "", invalid("markdown must be at most %d characters", maxRunes), false
	case textErr != nil:
		return "", invalid("%s", textErr), false
	case containsHTML(markdown):
		return "", invalid("markdown must be plain Markdown without HTML"), false
	}
	return markdown + caveat, Result{}, true
}

func findingWindow(in findingInput, defaultFrom, defaultTo, now time.Time) (time.Time, time.Time, Result, bool) {
	switch {
	case (in.From == "") != (in.To == ""):
		return time.Time{}, time.Time{}, invalid("from and to go together"), false
	case in.From == "":
		return defaultFrom, defaultTo, Result{}, true
	}
	window, res, ok := resolveRange("", in.From, in.To, now)
	return window.From, window.To, res, ok
}

func evidenceWindows(evidence []json.RawMessage, from, to, now time.Time) ([]json.RawMessage, map[string]answers.Window, Result, bool) {
	out := slices.Clone(evidence)
	var windows map[string]answers.Window
	for i, raw := range evidence {
		var panel map[string]json.RawMessage
		if json.Unmarshal(raw, &panel) != nil || (panel["from"] == nil && panel["to"] == nil) {
			continue
		}
		var own struct {
			From string `json:"from"`
			To   string `json:"to"`
		}
		if err := json.Unmarshal(raw, &own); err != nil {
			return nil, nil, invalid("evidence[%d].from and to must be time strings", i), false
		}
		if (own.From == "") != (own.To == "") {
			return nil, nil, invalid("evidence[%d].from and to go together", i), false
		}
		delete(panel, "from")
		delete(panel, "to")
		stripped, err := json.Marshal(panel)
		if err != nil {
			return nil, nil, invalid("evidence[%d] must be a JSON object", i), false
		}
		out[i] = stripped
		if own.From == "" {
			continue
		}
		window, res, ok := resolveRange(fmt.Sprintf("evidence[%d].", i), own.From, own.To, now)
		if !ok {
			return nil, nil, res, false
		}
		if window.From.Equal(from) && window.To.Equal(to) {
			continue
		}
		if windows == nil {
			windows = map[string]answers.Window{}
		}
		windows[fmt.Sprintf("evidence-%d", i+1)] = answers.Window{From: window.From.UTC(), To: window.To.UTC()}
	}
	return out, windows, Result{}, true
}

func (r *Registry) evidenceDashboard(ctx context.Context, principal auth.Principal, save answers.SaveInput, evidence []json.RawMessage, now time.Time) (*spec.Dashboard, Result, bool, error) {
	return r.evidenceDashboardWith(ctx, principal, save, evidence, nil, false, now)
}

func (r *Registry) evidenceDashboardWith(ctx context.Context, principal auth.Principal, save answers.SaveInput, evidence []json.RawMessage, variables []spec.Variable, takesVariables bool, now time.Time) (*spec.Dashboard, Result, bool, error) {
	ids := make([]string, len(evidence))
	for i, raw := range evidence {
		if res, ok := evidencePanelAllowed(i, raw); !ok {
			return nil, res, false, nil
		}
		ids[i] = fmt.Sprintf("evidence-%d", i+1)
	}
	d, err := answers.EvidenceSpecWith(save.Title, save.From, save.To, evidence, variables)
	var invalidSpec *spec.ValidationError
	switch {
	case errors.As(err, &invalidSpec):
		if name, ok := observations.MissingVariable(invalidSpec.Issues); ok && takesVariables {
			return nil, toolError(observations.CodeVariableMissing, fmt.Sprintf("the panel uses the variable %q and no value was given for it; send its values in variables", name)), false, nil
		}
		return nil, suggestionRejected(invalidSpec.Issues), false, nil
	case err != nil:
		return nil, Result{}, false, err
	}
	if issues := importOnlyIssues(d, nil); len(issues) > 0 {
		return nil, suggestionRejected(issues), false, nil
	}
	for _, e := range d.DataPanels() {
		for _, uid := range panelDatasources(*e.Panel) {
			if res, refused := datasourceScopeRefusal(ctx, uid); refused {
				return nil, res, false, nil
			}
		}
	}
	issues, err := r.checkEvidence(ctx, principal, d, save.Windows, ids, now)
	if err != nil {
		return nil, Result{}, false, err
	}
	if len(issues) > 0 {
		return nil, evidenceRejected(issues, evidencePanelPointers(d)), false, nil
	}
	return d, Result{}, true, nil
}

func (r *Registry) checkEvidence(ctx context.Context, principal auth.Principal, d *spec.Dashboard, windows map[string]answers.Window, ids []string, now time.Time) ([]spec.Issue, error) {
	groups := map[answers.Window][]string{}
	var order []answers.Window
	var shared []string
	for _, id := range ids {
		if w, own := windows[id]; own {
			if groups[w] == nil {
				order = append(order, w)
			}
			groups[w] = append(groups[w], id)
		} else {
			shared = append(shared, id)
		}
	}
	user := queryproxy.UserFor(principal)
	issues, err := r.deps.Runner.CheckPanels(ctx, d, now, user, shared)
	if err != nil {
		return nil, err
	}
	for _, w := range order {
		inWindow := *d
		inWindow.Time = w.Range()
		more, err := r.deps.Runner.CheckPanels(ctx, &inWindow, now, user, groups[w])
		if err != nil {
			return nil, err
		}
		issues = append(issues, more...)
	}
	return issues, nil
}

func evidencePanelPointers(d *spec.Dashboard) map[string]string {
	pointers := map[string]string{}
	for _, e := range d.DataPanels() {
		pointers[e.Pointer] = e.Panel.ID
	}
	return pointers
}

func evidenceRejected(issues []spec.Issue, pointers map[string]string) Result {
	out := rejectionOf(issues, pointers)
	out.Message = evidenceRepairMessage(issues)
	return failure("Evidence rejected: "+plural(len(issues), "issue", "issues")+issueCodes(issues), out)
}

func evidenceRepairMessage(issues []spec.Issue) string {
	lead := "evidence-N is the Nth panel you sent. "
	if allTransient(issues) {
		return lead + "A datasource did not answer in time; that is not a fault in the panels. Send the call again without the panels in failing_panels and say in the text that their data was not read."
	}
	return lead + repairLead + " " + repairQuery + " Or leave a panel out and say in the text what you could not check."
}

func allTransient(issues []spec.Issue) bool {
	return len(issues) > 0 && !slices.ContainsFunc(issues, func(i spec.Issue) bool { return !CouldNotCheck(string(i.Code)) })
}

func evidencePanelAllowed(i int, raw json.RawMessage) (Result, bool) {
	if len(raw) > spec.MaxSuggestedPanelBytes {
		return toolError(codeTooLarge, fmt.Sprintf("evidence[%d] is %d bytes, over the %d byte limit", i, len(raw), spec.MaxSuggestedPanelBytes)), false
	}
	var head struct {
		Type spec.PanelType `json:"type"`
	}
	if err := json.Unmarshal(raw, &head); err != nil {
		return invalid("evidence[%d] must be a JSON object", i), false
	}
	if !head.Type.IsData() {
		kind := string(head.Type)
		if kind == "" {
			kind = "a panel without a type"
		}
		return invalid("evidence[%d] must be a data panel with queries, not %s", i, kind), false
	}
	return Result{}, true
}

func optionalUUID(raw string) (pgtype.UUID, error) {
	if raw == "" {
		return pgtype.UUID{}, nil
	}
	return db.ParseUUID(raw)
}
