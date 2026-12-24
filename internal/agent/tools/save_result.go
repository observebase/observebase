package tools

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/observebase/observebase/internal/auth"
	"github.com/observebase/observebase/internal/datasource"
	"github.com/observebase/observebase/internal/db"
	"github.com/observebase/observebase/internal/logattrs"
	"github.com/observebase/observebase/internal/runresults"
	"github.com/observebase/observebase/internal/signals"
)

const (
	nameSaveResult = "save_result"

	codeTooManyResults = "too_many_results"

	stepSavedResult = "Saved a result card"

	maxRememberedQuestion = 2000
	maxCaption            = 120

	descSaveResult = "Run one query on one source and save its result as a card in the chat. The server runs the query as the user who asked, in that source's language, and builds the card from what comes back: the counts, a histogram, patterns and lines for logs, the traces for traces, the series for metrics. You send only the query, its source and its range, and at most a one-line caption; you cannot write the card's numbers. An empty result is saved as an empty card. A search run saves one card for each source and ends once it has saved them, with no prose answer. In an ask or an investigation, save a query your answer cites, at most 2 per run."

	schemaSaveResult = `{"type":"object","properties":{` +
		`"signal":{"type":"string","enum":["logs","traces","metrics"]},` +
		`"datasource":{"type":"string","description":"The uid of the source the query runs on; it must hold the signal."},` +
		`"language":{"type":"string","enum":["logql","lucene","kql","sql","traceql","tags","promql"],"description":"The source's query language: Loki logql, Elasticsearch and OpenSearch lucene, kql or sql, ClickHouse sql, Tempo traceql, Jaeger tags, Prometheus promql."},` +
		`"query":{"type":"string","maxLength":4000},` +
		`"from":{"type":"string","description":"Start of the range the query runs over: now-1h or an RFC 3339 time."},` +
		`"to":{"type":"string","description":"End of the range: now or an RFC 3339 time."},` +
		`"caption":{"type":"string","maxLength":120,"description":"Optional one line shown beside the counts."}` +
		`},"required":["signal","datasource","language","query","from","to"],"additionalProperties":false}`
)

var errResultsNotConfigured = errors.New("result cards are not configured")

type RecentSearches interface {
	RecordSearch(ctx context.Context, by auth.Principal, search signals.RecentSearch) error
}

func init() { registerEntries((*Registry).saveResultEntries) }

func (r *Registry) saveResultEntries() []entry {
	return []entry{
		{Tool{Name: nameSaveResult, Description: descSaveResult, InputSchema: json.RawMessage(schemaSaveResult), AgentOnly: true, Answers: true, MinRole: auth.RoleViewer}, r.saveResult},
	}
}

type saveResultOut struct {
	Signal     string `json:"signal"`
	Datasource string `json:"datasource"`
	From       string `json:"from"`
	To         string `json:"to"`
	Summary    string `json:"summary"`
}

func (run Run) mayHoldResults() bool {
	return run.Mode == ModeInvestigate
}

func (run Run) resultLimits() runresults.Limits {
	if run.Search {
		return runresults.Limits{Max: runresults.MaxSearchPerRun, OnePerSource: true}
	}
	return runresults.Limits{Max: runresults.MaxCitedPerRun}
}

type resultRequest struct {
	inst    datasource.Instance
	signal  string
	lang    string
	query   string
	caption string
	rng     datasource.TimeRange
}

func (r *Registry) resultRequestOf(ctx context.Context, input json.RawMessage) (resultRequest, Result, bool) {
	var in struct {
		Signal     string `json:"signal"`
		Datasource string `json:"datasource"`
		Language   string `json:"language"`
		Query      string `json:"query"`
		From       string `json:"from"`
		To         string `json:"to"`
		Caption    string `json:"caption"`
	}
	if res, ok := decodeInput(input, &in); !ok {
		return resultRequest{}, res, false
	}
	if !slices.Contains(runresults.Signals(), in.Signal) {
		return resultRequest{}, invalid("signal must be one of %s", strings.Join(runresults.Signals(), ", ")), false
	}
	caption := strings.Join(strings.Fields(in.Caption), " ")
	if res, ok := checkLength("caption", caption, maxCaption); !ok {
		return resultRequest{}, res, false
	}
	inst, res, ok := r.instance(ctx, in.Datasource)
	if !ok {
		return resultRequest{}, res, false
	}
	if res, ok := checkCardSource(inst, in.Signal, in.Language); !ok {
		return resultRequest{}, res, false
	}
	if res, ok := checkQueryText(in.Query); !ok {
		return resultRequest{}, res, false
	}
	rng, res, ok := resolveRunRange(ctx, in.From, in.To)
	if !ok {
		return resultRequest{}, res, false
	}
	if rng.From.After(Now(ctx)) {
		return resultRequest{}, invalid("from is in the future; a card reads a range that has started"), false
	}
	return resultRequest{inst: inst, signal: in.Signal, lang: in.Language, query: in.Query, caption: caption, rng: rng}, Result{}, true
}

