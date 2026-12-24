package cli

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/url"
	"strings"
	"time"
)

const (
	draftFailed       = "failed"
	cancelDraftWithin = 3 * time.Second
)

type draftJob struct {
	ID      string          `json:"id"`
	State   string          `json:"state"`
	Query   json.RawMessage `json:"query"`
	Agent   json.RawMessage `json:"agent"`
	Failure json.RawMessage `json:"failure"`
}

const (
	signalLogs    = "logs"
	signalTraces  = "traces"
	signalMetrics = "metrics"
)

type draftRequest struct {
	Question string `json:"question"`
	From     string `json:"from"`
	To       string `json:"to"`
	Signal   string `json:"signal"`
}

type draftAnswer struct {
	Query        string        `json:"query"`
	Language     string        `json:"language"`
	TraceFilters *traceFilters `json:"trace_filters"`
	Explanation  string        `json:"explanation"`
	Warnings     []string      `json:"warnings"`
}

func draftQuery(ctx context.Context, c *client, uid, signal, question, from, to string) (draftAnswer, error) {
	job, err := draft(ctx, c, "datasources/"+url.PathEscape(uid)+"/draft-query", draftRequest{Question: question, From: from, To: to, Signal: signal})
	if err != nil {
		return draftAnswer{}, err
	}
	return decode[draftAnswer](job.Query)
}

func draft(ctx context.Context, c *client, path string, payload any) (draftJob, error) {
	data, err := c.post(ctx, path, payload)
	if err != nil {
		return draftJob{}, err
	}
	asked, err := decode[draftJob](data)
	if err != nil {
		return draftJob{}, err
	}
	job, err := waitForDraft(ctx, c, asked.ID)
	if err != nil {
		cancelDraft(ctx, c, asked.ID)
		return draftJob{}, err
	}
	switch job.State {
	case draftFailed:
		return draftJob{}, decodeAPIError(http.StatusUnprocessableEntity, job.Failure)
	case runCanceled:
		return draftJob{}, errors.New("the draft was canceled")
	}
	return job, nil
}

func waitForDraft(ctx context.Context, c *client, id string) (draftJob, error) {
	ticker := time.NewTicker(pollInterval)
	defer ticker.Stop()
	failures := 0
	for {
		data, err := c.get(ctx, "drafts/"+url.PathEscape(id), nil)
		switch {
		case err == nil:
			failures = 0
			job, err := decode[draftJob](data)
			if err != nil || !runInFlight(job.State) {
				return job, err
			}
		case !isTransient(err) || failures == maxPollFailures-1:
			return draftJob{}, err
		default:
			failures++
		}
		select {
		case <-ctx.Done():
			return draftJob{}, errInterrupted
		case <-ticker.C:
		}
	}
}

func cancelDraft(gone context.Context, c *client, id string) {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(gone), cancelDraftWithin)
	defer cancel()
	_, _ = c.delete(ctx, "drafts/"+url.PathEscape(id))
}

func printDraft(out *output, answer draftAnswer) {
	if answer.TraceFilters != nil {
		out.notice("Filters: %s", filtersText(*answer.TraceFilters))
	} else {
		out.notice("Query: %s", text(answer.Query))
	}
	out.notice("%s", text(answer.Explanation))
	for _, warning := range answer.Warnings {
		out.notice("Warning: %s", text(warning))
	}
}

func filtersText(f traceFilters) string {
	var parts []string
	for _, pair := range [][2]string{{"service", f.Service}, {"span", f.Span}, {"min", f.Min}, {"max", f.Max}} {
		if pair[1] != "" {
			parts = append(parts, pair[0]+"="+text(pair[1]))
		}
	}
	if f.Errors {
		parts = append(parts, "errors")
	}
	return strings.Join(parts, " ")
}

func askUsage(command, needs string, args []string, ask string, dryRun bool) error {
	switch {
	case ask == "" && dryRun:
		return usagef("--dry-run needs --ask")
	case ask == "" && len(args) == 0:
		return usagef("%s needs %s or --ask", command, needs)
	case ask != "" && len(args) > 0:
		return usagef("give %s or --ask, not both", needs)
	}
	return nil
}
