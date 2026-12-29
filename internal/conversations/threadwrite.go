package conversations

import (
	"cmp"
	"context"
	"errors"

	"github.com/jackc/pgx/v5/pgtype"

	"github.com/observebase/observebase/internal/actor"
	"github.com/observebase/observebase/internal/auth"
	"github.com/observebase/observebase/internal/db/dbsqlc"
	"github.com/observebase/observebase/internal/folders"
)

type MessageHook func(*dbsqlc.Queries, Thread, Message) error

type ReplyInput struct {
	Body      string
	BlockID   *string
	ReplyToID *string
	ClientID  pgtype.UUID
}

type writeOptions struct {
	hook       MessageHook
	lockForRun bool
}

type written struct {
	thread   Thread
	message  Message
	replayed bool
	refusal  *RunRefusal
}

var errReplayed = errors.New("a message with this client_id was already posted")

func (s *Service) replayed(ctx context.Context, by auth.Principal, sc scope, author actor.Actor, clientID pgtype.UUID) (written, error) {
	cols, err := author.Columns()
	if err != nil {
		return written{}, err
	}
	row, err := readMessageByClient(ctx, s.db.Queries(), cols.Kind, cols.ID, clientID)
	if err != nil {
		return written{}, threadLookup(err)
	}
	threadRow, err := getThread(ctx, s.db.Queries(), row.ThreadID)
	if err != nil {
		return written{}, threadLookup(err)
	}
	if targetOf(threadRow) != sc.target {
		return written{}, &InvalidInputError{Code: CodeClientIDReused, Message: "client_id was already used for a message elsewhere; send a new one"}
	}
	mentions, err := s.mentionsOf(ctx, s.db.Queries(), row.ID)
	if err != nil {
		return written{}, err
	}
	message, err := s.presentMessage(ctx, row, mentions, by, sc)
	if err != nil {
		return written{}, err
	}
	message.CanDelete = mayDelete(row, by, sc, false)
	runs, err := runsOf(ctx, s.db.Queries(), []pgtype.UUID{row.ID})
	if err != nil {
		return written{}, err
	}
	message.Run = runs[row.ID]
	thread, err := s.present(ctx, threadRow, by, sc)
	return written{thread: thread, message: message, replayed: true, refusal: storedRefusal(row)}, err
}

func (s *Service) Reply(ctx context.Context, by auth.Principal, id pgtype.UUID, in ReplyInput, hook MessageHook) (Thread, Message, error) {
	row, sc, err := s.writableThread(ctx, by, id)
	if err != nil {
		return Thread{}, Message{}, err
	}
	w, err := s.reply(ctx, by, row, sc, in, writeOptions{hook: hook})
	return w.thread, w.message, err
}

func (s *Service) reply(ctx context.Context, by auth.Principal, row threadRoot, sc scope, in ReplyInput, opts writeOptions) (written, error) {
	cleaned, mentions, err := checkBody(in.Body)
	if err != nil {
		return written{}, err
	}
	refs, err := parseRefs(sc.target.Kind, in.BlockID, in.ReplyToID)
	if err != nil {
		return written{}, err
	}
	runnable, err := s.runnableAmong(ctx, by, mentions)
	if err != nil {
		return written{}, err
	}
	author := actorOf(ctx, by)
	var message Message
	var current threadRoot
	err = s.db.InTx(ctx, func(q *dbsqlc.Queries) error {
		var err error
		if current, err = lockTargetAndThread(ctx, q, sc, row.ID, opts.lockForRun); err != nil {
			return err
		}
		if err := refs.lock(ctx, q, sc.target, current.ID); err != nil {
			return err
		}
		messageRow, err := writeMessage(ctx, q, author, by.Email, newMessage{threadID: current.ID, body: cleaned, refs: refs, clientID: in.ClientID})
		if err != nil {
			return err
		}
		if err := markRead(ctx, q, by, current.ID); err != nil {
			return err
		}
		recorded, err := s.recordMentions(ctx, q, by, sc.target, messageRow.ID, mentions, nil, runnable)
		if err != nil {
			return err
		}
		quotes, err := quotesOf(ctx, q, []threadMessage{messageRow})
		if err != nil {
			return err
		}
		message = messageOf(messageRow, recorded, by, sc.abilities.Comment)
		message.CanDelete = mayDelete(messageRow, by, sc, false)
		message.ReplyTo = quotes[messageRow.ID]
		if err := (emitter{scope: sc, thread: current, actor: author}).replied(ctx, q, messageRow, recorded); err != nil {
			return err
		}
		if opts.hook == nil {
			return nil
		}
		return opts.hook(q, threadOf(current, nil, sc.rights(false)), message)
	})
	if errors.Is(err, errReplayed) {
		return s.replayed(ctx, by, sc, author, in.ClientID)
	}
	if err != nil {
		return written{}, threadGone(err)
	}
	if current, err = getThread(ctx, s.db.Queries(), current.ID); err != nil {
		return written{}, threadLookup(err)
	}
	thread, err := s.present(ctx, current, by, sc)
	resolved := s.withAgents(ctx, s.db.Queries(), by, authorsOf(&message)...)
	return written{thread: thread, message: message}, cmp.Or(err, resolved)
}

func (s *Service) Edit(ctx context.Context, by auth.Principal, messageID pgtype.UUID, body string) (Thread, Message, bool, error) {
	messageRow, err := readMessage(ctx, s.db.Queries(), messageID)
	if err != nil {
		return Thread{}, Message{}, false, threadLookup(err)
	}
	row, sc, err := s.threadAndScope(ctx, by, messageRow.ThreadID)
	if err != nil {
		return Thread{}, Message{}, false, err
	}
	if !writtenBy(messageRow, by) {
		return Thread{}, Message{}, false, ErrNotAuthor
	}
	if !sc.abilities.Comment {
		return Thread{}, Message{}, false, folders.ErrForbidden
	}
	cleaned, mentions, err := checkBody(body)
	if err != nil {
		return Thread{}, Message{}, false, err
	}
	runnable, err := s.runnableAmong(ctx, by, mentions)
	if err != nil {
		return Thread{}, Message{}, false, err
	}
	author := actorOf(ctx, by)
	changed := false
	var recorded []Mention
	err = s.db.InTx(ctx, func(q *dbsqlc.Queries) error {
		if err := lockTarget(ctx, q, sc, false); err != nil {
			return err
		}
		var err error
		if messageRow, err = readMessage(ctx, q, messageID); err != nil {
			return threadLookup(err)
		}
		if messageRow.Body == cleaned {
			recorded, err = s.mentionsOf(ctx, q, messageRow.ID)
			return err
		}
		changed = true
		if messageRow, err = writeEdit(ctx, q, messageID, cleaned); err != nil {
			return err
		}
		before, err := s.mentionsOf(ctx, q, messageRow.ID)
		if err != nil {
			return err
		}
		if recorded, err = s.recordMentions(ctx, q, by, sc.target, messageRow.ID, mentions, before, runnable); err != nil {
			return err
		}
		return emitter{scope: sc, thread: row, actor: author}.edited(ctx, q, messageRow)
	})
	if err != nil {
		return Thread{}, Message{}, false, threadGone(err)
	}
	message, err := s.presentMessage(ctx, messageRow, recorded, by, sc)
	if err != nil {
		return Thread{}, Message{}, false, err
	}
	thread, err := s.present(ctx, row, by, sc)
	return thread, message, changed, err
}

func writtenBy(message threadMessage, by auth.Principal) bool {
	return !message.RunID.Valid && message.AuthorKind == string(by.Kind) && message.AuthorID.String() == by.ID
}
