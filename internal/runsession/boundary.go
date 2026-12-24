package runsession

import (
	"context"
	"encoding/json"
	"errors"
	"regexp"
	"slices"
	"time"

	"github.com/google/uuid"

	"github.com/observebase/observebase/internal/agent/tools"
	"github.com/observebase/observebase/internal/claims"
	"github.com/observebase/observebase/internal/datasource"
	"github.com/observebase/observebase/internal/revisions"
)

const (
	codeRunEnded    = "run_ended"
	messageRunEnded = "this run has ended"

	stepLedgerUnchanged = "Hypotheses unchanged"
)

type Call struct {
	Name    string
	Input   json.RawMessage
	Turn    *Turn
	Hints   *Hints
	CodeRun string
}

type Hints struct {
	Sweep bool   `json:"sweep"`
	Step  string `json:"step"`
}

type RunMeta struct {
	Settled *SettledKind         `json:"settled"`
	Build   *tools.BuildProgress `json:"build"`
	Call    *CallMeta            `json:"call,omitempty"`
}

type CallMeta struct {
	Edits      *CallEdits     `json:"edits"`
	Refusal    *string        `json:"refusal"`
	Unchecked  *string        `json:"unchecked"`
	Discovered *CallDiscovery `json:"discovered"`
	Ranges     []CallRange    `json:"ranges"`
}

type CallEdits struct {
	Panels   []string `json:"panels"`
	Added    []string `json:"added"`
	Deleted  []string `json:"deleted"`
	Settings bool     `json:"settings"`
}

type CallDiscovery struct {
	Datasource string   `json:"datasource"`
	Of         string   `json:"of"`
	Names      []string `json:"names"`
}

type CallRange struct {
	From time.Time `json:"from"`
	To   time.Time `json:"to"`
}

func callMeta(res tools.Result, ranges []datasource.TimeRange) *CallMeta {
	meta := &CallMeta{Ranges: make([]CallRange, len(ranges))}
	for i, r := range ranges {
		meta.Ranges[i] = CallRange{From: r.From.UTC(), To: r.To.UTC()}
	}
	if e := res.Edits; len(e.Panels) > 0 || len(e.Added) > 0 || len(e.Deleted) > 0 || e.Settings {
		meta.Edits = &CallEdits{Panels: nonNil(e.Panels), Added: nonNil(e.Added), Deleted: nonNil(e.Deleted), Settings: e.Settings}
	}
	if res.Refusal != "" {
		meta.Refusal = ptr(string(res.Refusal))
	}
	if res.Unchecked != "" {
		meta.Unchecked = ptr(res.Unchecked)
	}
	if found := res.Discovered; found != nil {
		meta.Discovered = &CallDiscovery{Datasource: found.Datasource, Of: found.Of, Names: nonNil(found.Names)}
	}
	return meta
}

func nonNil[T any](s []T) []T {
	if s == nil {
		return []T{}
	}
	return s
}

type Answer struct {
	Content []byte
	Notes   []string
	IsError bool
	Meta    RunMeta
	App     []byte
}

func (a Answer) Text() string {
	text := slices.Clone(a.Content)
	for _, note := range a.Notes {
		text = append(text, "\n\n<note>"+note+"</note>"...)
	}
	return string(text)
}

type admitted struct {
	phase    string
	input    json.RawMessage
	hints    *Hints
	codeRun  string
	reserved bool
	writing  bool
	key      string
	refused  *tools.Result
}

func (a admitted) sweep() bool {
	return a.hints != nil && a.hints.Sweep
}

type dispatched struct {
	res     tools.Result
	content []byte
	err     error
	start   time.Time
	took    time.Duration
	ranges  []datasource.TimeRange
}

func (s *Service) Call(ctx context.Context, req revisions.Request, call Call, dispatch func(context.Context) (tools.Result, error)) (Answer, error) {
	var first admitted
	var scope tools.WriteScope
	err := s.with(ctx, req, func(ctx context.Context, sess *session) error {
		first = sess.admit(ctx, call)
		scope = sess.state.writeScope()
		return nil
	})
	if errors.Is(err, errRunNotRunning) {
		return endedAnswer(), nil
	}
	if err != nil {
		return Answer{}, err
	}
	done := dispatched{start: time.Now()}
	noted, readRestricted := datasource.NotingRestrictedReads(ctx)
	noted, ranges := tools.NotingRanges(noted)
	if first.refused != nil {
		done.res = *first.refused
	} else {
		done.res, done.err = dispatch(tools.WithWriteScope(noted, scope))
	}
	done.took = time.Since(done.start)
	done.ranges = ranges()
	if readRestricted() {
		if err := s.markReadRestricted(ctx, req); err != nil {
			return Answer{}, err
		}
	}
	if done.err == nil {
		done.content, done.err = json.Marshal(done.res.Content)
	}
	var answer Answer
	err = s.with(ctx, req, func(ctx context.Context, sess *session) error {
		var err error
		answer, err = sess.settle(ctx, call.Name, first, done)
		return err
	})
	switch {
	case errors.Is(err, errRunNotRunning):
		return Answer{Content: done.content, IsError: done.res.IsError, Meta: RunMeta{Settled: ptr(settledEnded), Call: callMeta(done.res, done.ranges)}}, done.err
	case err != nil:
		return Answer{}, err
	}
	if done.err == nil {
		answer.Meta.Call = callMeta(done.res, done.ranges)
	}
	return answer, done.err
}

