package tools

import (
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/observebase/observebase/internal/actor"
	"github.com/observebase/observebase/internal/anchor"
	"github.com/observebase/observebase/internal/answers"
	"github.com/observebase/observebase/internal/conversations"
	"github.com/observebase/observebase/internal/dashboards"
	"github.com/observebase/observebase/internal/folders"
	"github.com/observebase/observebase/internal/queryproxy"
	"github.com/observebase/observebase/pkg/spec"
)

func TestAFindingsTextAndWindowsAreCheckedBeforeItIsSaved(t *testing.T) {
	t.Parallel()
	now := time.Date(2026, 5, 1, 12, 0, 0, 0, time.UTC)
	for _, tc := range []struct {
		markdown string
		refused  int
		want     string
	}{
		{" ", 0, "markdown is required"},
		{strings.Repeat("word ", answers.MaxWords), 1, fmt.Sprintf("the finding is %d words and the limit is %d; shorten the text by 34 words, keeping every figure the question asks for", answers.MaxWords, answers.MaxWords-34)},
		{strings.Repeat("x", answers.MaxMarkdownRunes+1), 0, fmt.Sprintf("markdown must be at most %d characters", answers.MaxMarkdownRunes)},
		{"a <b>bold</b> claim", 0, "markdown must be plain Markdown without HTML"},
		{"a\x00b", 0, "markdown must not contain control characters other than line breaks and tabs; remove them"},
		{"ok", 2, "ok\n\n_Reading stopped early: 2 reads were refused after the run reached its limit of model calls, so the counts above may be partial. Ask again about the part that matters to read it fully._"},
	} {
		got, res, ok := findingMarkdown(tc.markdown, tc.refused, nil)
		if !ok {
			got = messageOf(res)
		}
		if got != tc.want {
			t.Errorf("findingMarkdown(%.20q):\n got %q\nwant %q", tc.markdown, got, tc.want)
		}
	}
	if _, res, _ := findingMarkdown(strings.Repeat("w ", answers.MaxWords+1), 0, nil); res.Step != "Finding was 401 words, over the 400 word limit; the agent must shorten it" {
		t.Errorf("step = %q", res.Step)
	}
	if _, _, res, ok := findingWindow(findingInput{From: "now-1h"}, now, now, now); ok || messageOf(res) != "from and to go together" {
		t.Errorf("findingWindow = %+v", res)
	}
	from, to, _, ok := findingWindow(findingInput{From: "now-2h", To: "now-1h"}, now, now, now)
	if !ok || !from.Equal(now.Add(-2*time.Hour)) || !to.Equal(now.Add(-time.Hour)) {
		t.Errorf("findingWindow = %v %v", from, to)
	}
	for _, tc := range []struct {
		evidence string
		want     string
	}{
		{`[{"id":"a","type":"stat","from":"now-6h","to":"now"},{"id":"b","from":"now-1h","to":"now"},{"id":"c"},7]`,
			`[{"id":"a","type":"stat"},{"id":"b"},{"id":"c"},7] map[evidence-1:{2026-05-01 06:00:00 +0000 UTC 2026-05-01 12:00:00 +0000 UTC}]`},
		{`[{"id":"a","from":"now-6h"}]`, "evidence[0].from and to go together"},
		{`[{"id":"a","from":5,"to":6}]`, "evidence[0].from and to must be time strings"},
		{`[{"id":"a","from":"","to":""}]`, `[{"id":"a"}] map[]`},
		{`[{"id":"a","from":"later","to":"now"}]`, "!"},
	} {
		var evidence []json.RawMessage
		if err := json.Unmarshal([]byte(tc.evidence), &evidence); err != nil {
			t.Fatal(err)
		}
		out, windows, res, ok := evidenceWindows(evidence, now.Add(-time.Hour), now, now)
		got := messageOf(res)
		if ok {
			raw, _ := json.Marshal(out)
			got = fmt.Sprintf("%s %v", raw, windows)
		}
		if tc.want == "!" && !ok && got != "" {
			continue
		}
		if got != tc.want {
			t.Errorf("evidenceWindows(%s):\n got %s\nwant %s", tc.evidence, got, tc.want)
		}
	}
	about := Run{Mode: ModeInvestigate, DashboardID: "d"}
	for _, tc := range []struct {
		text string
		run  Run
		want string
	}{
		{"", Run{}, ""},
		{"raise the pool", Run{Mode: ModeInvestigate}, "suggested_change applies only to a question about a dashboard; leave it out here"},
		{strings.Repeat("s", maxSuggestedChangeRunes+1), about, "suggested_change takes at most 500 characters; describe the change in one sentence"},
		{"one\ntwo", about, "suggested_change is one plain sentence with no line breaks"},
		{" raise the pool ", about, "raise the pool"},
	} {
		got, res, ok := suggestedChange(tc.text, tc.run)
		if !ok {
			got = messageOf(res)
		}
		if got != tc.want {
			t.Errorf("suggestedChange(%q) = %q", tc.text, got)
		}
	}
	for _, tc := range []struct {
		raw  string
		want string
	}{
		{`{"type":"timeseries"}`, ""},
		{`{"type":"text"}`, "evidence[0] must be a data panel with queries, not text"},
		{`{}`, "evidence[0] must be a data panel with queries, not a panel without a type"},
		{`[1]`, "evidence[0] must be a JSON object"},
		{`{"type":"stat","x":"` + strings.Repeat("x", spec.MaxSuggestedPanelBytes) + `"}`, fmt.Sprintf("evidence[0] is %d bytes, over the %d byte limit", spec.MaxSuggestedPanelBytes+22, spec.MaxSuggestedPanelBytes)},
	} {
		if res, _ := evidencePanelAllowed(0, json.RawMessage(tc.raw)); messageOf(res) != tc.want {
			t.Errorf("evidencePanelAllowed(%.30s) = %q", tc.raw, messageOf(res))
		}
	}
	transient := []spec.Issue{{Code: spec.IssueCode(queryproxy.CodeQueryTimeout)}}
	if !strings.Contains(evidenceRepairMessage(transient), "A datasource did not answer in time") || strings.Contains(evidenceRepairMessage([]spec.Issue{{Code: "schema"}}), "did not answer") {
		t.Error("evidenceRepairMessage")
	}
}

