package revisions

import (
	"fmt"
	"slices"
	"strings"
)

const (
	maxRejectionsInRow    = 3
	maxFailingPanelsShown = 5

	messageNoDashboard  = "the model finished without saving a dashboard"
	messageNoProposal   = "the model finished without proposing a panel"
	messageNoFindingRun = "the model finished without saving an answer"

	OutputLimitSuffix = " after reaching max tokens"
)

var failureMessages = map[FailureCode]string{
	FailureCallTimeout:        "the model did not answer in time",
	FailureRateLimited:        "the model provider is rate limiting requests",
	FailureProviderAuth:       "the model provider refused the server's API key; it may have expired or been revoked",
	FailureProviderError:      "the model provider returned an error",
	FailureRefused:            "the model declined the request",
	FailureNoFixture:          "model call failed: no replay fixture",
	FailureInternal:           "the agent run failed",
	FailureConflict:           "the dashboard changed twice while the agent was revising it",
	FailureNotFound:           "the dashboard no longer exists",
	FailureNoProgress:         "the agent stopped making progress",
	FailureNothingNew:         "the run ended because its last reads found nothing new",
	FailureBudgetExhausted:    "the run reached the server's cost limit",
	FailureModelCallLimit:     "the run reached its limit of model calls",
	FailureDailySpendLimit:    "the agent reached the server's daily spend limit, so the run did not start; it starts again after midnight UTC",
	FailureDailySpendUnread:   "the server could not check today's agent limits, so the run did not start; try again",
	FailureDailyRunLimit:      "the limit of agent runs for the day is reached, so the run did not start; ask again after midnight UTC",
	FailureRestrictedAnswer:   "the run read data only Admins can read, so what it saved cannot go where users who are not Admins read",
	FailureCallCeiling:        "the investigation used every model call of its budget without saving an answer",
	FailureA2AAuthRequired:    "the A2A agent asked for credentials this server cannot give it",
	FailureQuestionUnanswered: NobodyAnsweredMessage,
	FailureDraftConflict:      "someone saved a version that conflicts with your unsaved changes; save or discard them first",
}

func noResultMessage(source Source) string {
	switch source {
	case SourceSuggest:
		return messageNoProposal
	case SourceInvestigate:
		return messageNoFindingRun
	}
	return messageNoDashboard
}

func FailureMessage(code FailureCode, source Source) string {
	switch code {
	case FailureNoToolCall:
		return noResultMessage(source)
	case FailureNoFinding:
		return messageNoFindingRun
	case FailureOutputLimit:
		return noResultMessage(source) + OutputLimitSuffix
	case FailureValidationExhausted:
		if source == SourceInvestigate {
			return fmt.Sprintf("the answer was rejected in %d saves in a row", maxRejectionsInRow)
		}
		if source == SourceSuggest {
			return fmt.Sprintf("the proposed panel still failed validation after %d rejected saves in a row", maxRejectionsInRow)
		}
		return fmt.Sprintf("the dashboard still failed validation after %d rejected saves in a row", maxRejectionsInRow)
	}
	return failureMessages[code]
}

type Rejection struct {
	Finding   bool
	Transient bool
	Panels    []string
	Other     int
	Codes     []string
}

func ValidationExhaustedMessage(source Source, r Rejection) string {
	if r.Finding || source == SourceInvestigate {
		return findingRejectedMessage(r)
	}
	return FailureMessage(FailureValidationExhausted, source) + FailingPanelsSuffix(r.Panels, r.Other) + IssuesSuffix(r.Codes)
}

func findingRejectedMessage(r Rejection) string {
	message := fmt.Sprintf("the answer was rejected in %d saves in a row", maxRejectionsInRow)
	if total := len(r.Panels) + r.Other; total > 0 {
		shown := r.Panels[:min(len(r.Panels), maxFailingPanelsShown)]
		message += "; its evidence that failed: " + strings.Join(shown, ", ")
		if more := total - len(shown); more > 0 {
			message += fmt.Sprintf(" and %d more", more)
		}
	}
	message += IssuesSuffix(r.Codes)
	if r.Transient {
		message += "; a datasource did not answer in time, so ask again when it is healthy"
	}
	return message
}

func FailingPanelsSuffix(ids []string, other int) string {
	total := len(ids) + other
	if total == 0 {
		return ""
	}
	shown := ids[:min(len(ids), maxFailingPanelsShown)]
	suffix := "; still failing: " + strings.Join(shown, ", ")
	if more := total - len(shown); more > 0 && len(shown) > 0 {
		suffix += fmt.Sprintf(" and %d more", more)
	} else if more > 0 {
		suffix += fmt.Sprintf("%d more", more)
	}
	if total > 1 {
		suffix += "; ask the agent to fix them one panel at a time"
	}
	return suffix
}

func IssuesSuffix(codes []string) string {
	if len(codes) == 0 {
		return ""
	}
	phrases := make([]string, 0, len(codes))
	for _, code := range codes {
		if phrase := issuePhrase(code); !slices.Contains(phrases, phrase) {
			phrases = append(phrases, phrase)
		}
	}
	return " (last issues: " + strings.Join(phrases, ", ") + ")"
}

var issuePhrases = map[string]string{
	"schema":                 "it did not match the required format",
	"malformed_json":         "it was not valid JSON",
	"too_large":              "it was too large",
	"finding_too_long":       "it was too long",
	"query_invalid":          "a query was not valid",
	"query_empty":            "a query returned no data",
	"query_timeout":          "a query timed out",
	"query_forbidden":        "a query was not allowed",
	"limit_exceeded":         "a query returned too much",
	"datasource_unavailable": "a datasource was down",
	"unknown_datasource":     "it named a datasource that does not exist",
	"unknown_variable":       "it used a variable that does not exist",
	"duplicate_panel_id":     "two panels shared an id",
	"grid_overlap":           "panels overlapped",
	"grid_overflow":          "a panel was outside the grid",
	"invalid_reference":      "it pointed at something that does not exist",
	"time_range_in_future":   "a time range ended in the future",
	"time_range_too_long":    "a time range was too long",
}

const unknownIssuePhrase = "it was refused"

func issuePhrase(code string) string {
	if phrase, ok := issuePhrases[code]; ok {
		return phrase
	}
	return unknownIssuePhrase
}
