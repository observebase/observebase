package conversations

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/observebase/observebase/internal/activity"
	"github.com/observebase/observebase/internal/actor"
	"github.com/observebase/observebase/internal/conversations/subject"
	"github.com/observebase/observebase/internal/db/dbsqlc"
	"github.com/observebase/observebase/internal/folders"
	guard "github.com/observebase/observebase/internal/placement"
	"github.com/observebase/observebase/internal/revisions"
)

const (
	replyUnclaimed       = "The agent did not pick this up in time."
	replyCanceled        = "The run was stopped before it finished."
	replyFinished        = "The run finished."
	replyDrafted         = "Changed, not saved"
	replyAnswered        = "Answered."
	replyFound           = "Here is what matched."
	replyNothingFound    = "Nothing matched."
	replyRestricted      = "The run ended. Its answer read data only Admins can query, such as the audit trail, and users who are not Admins read this thread, so it is not shown here; only whoever asked and Admins read it, in the run."
	replyAgentFailed     = "the agent reported that it could not finish"
	replyFailedUnstated  = "the run did not finish"
	maxReplyReasonRunes  = 500
	maxReplyHeadingRunes = 200
)

func replyForRun(ctx context.Context, q *dbsqlc.Queries, run revisions.Run, askedIn pgtype.UUID) error {
	thread, err := getThreadOfMessage(ctx, q, askedIn)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("read thread of the message that started the run: %w", err)
	}
	sc, folder, held, err := lockForReply(ctx, q, thread)
	if err != nil || !held {
		return err
	}
	body, hidden, err := placedReplyBody(ctx, q, run, folder)
	if err != nil {
		return err
	}
	author, err := replyAuthor(ctx, q, run)
	if err != nil {
		return err
	}
	message, err := writeRunReply(ctx, q, runReply{
		thread: thread, author: author, run: run.ID, body: body,
	})
	if errors.Is(err, pgx.ErrNoRows) {
		return writeDigest(ctx, q, run, hidden)
	}
	if err != nil {
		return fmt.Errorf("insert run reply: %w", err)
	}
	if err := writeDigest(ctx, q, run, hidden); err != nil {
		return err
	}
	return emitter{scope: sc, thread: thread, actor: author}.replied(ctx, q, message, nil)
}

func replyAuthor(ctx context.Context, q *dbsqlc.Queries, run revisions.Run) (actor.Actor, error) {
	if revisions.AssigneeKind(run.AssignedKind) == revisions.AssignBuiltin {
		return revisions.AssigneeActor(run, ""), nil
	}
	name, err := q.GetAssigneeName(ctx, dbsqlc.GetAssigneeNameParams{Kind: run.AssignedKind, ID: run.AssignedID})
	if err != nil {
		return actor.Actor{}, fmt.Errorf("read the agent that took the run: %w", err)
	}
	return revisions.AssigneeActor(run, name), nil
}

func scopeOfThread(thread threadRoot) (sc scope, place subject.Place, ok bool) {
	switch {
	case thread.DashboardID.Valid:
		place = subject.Place{Kind: subject.Dashboard, ID: thread.DashboardID}
		sc = scope{target: Target{Kind: KindDashboard, ID: thread.DashboardID}, dashboard: thread.DashboardID, activity: activity.OnDashboard(thread.DashboardID)}
	case thread.ObservationID.Valid:
		place = subject.Place{Kind: subject.Observation, ID: thread.ObservationID}
		sc = scope{target: Target{Kind: KindObservation, ID: thread.ObservationID}, activity: activity.OnObservation(thread.ObservationID)}
	default:
		return scope{}, subject.Place{}, false
	}
	return sc, place, true
}

func lockForReply(ctx context.Context, q *dbsqlc.Queries, thread threadRoot) (sc scope, folder pgtype.UUID, held bool, err error) {
	sc, place, ok := scopeOfThread(thread)
	if !ok {
		return scope{}, pgtype.UUID{}, false, nil
	}
	locked, err := subject.Lock(ctx, q, place, subject.SkipLocked)
	if errors.Is(err, subject.ErrUnavailable) {
		return scope{}, pgtype.UUID{}, false, nil
	}
	if err != nil {
		return scope{}, pgtype.UUID{}, false, err
	}
	return sc, locked.Folder, true, nil
}