func TestAnEvidencePanelsWindowErrorNamesThePanel(t *testing.T) {
	t.Parallel()
	now := time.Date(2026, 5, 1, 12, 0, 0, 0, time.UTC)
	for _, tc := range []struct {
		evidence string
		prefix   string
	}{
		{`[{"id":"a","from":"later","to":"now"}]`, "evidence[0].from: "},
		{`[{"id":"a"},{"id":"b","from":"now-1h","to":"later"}]`, "evidence[1].to: "},
		{`[{"id":"a","from":"now","to":"now-1h"}]`, "evidence[0].from must be before evidence[0].to"},
		{`[{"id":"a"},{"id":"b","from":"now-40d","to":"now"}]`, "the time range of evidence[1] must be at most 31 days"},
		{`[{"id":"a","from":"` + strings.Repeat("x", maxTimeExprBytes+1) + `","to":"now"}]`, "evidence[0].from must be at most 64 bytes"},
	} {
		var evidence []json.RawMessage
		if err := json.Unmarshal([]byte(tc.evidence), &evidence); err != nil {
			t.Fatal(err)
		}
		_, _, res, ok := evidenceWindows(evidence, now.Add(-time.Hour), now, now)
		if ok || !strings.HasPrefix(messageOf(res), tc.prefix) {
			t.Errorf("evidenceWindows(%.60s) = %q, want %q", tc.evidence, messageOf(res), tc.prefix)
		}
	}
}