func endedAnswer(notes ...string) Answer {
	content, _ := json.Marshal(map[string]string{"code": codeRunEnded, "message": messageRunEnded})
	return Answer{Content: content, IsError: true, Notes: notes, Meta: RunMeta{Settled: ptr(settledEnded)}}
}

func (sess *session) admit(ctx context.Context, call Call) admitted {
	if call.Turn != nil && call.Turn.Usage != nil {
		sess.state.noteModel(*call.Turn.Usage)
	}
	out := admitted{hints: call.Hints, codeRun: codeRunOf(call.CodeRun), phase: sess.state.phase(call.Name), input: call.Input}
	if !out.sweep() {
		sess.state.Counts.ToolCalls++
	}
	if tools.AddsReaction(call.Name) {
		if sess.state.Reactions >= tools.MaxRunReactions {
			refused := tools.ReactionLimitReached()
			out.refused = &refused
		} else {
			sess.state.Reactions++
			out.reserved = true
		}
	}
	if out.refused == nil && leavesATrace(call.Name) {
		key := callKey(call.Name, call.Input)
		if out.refused = sess.refuseRepeat(ctx, call, key); out.refused == nil {
			sess.state.noteCall(key)
			out.key = key
		}
	}
	if out.refused == nil && writesOutsideRun(call.Name) {
		sess.state.Writing++
		out.writing = true
	}
	return out
}

func writesOutsideRun(name string) bool {
	return tools.Phase(name) == tools.PhaseWrite && !tools.IsReaction(name)
}

func (s *State) releaseReaction(a admitted, d dispatched) {
	if a.reserved && (d.err != nil || d.res.IsError || !d.res.Reacted) {
		s.Reactions--
	}
}

func (sess *session) settle(ctx context.Context, name string, a admitted, d dispatched) (Answer, error) {
	state := &sess.state
	state.releaseReaction(a, d)
	if a.writing {
		state.Writing--
	}
	if a.key != "" {
		state.noteCallEnded(a.key, d)
	}
	if a.sweep() {
		if d.err != nil {
			return Answer{}, d.err
		}
		return Answer{Content: d.content, IsError: d.res.IsError, Meta: state.meta(false)}, nil
	}
	state.Usage.ToolMS += d.took.Milliseconds()
	step := revisions.Step{At: d.start, Phase: a.phase, Tool: name, Status: "ok", DurationMS: d.took.Milliseconds(), CodeRun: a.codeRun}
	if d.err != nil {
		step.Status, step.Message = "error", internalStep
		step.StepCall = stepCall(name, a.input, d)
		sess.record(step)
		return Answer{}, nil
	}
	if d.res.IsError {
		step.Status, step.Code = "error", refusalCode(d.content)
	}
	step.Message = state.stepMessage(name, a, d)
	step.Source = d.res.Source
	step.StepCall = stepCall(name, a.input, d)
	if !d.res.IsError {
		step.Query = d.res.Query
		sess.evidence = append(sess.evidence, d.res.Evidence...)
	}
	sess.record(step)
	sess.noteSkippedCheck(name, d)
	answer := Answer{Content: d.content, IsError: d.res.IsError}
	restarted, err := sess.settleOutcome(ctx, name, d)
	if err != nil {
		return Answer{}, err
	}
	if restarted {
		answer.Notes = append(answer.Notes, conflictNote)
	}
	if sess.ended && sess.endedBy != nil && sess.endedBy.step != "" {
		answer.Notes = append(answer.Notes, sess.endedBy.step)
	}
	answer.Meta = state.meta(restarted && !sess.ended)
	return answer, nil
}

func codeRunOf(raw string) string {
	id, err := uuid.Parse(raw)
	if err != nil || id.String() != raw {
		return ""
	}
	return raw
}

func stepCall(name string, input []byte, d dispatched) revisions.StepCall {
	if !tools.RecordsCall(name) {
		return revisions.MaskedStepCall(d.res.MaskedInput)
	}
	return revisions.NewStepCall(input, d.content)
}

var stepCode = regexp.MustCompile(`^[a-z][a-z0-9_]{1,63}$`)

func refusalCode(content []byte) string {
	var body struct {
		Code string `json:"code"`
	}
	if json.Unmarshal(content, &body) != nil || !stepCode.MatchString(body.Code) {
		return ""
	}
	return body.Code
}