func (r *Registry) saveResult(ctx context.Context, input json.RawMessage) (Result, error) {
	if r.deps.Results == nil {
		return Result{}, errResultsNotConfigured
	}
	run, inRun := RunFrom(ctx)
	if !inRun || run.RequestID == "" || !run.mayHoldResults() {
		return toolError(codeNotInThisRun, "save_result works in a search, an ask about a dashboard or an observation, or an investigation"), nil
	}
	req, res, ok := r.resultRequestOf(ctx, input)
	if !ok {
		return res, nil
	}
	runID, err := db.ParseUUID(run.RequestID)
	if err != nil {
		return Result{}, err
	}
	read, res, ok, err := r.readCard(ctx, req.inst, req.signal, req.query, req.rng)
	if !ok || err != nil {
		return res, err
	}
	snapshot, err := json.Marshal(read.snapshot)
	if err != nil {
		return Result{}, fmt.Errorf("encode a result snapshot: %w", err)
	}
	card := runresults.Body{
		Signal: req.signal, DatasourceUID: req.inst.UID, Language: req.lang, Query: req.query,
		From: req.rng.From.UTC().Format(time.RFC3339), To: req.rng.To.UTC().Format(time.RFC3339), Summary: summaryOf(read.counts, req.caption), Snapshot: snapshot,
	}
	saved, err := r.deps.Results.Save(ctx, runID, run.ClaimEpoch, run.resultLimits(), card)
	if err != nil {
		return resultRefusal(err, req.inst.UID)
	}
	r.rememberSearch(ctx, run, saved, req.rng.From, req.rng.To)
	return success(stepSavedResult+" from "+read.counts, saveResultOut{Signal: saved.Signal, Datasource: saved.DatasourceUID, From: saved.From, To: saved.To, Summary: saved.Summary}), nil
}

func resultRefusal(err error, uid string) (Result, error) {
	var refused *runresults.Invalid
	switch {
	case errors.As(err, &refused):
		return invalid("%s", refused.Message), nil
	case errors.Is(err, runresults.ErrTooLarge):
		return toolError(codeTooLarge, err.Error()), nil
	case errors.Is(err, runresults.ErrSource):
		return invalid("a search saves one card for each source, and this run already saved one for %s", uid), nil
	case errors.Is(err, runresults.ErrLimit):
		return toolError(codeTooManyResults, err.Error()), nil
	case errors.Is(err, runresults.ErrRunLost):
		return toolError(codeNotInThisRun, err.Error()), nil
	}
	return Result{}, err
}

func summaryOf(counts, caption string) string {
	if caption == "" {
		return counts
	}
	return counts + " - " + caption
}

func (r *Registry) rememberSearch(ctx context.Context, run Run, card runresults.Body, from, to time.Time) {
	if r.deps.RecentSearches == nil {
		return
	}
	principal, _ := auth.FromContext(ctx)
	err := r.deps.RecentSearches.RecordSearch(ctx, principal, signals.RecentSearch{
		Signal: card.Signal, DatasourceUID: card.DatasourceUID, Language: card.Language, Query: card.Query,
		Question: cutAtRune(run.Prompt, maxRememberedQuestion), From: &from, To: &to, ConversationID: run.ChatID,
	})
	if err != nil && !errors.Is(err, signals.ErrNotAUser) && !errors.Is(err, signals.ErrNoSource) && r.deps.Logger != nil {
		r.deps.Logger.WarnContext(ctx, "record a recent search", logattrs.Failure("recent_search_not_recorded", err)...)
	}
}

func cutAtRune(s string, maxBytes int) string {
	if len(s) <= maxBytes {
		return s
	}
	cut := maxBytes
	for cut > 0 && !utf8.RuneStart(s[cut]) {
		cut--
	}
	return s[:cut]
}