func TestABuiltInFindingKeepsOnlyTheFieldsItMayGive(t *testing.T) {
	t.Parallel()
	refused, score := -3, 0.8
	in := agentFinding{
		Unverified:   &[]answers.Unverified{{Kind: answers.UnverifiedFigure, Text: " " + strings.Repeat("é", maxUnverifiedRunes+5)}, {Kind: "guess", Text: "x"}, {Kind: answers.UnverifiedFact, Text: " "}},
		ReadsRefused: &refused,
		Unchecked:    &[]givenUnchecked{{Datasource: "prom", Code: "query_timeout"}, {Datasource: "", Code: "x"}},
	}
	causes := []answers.CauseInput{
		{CauseGiven: answers.CauseGiven{Signals: &answers.GivenSignals{Kinds: []string{"metrics", "vibes"}}, Queries: []string{"up", "up", " "}}},
		{CauseGiven: answers.CauseGiven{Score: &score, Band: "high"}},
	}
	if got := agentFindingOf(in, causes, Run{}); got.given {
		t.Error("a connected agent gives nothing")
	}
	got := agentFindingOf(in, causes, Run{BuiltIn: true})
	if len(got.unverified) != 1 || len([]rune(got.unverified[0].Text)) != maxUnverifiedRunes || *got.readsRefused != 0 || len(*got.unchecked) != 1 || len(got.causes) != 2 {
		t.Errorf("fields = %+v", got)
	}
	s := &answers.Structured{Causes: make([]answers.Cause, 3)}
	signals, given, scored := got.scoring(s)
	if !scored || len(signals) != 3 || fmt.Sprint(signals[0].Kinds) != "[metrics]" || given[1].Band != "high" || given[2].Score != nil || fmt.Sprint(s.Causes[0].Evidence.Queries) != "[up]" {
		t.Errorf("scoring = %+v %+v %v", signals, given, s.Causes[0].Evidence.Queries)
	}
	short := &answers.Structured{Causes: make([]answers.Cause, 1)}
	if _, given, _ := got.scoring(short); len(given) != 1 || given[0].Score != nil {
		t.Errorf("more causes given than saved: %+v", given)
	}
	if _, _, scored := (agentFindingFields{given: true}).scoring(s); scored {
		t.Error("no causes score nothing")
	}
}

