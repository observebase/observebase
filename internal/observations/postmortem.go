package observations

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/gin-gonic/gin"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/observebase/observebase/internal/activity"
	"github.com/observebase/observebase/internal/actor"
	"github.com/observebase/observebase/internal/answers"
	"github.com/observebase/observebase/internal/auth"
	"github.com/observebase/observebase/internal/db/dbsqlc"
	"github.com/observebase/observebase/internal/folders"
	"github.com/observebase/observebase/internal/httpapi"
	"github.com/observebase/observebase/internal/origin"
	"github.com/observebase/observebase/internal/timeline"
)

const (
	CodePostmortemExists = "postmortem_exists"

	maxPostmortemEntries = 5000
	maxPostmortemNames   = 1000
	postmortemFirstLine  = "## Incident summary"
	postmortemClock      = "2006-01-02 15:04"
)

var ErrPostmortemExists = errors.New("this observation already has a postmortem draft; remove its Incident summary block to write a new one")

var kindWords = map[timeline.Kind]string{
	timeline.KindAlertOpened:   "Alert fired",
	timeline.KindAlertResolved: "Alert resolved",
	timeline.KindVerdict:       "Verdict",
	timeline.KindRecovery:      "Recovery check",
	timeline.KindResolved:      "Observation resolved",
	timeline.KindReopened:      "Observation reopened",
	timeline.KindFinding:       "Finding",
	timeline.KindMessage:       "Message",
	timeline.KindDeploy:        "Deploy",
}

type incident struct {
	summary string
	entries []TimelineEntry
	finding *dbsqlc.Answer
	todo    []FollowUp
}

func (s *Service) DraftPostmortem(ctx context.Context, by auth.Principal, id pgtype.UUID) ([]Block, error) {
	var added []Block
	err := s.writeContent(ctx, by, id, pgtype.UUID{}, func(q *dbsqlc.Queries, row dbsqlc.Observation, abilities folders.Abilities, who actor.Actor) error {
		added = nil
		if !abilities.Edit {
			return folders.ErrForbidden
		}
		present, err := q.BlocksOfObservation(ctx, row.ID)
		if err != nil {
			return fmt.Errorf("list observation blocks: %w", err)
		}
		if slices.ContainsFunc(present, startsPostmortem) {
			return ErrPostmortemExists
		}
		known, err := readIncident(ctx, q, row)
		if err != nil {
			return err
		}
		for _, markdown := range known.postmortem() {
			body, err := json.Marshal(TextBody{Markdown: markdown})
			if err != nil {
				return fmt.Errorf("encode a postmortem block: %w", err)
			}
			block, err := s.insertBlock(ctx, q, row, preparedBlock{kind: KindText, body: body, width: WidthFull}, BlockLive, who)
			if err != nil {
				return err
			}
			added = append(added, blockOf(block, abilities, actor.Of(by, origin.Origin{}, "")))
		}
		return nil
	})
	if err != nil {
		return nil, err
	}
	who := make([]*actor.Actor, len(added))
	for i := range added {
		who[i] = &added[i].Actor
	}
	return added, actor.Resolve(ctx, s.store.db.Queries(), s.access.Sight(by), who...)
}

func startsPostmortem(b dbsqlc.ObservationBlock) bool {
	var body TextBody
	return Kind(b.Kind) == KindText && json.Unmarshal(b.Body, &body) == nil && strings.HasPrefix(body.Markdown, postmortemFirstLine)
}

func readIncident(ctx context.Context, q *dbsqlc.Queries, row dbsqlc.Observation) (incident, error) {
	rows, err := q.ListObservationTimeline(ctx, dbsqlc.ListObservationTimelineParams{ObservationID: row.ID, RowLimit: maxPostmortemEntries})
	if err != nil {
		return incident{}, fmt.Errorf("read the timeline of an observation: %w", err)
	}
	out := incident{summary: row.Summary.String}
	for _, r := range rows {
		e := timelineEntryOf(r)
		if e.Kind == timeline.KindFinding && out.finding == nil {
			found, err := q.GetFinding(ctx, r.ID)
			if err != nil {
				return incident{}, fmt.Errorf("read the latest finding of an observation: %w", err)
			}
			out.finding = &found.Answer
		}
		out.entries = append(out.entries, e)
	}
	slices.Reverse(out.entries)
	out.todo, err = followUpsOf(ctx, q, row.ID)
	return out, err
}

func (in incident) postmortem() []string {
	return []string{
		section(postmortemFirstLine, in.overview(), "Say in two or three sentences what happened."),
		section("## Impact", in.impact(), "Say who was affected, how, and for how long."),
		section("## Timeline", in.course(), "Nothing is recorded yet."),
		section("## Root cause", in.cause(), "Say what caused it, and link the evidence."),
		section("## What helped and what slowed us down", nil, "Say what made it quick to find and fix, and what got in the way."),
		section("## Follow-ups", in.next(), "List what to do next, each with a user or user group who owns it."),
	}
}

func section(heading string, lines []string, prompt string) string {
	if len(lines) == 0 {
		lines = []string{"_" + prompt + "_"}
	}
	size := 0
	for i, line := range lines {
		size += utf8.RuneCountInString(line) + 1
		if size > MaxTextRunes-100 {
			lines = append(lines[:i:i], "", fmt.Sprintf("_Left out for length: %d of %d lines._", len(lines)-i, len(lines)))
			break
		}
	}
	return heading + "\n\n" + strings.Join(lines, "\n")
}