func placedReplyBody(ctx context.Context, q *dbsqlc.Queries, run revisions.Run, folder pgtype.UUID) (body string, hidden bool, err error) {
	err = guard.Answer(ctx, q, run.ID, folder)
	if errors.Is(err, folders.ErrRestrictedAnswer) {
		return replyRestricted, true, nil
	}
	if err != nil {
		return "", false, err
	}
	body, err = replyBody(ctx, q, run)
	return body, false, err
}

func replyBody(ctx context.Context, q *dbsqlc.Queries, run revisions.Run) (string, error) {
	switch revisions.State(run.State) {
	case revisions.StateSucceeded:
		return succeededBody(ctx, q, run)
	case revisions.StateCanceled:
		return replyCanceled, nil
	}
	return failedBody(run), nil
}

func succeededBody(ctx context.Context, q *dbsqlc.Queries, run revisions.Run) (string, error) {
	switch {
	case run.RunKind == revisions.KindSearch:
		found, err := q.RunFoundRows(ctx, run.ID)
		if err != nil {
			return "", fmt.Errorf("read what the search found: %w", err)
		}
		if !found {
			return replyNothingFound, nil
		}
		return replyFound, nil
	case run.ResultVersion.Valid:
		return savedVersionBody(ctx, q, run)
	case run.ResultKind == string(revisions.ResultProposal):
		title, err := q.GetRunProposalTitle(ctx, run.ID)
		if errors.Is(err, pgx.ErrNoRows) {
			return "Opened a proposal.", nil
		}
		if err != nil {
			return "", fmt.Errorf("read proposal of run: %w", err)
		}
		return "Opened a proposal: " + sentenceEnd(activity.Excerpt(title, maxReplyHeadingRunes)), nil
	case run.ResultKind == string(revisions.ResultDraft):
		return draftBody(ctx, q, run)
	case run.ResultKind == string(revisions.ResultObservation):
		_, err := q.GetFindingByAgentRequest(ctx, run.ID)
		if errors.Is(err, pgx.ErrNoRows) {
			return replyFinished, nil
		}
		if err != nil {
			return "", fmt.Errorf("read finding of run: %w", err)
		}
		return replyAnswered, nil
	}
	return replyFinished, nil
}

func draftBody(ctx context.Context, q *dbsqlc.Queries, run revisions.Run) (string, error) {
	draft, err := q.GetRunDraftOutput(ctx, run.ID)
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return "", fmt.Errorf("read the draft of run: %w", err)
	}
	saver := saverOf(run) + " can save it."
	summary := strings.TrimSpace(draft.Summary)
	if summary == "" {
		return replyDrafted + ". " + saver, nil
	}
	return replyDrafted + ": " + sentenceEnd(activity.Excerpt(summary, maxReplyHeadingRunes)) + " " + saver, nil
}

func saverOf(run revisions.Run) string {
	if name := strings.TrimSpace(run.RequestedByName); name != "" {
		return activity.Excerpt(name, maxReplyHeadingRunes)
	}
	return "Whoever asked"
}

func savedVersionBody(ctx context.Context, q *dbsqlc.Queries, run revisions.Run) (string, error) {
	summary, err := q.GetRunVersionSummary(ctx, run.ID)
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return "", fmt.Errorf("read the version summary of run: %w", err)
	}
	summary = strings.TrimSpace(summary)
	switch {
	case summary == "":
		return fmt.Sprintf("Saved version %d of this dashboard.", run.ResultVersion.Int32), nil
	case run.ResultVersion.Int32 == 1:
		return sentenceEnd(summary), nil
	}
	return fmt.Sprintf("Saved version %d: %s", run.ResultVersion.Int32, sentenceEnd(summary)), nil
}

func failedBody(run revisions.Run) string {
	switch revisions.FailureCode(run.FailureCode.String) {
	case revisions.FailureAgentUnavailable:
		return replyUnclaimed
	case revisions.FailureAgentFailed:
		return "The run failed: " + sentenceEnd(replyAgentFailed)
	}
	reason := clip(strings.TrimSpace(run.Error.String), maxReplyReasonRunes)
	if reason == "" {
		reason = replyFailedUnstated
	}
	return "The run failed: " + sentenceEnd(reason)
}

func sentenceEnd(text string) string {
	if strings.HasSuffix(text, "...") {
		return text
	}
	return strings.TrimRight(text, ".") + "."
}

func clip(text string, limit int) string {
	if runes := []rune(text); len(runes) > limit {
		return string(runes[:limit])
	}
	return text
}