func TestACommentIsListedWithinItsBudget(t *testing.T) {
	t.Parallel()
	version, at := 3, time.Date(2026, 5, 1, 12, 0, 0, 0, time.UTC)
	thread := conversations.Thread{ID: "t1", Status: "open", PanelID: "p1", Anchor: &anchor.Anchor{Kind: anchor.Time, From: &at}, ResolvedByVersion: &version, Unread: true}
	head := conversations.Message{ID: "t1", IsRoot: true, Body: strings.Repeat("b", 50), AuthorEmail: "ada@example.com", CreatedAt: at, EditedAt: &at, BlockID: "blk",
		Mentions: []conversations.Mention{{Agent: "builtin", Name: strings.Repeat("n", 40)}},
		ReplyTo:  &conversations.ReplyTo{ID: "m0", Author: actor.Actor{Name: "Bo"}, Excerpt: "hi"},
		Answer:   &conversations.Answer{RunID: "r", Title: "T", Markdown: strings.Repeat("m", maxAnswerOutBytes+1), SuggestedChange: "do it"}}
	out := commentItem(commentRef{thread: thread, message: head})
	if out.Author != "ada@example.com" || out.At == "" || *out.PanelID != "p1" || *out.BlockID != "blk" || out.ReplyTo.Author != "Bo" || !out.Answer.MarkdownTruncated || *out.Answer.SuggestedChange != "do it" || out.Answer.ObservationID != nil || !out.Unread || out.EditedAt == nil {
		t.Errorf("commentItem = %+v", out)
	}
	reply := commentItem(commentRef{thread: thread, message: conversations.Message{ID: "m2", Author: actor.Actor{Name: "Cy"}}})
	if reply.Author != "Cy" || *reply.ParentID != "t1" || reply.At != "" || reply.Unread {
		t.Errorf("reply = %+v", reply)
	}
	ref := commentRef{thread: thread, message: head}
	full := jsonSize(commentItem(ref))
	shrunk := commentItem(ref)
	shrunk.At = ""
	noAt := jsonSize(shrunk)
	shrunk.Mentions[0].Name = ""
	noNames := jsonSize(shrunk)
	for _, tc := range []struct {
		budget                 int
		at, mention, truncated bool
	}{
		{full + 1, true, true, false},
		{noAt + 1, false, true, false},
		{noNames + 1, false, false, false},
		{noNames - 10, false, false, true},
	} {
		got := commentWithin(ref, tc.budget)
		if (got.At != "") != tc.at || (got.Mentions[0].Name != "") != tc.mention || got.BodyTruncated != tc.truncated || jsonSize(got) >= tc.budget {
			t.Errorf("budget %d: at %q mention %q truncated %v size %d", tc.budget, got.At, got.Mentions[0].Name, got.BodyTruncated, jsonSize(got))
		}
	}
	sent := commentResult(ref, conversations.Sent{To: conversations.ToAgent, Refusal: &conversations.RunRefusal{Code: "busy", Message: "m"}, Run: &conversations.StartedRun{ID: "r1"}})
	if sent.RunRefusal.Code != "busy" || sent.Run.ID != "r1" || startedStep("Posted", nil) != "Posted" || startedStep("Posted", &conversations.StartedRun{}) != "Posted and started a run" {
		t.Errorf("commentResult = %+v", sent)
	}
	other := errors.New("boom")
	for _, tc := range []struct {
		err       error
		code, msg string
	}{
		{&conversations.InvalidInputError{Code: conversations.CodeInvalidVersion, Message: "resolved_by_version must be 1 or more"}, codeInvalidRequest, "version must be 1 or more"},
		{&conversations.InvalidInputError{Code: conversations.CodeInvalidBody, Message: "body is required"}, codeInvalidRequest, "body is required"},
		{dashboards.ErrInvalidCursor, codeInvalidRequest, "cursor is not valid"},
		{folders.ErrNoAccess, codeNotFound, commentNotFoundNotice},
		{folders.ErrForbidden, codeForbiddenRole, roleDeniedMessage},
		{conversations.ErrNotAuthor, codeNotAuthor, conversations.ErrNotAuthor.Error()},
		{conversations.ErrNotStarter, codeNotStarter, conversations.ErrNotStarter.Error()},
		{conversations.ErrTopLevel, codeTopLevel, conversations.ErrTopLevel.Error()},
		{conversations.ErrUnknownPanel, codeUnknownPanel, conversations.ErrUnknownPanel.Error()},
		{conversations.ErrUnknownVersion, codeUnknownVersion, conversations.ErrUnknownVersion.Error()},
	} {
		res, err := versionFailure(tc.err)
		if body, _ := res.Content.(errorBody); err != nil || body.Code != tc.code || body.Message != tc.msg {
			t.Errorf("versionFailure(%v) = %+v, %v", tc.err, body, err)
		}
	}
	if _, err := versionFailure(other); !errors.Is(err, other) {
		t.Errorf("an unknown error is passed on: %v", err)
	}
}

func TestOnlyARunThatAnAlertStartedIsAskedForAVerdict(t *testing.T) {
	t.Parallel()
	for _, onAlert := range []bool{false, true} {
		tool := findingForRun(Tool{Name: nameSaveAnswer}, ModeInvestigate, true, onAlert)
		var schema struct {
			Properties map[string]json.RawMessage `json:"properties"`
			Required   []string                   `json:"required"`
		}
		if err := json.Unmarshal(tool.InputSchema, &schema); err != nil {
			t.Fatal(err)
		}
		if _, offered := schema.Properties["verdict"]; offered != onAlert || slices.Contains(schema.Required, "verdict") != onAlert || strings.Contains(tool.Description, "verdict") != onAlert {
			t.Errorf("started by an alert: %t, schema %s, description %q", onAlert, tool.InputSchema, tool.Description)
		}
	}
}
