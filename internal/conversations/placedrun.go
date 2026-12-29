package conversations

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/observebase/observebase/internal/conversations/digest"
	"github.com/observebase/observebase/internal/db/dbsqlc"
	"github.com/observebase/observebase/internal/revisions"
	"github.com/observebase/observebase/internal/usertext"
)

func placedInThread(run revisions.Run) bool {
	return run.ConversationID.Valid && run.ThreadID.Valid
}

func placedHome(run revisions.Run) (threadHome, bool) {
	switch {
	case placedInThread(run):
		return threadHome{conversation: run.ConversationID, root: run.ThreadID}, true
	case run.ConversationID.Valid && run.MessageID.Valid:
		return threadHome{conversation: run.ConversationID}, true
	case run.ChatID.Valid && run.MessageID.Valid:
		return threadHome{conversation: run.ChatID}, true
	}
	return threadHome{}, false
}

func endPlacedRun(ctx context.Context, q *dbsqlc.Queries, run revisions.Run) error {
	home, placed := placedHome(run)
	if !placed {
		return nil
	}
	body, hidden, err := placedReplyBody(ctx, q, run, pgtype.UUID{})
	if err != nil {
		return err
	}
	author, err := replyAuthor(ctx, q, run)
	if err != nil {
		return err
	}
	cols, err := author.Columns()
	if err != nil {
		return err
	}
	if answered, err := answeredInPlace(ctx, q, run, home, body); err != nil || answered {
		return err
	}
	_, err = insertRunMessage(ctx, q, home, cols, run.ID, body)
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		return fmt.Errorf("insert run message: %w", err)
	}
	return writeDigest(ctx, q, run, hidden)
}

func answeredInPlace(ctx context.Context, q *dbsqlc.Queries, run revisions.Run, home threadHome, body string) (bool, error) {
	if !run.RerunOf.Valid || run.Input.Retry || home.root.Valid {
		return false, nil
	}
	rewritten, err := q.UpdateRerunAnswerMessage(ctx, dbsqlc.UpdateRerunAnswerMessageParams{Body: body, ConversationID: home.conversation, FirstRunID: run.RerunOf})
	if err != nil {
		return false, fmt.Errorf("update the answer a re-run repeats: %w", err)
	}
	for _, message := range rewritten {
		if err := notifyStored(ctx, q, home.conversation, message, pgtype.UUID{}); err != nil {
			return false, err
		}
	}
	return len(rewritten) > 0, nil
}

func writeDigest(ctx context.Context, q *dbsqlc.Queries, run revisions.Run, hidden bool) error {
	if !placedInThread(run) {
		return nil
	}
	root, err := q.GetDigestRoot(ctx, run.ThreadID)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("read the thread root to digest: %w", err)
	}
	facts, err := digestFacts(ctx, q, run, root, hidden)
	if err != nil {
		return err
	}
	if facts.Title == "" && !hidden && facts.Answer != nil && facts.Answer.Title != "" {
		facts.Title = facts.Answer.Title
		if err := q.SetThreadTitle(ctx, dbsqlc.SetThreadTitleParams{ThreadID: run.ThreadID, Title: facts.Title}); err != nil {
			return fmt.Errorf("name a thread by its first answer: %w", err)
		}
	}
	built := digest.Build(facts)
	encoded, err := json.Marshal(built)
	if err != nil {
		return fmt.Errorf("encode digest: %w", err)
	}
	if err := q.SetMessageDigest(ctx, dbsqlc.SetMessageDigestParams{ID: run.ThreadID, Digest: encoded}); err != nil {
		return fmt.Errorf("write digest: %w", err)
	}
	return postResult(ctx, q, run, built, hidden)
}

func digestFacts(ctx context.Context, q *dbsqlc.Queries, run revisions.Run, root dbsqlc.GetDigestRootRow, hidden bool) (digest.Facts, error) {
	facts := digest.Facts{
		Title: threadTitleOf(root.Refs),
		Root:  root.Body,
		Run:   &digest.Run{ID: run.ID.String(), State: run.State, ResultKind: run.ResultKind},
		Refs:  refsOfRoot(root.Refs),
	}
	if err := addResult(ctx, q, run, hidden, &facts); err != nil {
		return digest.Facts{}, err
	}
	if run.ResultVersion.Valid && run.DashboardID.Valid {
		facts.Links = append(facts.Links, digest.Ref{Kind: "dashboard", ID: run.DashboardID.String()})
	}
	return facts, nil
}

func addResult(ctx context.Context, q *dbsqlc.Queries, run revisions.Run, hidden bool, facts *digest.Facts) error {
	finding, err := q.GetFindingByAgentRequest(ctx, run.ID)
	if err == nil {
		facts.Answer = &digest.AnswerFacts{Title: finding.Answer.Title, LeadingCause: finding.Answer.RootCauseSummary.String, Restricted: hidden}
		if run.ChatID.Valid {
			facts.Answer.FirstLine = usertext.FirstLine(finding.Answer.Markdown)
		}
		if !hidden {
			facts.Links = append(facts.Links, digest.Ref{Kind: "answer", ID: finding.Answer.ID.String()})
		}
		return nil
	}
	if !errors.Is(err, pgx.ErrNoRows) {
		return fmt.Errorf("read the answer of run: %w", err)
	}
	if run.ResultKind != string(revisions.ResultProposal) {
		return nil
	}
	title, err := q.GetRunProposalTitle(ctx, run.ID)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("read proposal of run: %w", err)
	}
	facts.Proposal = &digest.Proposal{Title: title}
	return nil
}

func refsOfRoot(raw []byte) []digest.Ref {
	var parsed struct {
		Objects []revisions.ContextRef `json:"objects"`
	}
	if json.Unmarshal(raw, &parsed) != nil {
		return nil
	}
	refs := make([]digest.Ref, len(parsed.Objects))
	for i, object := range parsed.Objects {
		refs[i] = digest.Ref{Kind: object.Kind, ID: object.ID, Parent: object.ParentID}
	}
	return refs
}