func (in incident) overview() []string {
	var out []string
	if in.summary != "" {
		out = append(out, "- Resolved with: "+plain(in.summary))
	}
	var first, last time.Time
	firing := map[string]bool{}
	for _, e := range in.entries {
		switch e.Kind {
		case timeline.KindAlertOpened:
			if first.IsZero() {
				first = e.At
			}
			firing[e.AlertID] = true
		case timeline.KindAlertResolved:
			delete(firing, e.AlertID)
			last = e.At
		}
	}
	if first.IsZero() {
		return out
	}
	out = append(out, "- First alert: "+clock(first))
	if len(firing) > 0 {
		return append(out, fmt.Sprintf("- Alerts still firing when this was written: %d", len(firing)))
	}
	return append(out, "- Last alert resolved: "+clock(last), "- From the first alert to the last one resolved: "+strings.Replace(last.Sub(first).Round(time.Minute).String(), "m0s", "m", 1))
}

func (in incident) impact() []string {
	var out []string
	if in.finding != nil && in.finding.Impact.String != "" {
		out = append(out, "- From the latest finding: "+plain(in.finding.Impact.String))
	}
	var services, severities []string
	for _, e := range in.entries {
		if e.Kind == timeline.KindAlertOpened {
			services, severities = append(services, e.Service), append(severities, e.Severity)
		}
	}
	if named := distinct(services); named != "" {
		out = append(out, "- Services with an alert: "+named)
	}
	if named := distinct(severities); named != "" {
		out = append(out, "- Severity of the alerts: "+named)
	}
	return out
}

func distinct(in []string) string {
	in = slices.DeleteFunc(slices.Clone(in), func(s string) bool { return s == "" })
	slices.Sort(in)
	return plain(activity.Excerpt(strings.Join(slices.Compact(in), ", "), maxPostmortemNames))
}

func (in incident) cause() []string {
	if in.finding == nil {
		return nil
	}
	out := []string{"- Latest finding: " + plain(in.finding.Title)}
	if in.finding.RootCauseSummary.String != "" {
		out = append(out, "- Cause it gives: "+plain(in.finding.RootCauseSummary.String))
	}
	if in.finding.RootCauseComponent.String != "" {
		out = append(out, "- Component: "+plain(in.finding.RootCauseComponent.String))
	}
	return out
}

func (in incident) next() []string {
	var out []string
	for _, f := range in.todo {
		line := "- " + plain(f.Title)
		if f.Owner != nil {
			line += ". Owner: " + plain(f.Owner.Name)
		}
		if f.DoneAt != nil {
			line += ". Done: " + clock(*f.DoneAt)
		}
		out = append(out, line)
	}
	if in.finding != nil {
		for _, step := range in.finding.NextSteps {
			out = append(out, "- Suggested by the latest finding: "+plain(step))
		}
	}
	return out
}

func (in incident) course() []string {
	lines, size := make([]string, len(in.entries)), 0
	var order []int
	for _, messages := range []bool{true, false} {
		for i, e := range in.entries {
			if (e.Kind == timeline.KindMessage) == messages {
				order = append(order, i)
			}
		}
	}
	for i, e := range in.entries {
		lines[i] = courseLine(e)
		size += utf8.RuneCountInString(lines[i]) + 1
	}
	left := 0
	for ; size > MaxTextRunes-200; left++ {
		oldest := order[left]
		size -= utf8.RuneCountInString(lines[oldest]) + 1
		lines[oldest] = ""
	}
	if left == 0 {
		return lines
	}
	kept := slices.DeleteFunc(lines, func(line string) bool { return line == "" })
	return append(kept, "", fmt.Sprintf("_Left out for length: %d of %d entries._", left, len(in.entries)))
}

func courseLine(e TimelineEntry) string {
	line := "- " + clock(e.At) + " " + kindWords[e.Kind]
	if e.Outcome != "" {
		line += " (" + strings.ReplaceAll(e.Outcome, "_", " ") + ")"
	}
	if e.Text != "" {
		line += ": " + plain(e.Text)
	}
	return line
}

func plain(text string) string {
	return answers.EscapeMarkdown(strings.Join(strings.Fields(text), " "))
}

func clock(at time.Time) string { return at.UTC().Format(postmortemClock) + " UTC" }

type blockListJSON struct {
	Blocks []BlockJSON `json:"blocks"`
}

func (h *RCAHandler) draft(c *gin.Context) {
	id, ok := httpapi.UUIDParam(c, "id")
	if !ok {
		return
	}
	added, err := h.service.DraftPostmortem(c.Request.Context(), httpapi.Caller(c), id)
	if errors.Is(err, ErrPostmortemExists) {
		httpapi.AbortError(c, http.StatusConflict, CodePostmortemExists, ErrPostmortemExists.Error())
		return
	}
	if err != nil {
		h.fail(c, "draft a postmortem", err)
		return
	}
	body := blockListJSON{Blocks: make([]BlockJSON, len(added))}
	for i, b := range added {
		body.Blocks[i] = BlockOf(b)
	}
	c.JSON(http.StatusCreated, body)
}
