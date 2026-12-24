package conversations

import (
	"errors"
	"fmt"

	"github.com/jackc/pgx/v5"

	"github.com/observebase/observebase/internal/db"
)

var (
	ErrNotFound       = errors.New("comment not found")
	ErrTargetNotFound = errors.New("target not found")
	ErrNotAuthor      = errors.New("only a user can edit their own comment; an agent's reply cannot be edited")
	ErrNotStarter     = errors.New("a commenter can resolve only a thread they started; ask someone who can edit, or the user who started it")
	ErrCannotDelete   = errors.New("only the author of a comment, or someone who manages its folder, can delete it; an agent's reply can be deleted only by someone who manages the folder")
	ErrUnknownPanel   = errors.New("panel does not exist in that version")
	ErrUnknownVersion = errors.New("version does not exist on this dashboard")
	ErrTopLevel       = errors.New("an observation's page discussion is the top level of its conversation and is never resolved")
)

const CodeTopLevel = "top_level"

var errInvalidMention = &InvalidInputError{Code: CodeInvalidMention, Message: "you can mention only your own connected agents and service accounts that take runs"}

var errInvalidUser = &InvalidInputError{Code: CodeInvalidMention, Message: "a mentioned user does not exist or cannot see this; remove the mention or pick someone from the mentionable users"}

var (
	errInvalidBlock   = &InvalidInputError{Code: CodeInvalidBlock, Message: "block_id must be a block of this observation"}
	errInvalidReplyTo = &InvalidInputError{Code: CodeInvalidReplyTo, Message: "reply_to_id must be a message in this thread"}
)

type InvalidInputError struct {
	Code    string
	Message string
	Cause   error
}

func (e *InvalidInputError) Unwrap() error { return e.Cause }

func (e *InvalidInputError) Error() string {
	return e.Message
}

const (
	CodeInvalidTarget   = "invalid_target"
	CodeInvalidBody     = "invalid_body"
	CodeInvalidPanelID  = "invalid_panel_id"
	CodeInvalidVersion  = "invalid_version"
	CodeInvalidStatus   = "invalid_status"
	CodeTooManyMentions = "too_many_mentions"
	CodeNotAuthor       = "not_author"
	CodeNotStarter      = "not_starter"
	CodeUnknownPanel    = "unknown_panel"
	CodeUnknownVersion  = "unknown_version"
	CodeInvalidMention  = "invalid_mention"
	CodeTooManyAgents   = "too_many_agents"
	CodeInvalidBlock    = "invalid_block"
	CodeInvalidReplyTo  = "invalid_reply_to"
	CodeInvalidAnchor   = "invalid_anchor"
	CodeClientIDReused  = "client_id_reused"
	CodeInvalidTo       = "invalid_to"
	CodeInvalidClientID = "invalid_client_id"
	CodeWrongThread     = "invalid_thread"
)

func threadLookup(err error) error {
	switch {
	case err == nil:
		return nil
	case errors.Is(err, pgx.ErrNoRows):
		return ErrNotFound
	}
	return fmt.Errorf("get thread: %w", err)
}

func targetGone(err error) error {
	if db.IsForeignKeyViolation(err) {
		return ErrTargetNotFound
	}
	return err
}

func threadGone(err error) error {
	if errors.Is(err, ErrTargetNotFound) || db.IsForeignKeyViolation(err) {
		return ErrNotFound
	}
	return err
}
