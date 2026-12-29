package revisions

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/observebase/observebase/internal/actor"
	"github.com/observebase/observebase/internal/db/dbsqlc"
	"github.com/observebase/observebase/internal/usertext"
)

const maxOpenerRunes = 600

type ThreadOpener struct {
	Title   string
	Message string
}

var defaultOpeners = map[string]string{
	KindInvestigate: "I'm starting a thread to investigate this. The result comes here when it ends.",
	KindBuild:       "I'm starting a thread to build this dashboard. The result comes here when it ends.",
	KindRevise:      "I'm starting a thread to make this change. The result comes here when it ends.",
}

func (o ThreadOpener) checked() (ThreadOpener, error) {
	title, err := openerText("title", o.Title, usertext.Line(MaxThreadTitleRunes))
	if err != nil {
		return ThreadOpener{}, err
	}
	message, err := openerText("message", o.Message, usertext.Text(maxOpenerRunes))
	if err != nil {
		return ThreadOpener{}, err
	}
	return ThreadOpener{Title: title, Message: message}, nil
}

func openerText(field, raw string, rule usertext.Rule) (string, error) {
	if strings.TrimSpace(raw) == "" {
		return "", nil
	}
	text, err := usertext.Clean(field, raw, rule)
	if err != nil {
		return "", &StartError{Message: err.Error(), Cause: err}
	}
	return text, nil
}

func agentNameOf(run Run) string {
	if run.AgentName == "" {
		return actor.ObserverName
	}
	return run.AgentName
}

func opensThread(run Run) bool {
	return run.ChatID.Valid && run.ThreadID.Valid && run.ThreadID == run.MessageID && !run.ParentID.Valid
}

func openThread(ctx context.Context, q *dbsqlc.Queries, run Run, opener ThreadOpener) error {
	if !opensThread(run) {
		return nil
	}
	if opener.Title != "" {
		if err := q.SetThreadTitle(ctx, dbsqlc.SetThreadTitleParams{ThreadID: run.ThreadID, Title: opener.Title}); err != nil {
			return fmt.Errorf("title the thread of a run: %w", err)
		}
	}
	body := opener.Message
	if body == "" {
		body = defaultOpeners[run.Kind]
	}
	if body == "" {
		body = defaultOpeners[KindRevise]
	}
	message, err := q.InsertThreadOpener(ctx, dbsqlc.InsertThreadOpenerParams{ThreadID: run.ThreadID, AgentID: run.AgentID, AgentName: agentNameOf(run), Body: body})
	if errors.Is(err, pgx.ErrNoRows) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("say that a run starts a thread: %w", err)
	}
	return notifyPlaced(ctx, q, runPlace{conversation: run.ChatID, message: message, thread: pgtype.UUID{}})
}
