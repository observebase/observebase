package conversations

import (
	"cmp"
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

const resultRestricted = "The answer read data only Admins can query, so it is not shown here. Open the thread to read it."

type threadResultRef struct {
	ThreadID string `json:"thread_id"`
	Title    string `json:"title"`
}

func postResult(ctx context.Context, q *dbsqlc.Queries, run revisions.Run, d digest.Digest, hidden bool) error {
	if revisions.State(run.State) == revisions.StateCanceled {
		return nil
	}
	posted, err := q.GetThreadResult(ctx, dbsqlc.GetThreadResultParams{RunID: run.ID, ThreadID: run.ThreadID})
	if errors.Is(err, pgx.ErrNoRows) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("read the result of a thread: %w", err)
	}
	body, err := resultLine(ctx, q, run, d, hidden)
	if err != nil {
		return err
	}
	refs, err := json.Marshal(map[string]any{"result": threadResultRef{ThreadID: run.ThreadID.String(), Title: resultTitle(d)}})
	if err != nil {
		return fmt.Errorf("encode the result of a thread: %w", err)
	}
	if posted.Valid {
		if err := q.UpdateThreadResult(ctx, dbsqlc.UpdateThreadResultParams{ID: posted, RunID: run.ID, Body: body, Refs: refs}); err != nil {
			return fmt.Errorf("update the result of a thread: %w", err)
		}
		return notifyStored(ctx, q, run.ConversationID, posted, pgtype.UUID{})
	}
	author, err := replyAuthor(ctx, q, run)
	if err != nil {
		return err
	}
	cols, err := author.Columns()
	if err != nil {
		return err
	}
	stamp, err := q.NewMessageStamp(ctx)
	if err != nil {
		return fmt.Errorf("stamp message: %w", err)
	}
	if err := q.InsertThreadResult(ctx, dbsqlc.InsertThreadResultParams{
		ID: stamp.ID, ConversationID: run.ConversationID, RunID: run.ID, Body: body, Refs: refs,
		AuthorKind: cols.Kind, AuthorID: cols.ID, AuthorName: cols.Name, Origin: cols.Origin, OriginClient: cols.Client,
	}); err != nil {
		return fmt.Errorf("post the result of a thread: %w", err)
	}
	return notifyStored(ctx, q, run.ConversationID, stamp.ID, pgtype.UUID{})
}

func resultTitle(d digest.Digest) string {
	switch {
	case d.Title != "":
		return d.Title
	case d.Answer != nil && d.Answer.Title != "":
		return d.Answer.Title
	case d.Proposal != nil:
		return d.Proposal.Title
	}
	return cmp.Or(usertext.ShortTitle(d.Root), d.Root)
}

func resultLine(ctx context.Context, q *dbsqlc.Queries, run revisions.Run, d digest.Digest, hidden bool) (string, error) {
	switch {
	case hidden && revisions.State(run.State) == revisions.StateSucceeded:
		return resultRestricted, nil
	case d.Answer != nil && d.Answer.FirstLine != "" && revisions.State(run.State) == revisions.StateSucceeded:
		finding, err := q.GetFindingByAgentRequest(ctx, run.ID)
		if err != nil {
			return "", fmt.Errorf("read the answer of a thread: %w", err)
		}
		return usertext.OpeningLine(finding.Answer.Markdown), nil
	}
	return replyBody(ctx, q, run)
}

func threadTitleOf(refs []byte) string {
	var parsed struct {
		Started struct {
			Title string `json:"title"`
		} `json:"started"`
		Title string `json:"thread_title"`
	}
	if json.Unmarshal(refs, &parsed) != nil {
		return ""
	}
	return cmp.Or(parsed.Started.Title, parsed.Title)
}

func openedThreadOf(refs []byte) *string {
	var parsed struct {
		OpensThread *string `json:"opens_thread"`
	}
	if json.Unmarshal(refs, &parsed) != nil {
		return nil
	}
	return parsed.OpensThread
}

func resultOf(refs []byte) *threadResultRef {
	var parsed struct {
		Result *threadResultRef `json:"result"`
	}
	if json.Unmarshal(refs, &parsed) != nil {
		return nil
	}
	return parsed.Result
}