func refusalMessage(content []byte) string {
	var body struct {
		Message string `json:"message"`
	}
	if json.Unmarshal(content, &body) != nil {
		return ""
	}
	return body.Message
}

func (s *State) stepMessage(name string, a admitted, d dispatched) string {
	message := name
	switch {
	case d.res.Ledger != nil && !d.res.IsError && !s.noteLedger(d.res.Ledger):
		message = stepLedgerUnchanged
	case d.res.Step != "":
		message = d.res.Step
	}
	if a.hints != nil {
		if hinted := claims.CleanText(a.hints.Step, maxMessageRunes); hinted != "" {
			return hinted
		}
	}
	return message
}

func (sess *session) settleOutcome(ctx context.Context, name string, d dispatched) (restarted bool, err error) {
	state := &sess.state
	if !isSave(name) {
		if d.res.AllTools && !d.res.IsError {
			state.AllTools = true
		}
		if d.res.Existing != nil && !d.res.IsError {
			state.ExistingChecked, state.Existing = true, mergeExisting(state.Existing, d.res.Existing.Matches)
		}
		sess.noteLapsedCheck(name, d)
		if writesOutsideRun(name) && !d.res.IsError {
			state.Wrote = true
			state.noteCreated(d.res.Created)
		}
		return false, nil
	}
	out, err := state.classifySave(name, d.res, d.content)
	if errors.Is(err, errMalformed) {
		sess.s.failure(ctx, "run session save result is malformed", string(revisions.FailureMalformedResult), err, sess.req)
		return false, sess.end(ctx, endSpec{failure: revisions.FailureMalformedResult, message: "the " + name + " tool returned an unreadable result"})
	}
	state.IssueCodes, state.Failing, state.FailingOther = nil, nil, 0
	state.RejectedFinding, state.RejectedTransient = false, false
	if out.Rejected {
		state.IssueCodes, state.Failing, state.FailingOther = out.IssueCodes, out.FailingPanels, out.FailingOther
		state.RejectedFinding, state.RejectedTransient = out.RejectedFinding, out.Transient
	}
	return sess.apply(ctx, out)
}

func (sess *session) apply(ctx context.Context, out outcome) (restarted bool, err error) {
	state := &sess.state
	switch {
	case out.Result:
		if sess.req.Search {
			state.Settled = Settled{Kind: settledResults}
		}
	case out.Finding != "":
		state.Settled = Settled{Kind: settledFinding}
	case out.Suggestion != nil:
		state.Suggestion = out.Suggestion
		state.Settled = Settled{Kind: settledSuggested}
	case out.Proposal != "":
		state.Settled = Settled{Kind: settledProposed}
	case out.Drafted:
		state.Settled = Settled{Kind: settledDrafted}
	case out.Saved != nil:
		state.Settled = Settled{Kind: settledSaved, Version: out.Saved.Version}
		state.Committed = out.Saved.DashboardID
	case out.Conflict:
		return sess.resolveConflict(ctx)
	case out.NotFound:
		return false, sess.end(ctx, endSpec{failure: revisions.FailureNotFound})
	case out.Built:
		sess.refreshBuild(ctx)
	}
	return false, nil
}

func isSave(name string) bool {
	return tools.Phase(name) == tools.PhaseSave
}

func mergeExisting(have, found []tools.ExistingMatch) []tools.ExistingMatch {
	out := slices.Clone(have)
	for _, m := range found {
		i := slices.IndexFunc(out, func(h tools.ExistingMatch) bool { return h.Kind == m.Kind && h.ID == m.ID })
		if i < 0 {
			out = append(out, m)
		} else {
			out[i] = m
		}
	}
	return out
}

const stepCheckLapsed = "Could not check what already exists: "

func (sess *session) noteLapsedCheck(name string, d dispatched) {
	code := refusalCode(d.content)
	if !d.res.IsError || sess.state.ExistingChecked || !tools.ExistingCheckLapsed(name, code) {
		return
	}
	reason := "the check could not run"
	if message := refusalMessage(d.content); message != "" && code != tools.FailureToolFailed {
		reason = message
	}
	sess.state.ExistingChecked = true
	sess.record(revisions.Step{At: time.Now(), Phase: sess.state.phase(name), Tool: name, Status: "error", Code: code, Message: stepCheckLapsed + reason})
}

const stepBuiltWithoutCheck = "Built without checking what already exists, as the requester chose"

func (sess *session) noteSkippedCheck(name string, d dispatched) {
	state := &sess.state
	if !sess.req.BuildNew || state.ExistingChecked || state.SkippedCheck || d.res.IsError || !tools.CreatesNew(name) {
		return
	}
	state.SkippedCheck = true
	sess.record(revisions.Step{At: time.Now(), Phase: tools.PhaseSave, Tool: name, Status: "ok", Message: stepBuiltWithoutCheck})
}
