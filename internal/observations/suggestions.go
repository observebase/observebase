package observations

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/observebase/observebase/internal/activity"
	"github.com/observebase/observebase/internal/actor"
	"github.com/observebase/observebase/internal/auth"
	"github.com/observebase/observebase/internal/db/dbsqlc"
	"github.com/observebase/observebase/internal/folders"
	"github.com/observebase/observebase/internal/origin"
)

const (
	MaxOpenSuggestions = 100

	CodeTooManySuggestions = "too_many_suggestions"
)

var (
	ErrTooManySuggestions  = invalid(CodeTooManySuggestions, fmt.Sprintf("an observation holds at most %d open suggestions, and those that are out of date count too; reject or withdraw some first", MaxOpenSuggestions))
	ErrSuggestionOutOfDate = errors.New("the block was removed after this change was suggested, so the suggestion is out of date")
)

type SuggestedAction string

const (
	SuggestReplace SuggestedAction = "replace"
	SuggestRemove  SuggestedAction = "remove"
)

type ChangeSuggestion struct {
	ObservationID pgtype.UUID
	Version       int
	Action        SuggestedAction
	Body          json.RawMessage
	RunID         pgtype.UUID
}

type Suggestion struct {
	ID             string
	ObservationID  string
	BlockID        string
	BlockKind      Kind
	BaseVersion    int
	Action         SuggestedAction
	Body           json.RawMessage
	AgentText      bool
	State          SuggestionState
	OutOfDate      bool
	ThreadID       string
	Author         actor.Actor
	CreatedAt      time.Time
	DecidedBy      *actor.Actor
	DecidedAt      *time.Time
	AllowedActions []SuggestionAction
}

type suggestionEventData struct {
	blockEventData
	SuggestionID string          `json:"suggestion_id"`
	Action       SuggestedAction `json:"action"`
}

func checkSuggestion(in ChangeSuggestion) error {
	switch in.Action {
	case SuggestReplace:
		if len(in.Body) == 0 {
			return invalid(CodeInvalidBlock, "a suggestion to replace a block needs its new body")
		}
	case SuggestRemove:
		if len(in.Body) > 0 {
			return invalid(CodeInvalidBlock, "a suggestion to remove a block takes no body")
		}
	default:
		return invalid(CodeInvalidBlock, "action must be replace or remove")
	}
	return nil
}

func (s *Service) SuggestChange(ctx context.Context, by auth.Principal, blockID pgtype.UUID, in ChangeSuggestion) (Suggestion, error) {
	if err := checkSuggestion(in); err != nil {
		return Suggestion{}, err
	}
	var made Suggestion
	sight := s.access.Sight(by)
	err := s.changeContentBlock(ctx, by, blockID, in.RunID, func(q *dbsqlc.Queries, parent dbsqlc.Observation, current dbsqlc.ObservationBlock, abilities folders.Abilities, who actor.Actor) error {
		if in.ObservationID.Valid && in.ObservationID != parent.ID || !visibleTo(current, abilities, who) {
			return ErrNotFound
		}
		if !abilities.Comment {
			return folders.ErrForbidden
		}
		if BlockState(current.State) != BlockLive {
			return BlockMachine.Refuse(BlockState(current.State), BlockAction(SuggestionSuggest), can(abilities, authored(current, who)))
		}
		if err := staleVersion(ctx, q, sight, current, in.Version, abilities, who); err != nil {
			return err
		}
		row, err := s.insertSuggestion(ctx, q, parent, current, in, who)
		if err != nil {
			return err
		}
		made = suggestionOf(row, true, abilities, who)
		return appendSuggestionEvent(ctx, q, activity.TypeObservationChangeSuggested, parent, current, row, who)
	})
	if err != nil {
		return Suggestion{}, err
	}
	return s.resolvedSuggestion(ctx, sight, made)
}

func (s *Service) insertSuggestion(ctx context.Context, q *dbsqlc.Queries, parent dbsqlc.Observation, current dbsqlc.ObservationBlock, in ChangeSuggestion, who actor.Actor) (dbsqlc.ObservationSuggestion, error) {
	open, err := q.CountOpenSuggestions(ctx, parent.ID)
	if err != nil {
		return dbsqlc.ObservationSuggestion{}, fmt.Errorf("count open suggestions: %w", err)
	}
	if open >= MaxOpenSuggestions {
		return dbsqlc.ObservationSuggestion{}, ErrTooManySuggestions
	}
	var body json.RawMessage
	if in.Action == SuggestReplace {
		if body, err = normalBody(Kind(current.Kind), in.Body); err != nil {
			return dbsqlc.ObservationSuggestion{}, err
		}
		if err := s.placeBlock(ctx, q, parent, Kind(current.Kind), body, nil); err != nil {
			return dbsqlc.ObservationSuggestion{}, err
		}
	}
	cols, err := who.Columns()
	if err != nil {
		return dbsqlc.ObservationSuggestion{}, err
	}
	row, err := q.InsertSuggestion(ctx, dbsqlc.InsertSuggestionParams{
		ObservationID: parent.ID, BlockID: current.ID, BaseVersion: current.Version, Kind: current.Kind,
		Action: string(in.Action), Body: body, AgentText: agentWriter(who), RunID: cols.RunID,
		AuthorKind: cols.Kind, AuthorID: cols.ID, AuthorName: cols.Name, Origin: cols.Origin, OriginClient: cols.Client,
	})
	if err != nil {
		return dbsqlc.ObservationSuggestion{}, fmt.Errorf("insert suggestion: %w", err)
	}
	if bytes.Equal(row.Body, current.Body) {
		return dbsqlc.ObservationSuggestion{}, ErrNothingToUpdate
	}
	return row, nil
}

func (s *Service) Suggestions(ctx context.Context, by auth.Principal, observationID pgtype.UUID) ([]Suggestion, error) {
	_, _, abilities, err := s.open(ctx, by, observationID)
	if err != nil {
		return nil, err
	}
	q := s.store.db.Queries()
	rows, err := q.OpenSuggestions(ctx, observationID)
	if err != nil {
		return nil, fmt.Errorf("list open suggestions: %w", err)
	}
	viewer := actor.Of(by, origin.Origin{}, "")
	listed := make([]Suggestion, len(rows))
	authors := make([]*actor.Actor, len(rows))
	for i, row := range rows {
		listed[i] = suggestionOf(row.ObservationSuggestion, row.UpToDate, abilities, viewer)
		authors[i] = &listed[i].Author
	}
	return listed, actor.Resolve(ctx, q, s.access.Sight(by), authors...)
}

func suggestionOf(row dbsqlc.ObservationSuggestion, upToDate bool, abilities folders.Abilities, viewer actor.Actor) Suggestion {
	author := actorOf(row.AuthorKind, row.AuthorID, row.AuthorName, row.Origin, row.OriginClient, row.RunID)
	state := SuggestionState(row.State)
	suggestion := Suggestion{
		ID:             row.ID.String(),
		ObservationID:  row.ObservationID.String(),
		BlockID:        row.BlockID.String(),
		BlockKind:      Kind(row.Kind),
		BaseVersion:    int(row.BaseVersion),
		Action:         SuggestedAction(row.Action),
		Body:           row.Body,
		AgentText:      row.AgentText,
		State:          state,
		OutOfDate:      state == SuggestionOpen && !upToDate,
		ThreadID:       row.ThreadID.String(),
		Author:         author,
		CreatedAt:      row.CreatedAt.Time.UTC(),
		DecidedAt:      timePtr(row.DecidedAt),
		AllowedActions: SuggestionMachine.Allowed(state, can(abilities, author.Kind == viewer.Kind && author.ID == viewer.ID)),
	}
	if suggestion.OutOfDate {
		suggestion.AllowedActions = slices.DeleteFunc(suggestion.AllowedActions, func(a SuggestionAction) bool { return a == SuggestionAccept })
	}
	if row.DecidedAt.Valid {
		suggestion.DecidedBy = new(actorOf(row.DecidedByKind.String, row.DecidedByID, row.DecidedByName.String, pgtype.Text{}, pgtype.Text{}, pgtype.UUID{}))
	}
	return suggestion
}

func (s *Service) resolvedSuggestion(ctx context.Context, sight *actor.Sight, suggestion Suggestion) (Suggestion, error) {
	return suggestion, actor.Resolve(ctx, s.store.db.Queries(), sight, &suggestion.Author)
}

func suggestionByID(ctx context.Context, q *dbsqlc.Queries, id pgtype.UUID) (dbsqlc.ObservationSuggestion, error) {
	row, err := q.SuggestionByID(ctx, id)
	switch {
	case errors.Is(err, pgx.ErrNoRows):
		return dbsqlc.ObservationSuggestion{}, ErrNotFound
	case err != nil:
		return dbsqlc.ObservationSuggestion{}, fmt.Errorf("read a suggestion: %w", err)
	}
	return row, nil
}

func (s *Service) RejectSuggestion(ctx context.Context, by auth.Principal, id pgtype.UUID) (Suggestion, error) {
	return s.closeSuggestion(ctx, by, id, SuggestionReject, SuggestionRejected, activity.TypeObservationChangeRejected)
}

func (s *Service) WithdrawSuggestion(ctx context.Context, by auth.Principal, id pgtype.UUID) (Suggestion, error) {
	return s.closeSuggestion(ctx, by, id, SuggestionWithdraw, SuggestionWithdrawn, activity.TypeObservationChangeWithdrawn)
}

type decideFunc func(q *dbsqlc.Queries, parent dbsqlc.Observation, suggested dbsqlc.ObservationSuggestion, abilities folders.Abilities, who actor.Actor) (dbsqlc.ObservationSuggestion, error)

func (s *Service) decide(ctx context.Context, by auth.Principal, id pgtype.UUID, action SuggestionAction, fn decideFunc) (Suggestion, error) {
	located, err := suggestionByID(ctx, s.store.db.Queries(), id)
	if err != nil {
		return Suggestion{}, err
	}
	var decided Suggestion
	err = s.write(ctx, by, located.ObservationID, pgtype.UUID{}, func(q *dbsqlc.Queries, parent dbsqlc.Observation, abilities folders.Abilities, who actor.Actor) error {
		suggested, err := suggestionByID(ctx, q, id)
		if err != nil {
			return err
		}
		if state := SuggestionState(suggested.State); state != SuggestionOpen {
			return SuggestionMachine.Refuse(state, action, can(abilities, false))
		}
		mine := suggested.AuthorKind == string(who.Kind) && suggested.AuthorID.String() == who.ID
		if err := permit(SuggestionMachine, SuggestionOpen, action, can(abilities, mine)); err != nil {
			return err
		}
		row, err := fn(q, parent, suggested, abilities, who)
		if err != nil {
			return err
		}
		decided = suggestionOf(row, true, abilities, who)
		return nil
	})
	if err != nil {
		return Suggestion{}, err
	}
	return s.resolvedSuggestion(ctx, s.access.Sight(by), decided)
}

func (s *Service) closeSuggestion(ctx context.Context, by auth.Principal, id pgtype.UUID, action SuggestionAction, to SuggestionState, event string) (Suggestion, error) {
	return s.decide(ctx, by, id, action, func(q *dbsqlc.Queries, parent dbsqlc.Observation, suggested dbsqlc.ObservationSuggestion, _ folders.Abilities, who actor.Actor) (dbsqlc.ObservationSuggestion, error) {
		block, err := currentBlock(ctx, q, suggested.BlockID)
		if errors.Is(err, ErrNotFound) {
			block, err = dbsqlc.ObservationBlock{ID: suggested.BlockID, Kind: suggested.Kind}, nil
		}
		if err != nil {
			return dbsqlc.ObservationSuggestion{}, err
		}
		row, err := recordDecision(ctx, q, suggested, to, pgtype.Int4{}, who)
		if err != nil {
			return dbsqlc.ObservationSuggestion{}, err
		}
		return row, appendSuggestionEvent(ctx, q, event, parent, block, row, who)
	})
}

func recordDecision(ctx context.Context, q *dbsqlc.Queries, suggested dbsqlc.ObservationSuggestion, to SuggestionState, acceptedVersion pgtype.Int4, who actor.Actor) (dbsqlc.ObservationSuggestion, error) {
	cols, err := who.Columns()
	if err != nil {
		return dbsqlc.ObservationSuggestion{}, err
	}
	row, err := q.DecideSuggestion(ctx, dbsqlc.DecideSuggestionParams{
		ID: suggested.ID, State: string(to), DecidedByKind: cols.Kind, DecidedByID: cols.ID, DecidedByName: cols.Name, AcceptedVersion: acceptedVersion,
	})
	if err != nil {
		return dbsqlc.ObservationSuggestion{}, fmt.Errorf("decide a suggestion: %w", err)
	}
	return row, nil
}

func appendSuggestionEvent(ctx context.Context, q *dbsqlc.Queries, event string, parent dbsqlc.Observation, block dbsqlc.ObservationBlock, suggested dbsqlc.ObservationSuggestion, who actor.Actor) error {
	data, err := blockEvent(ctx, q, parent, block)
	if err != nil {
		return err
	}
	return appendEvent(ctx, q, event, who, parent.ID, suggestionEventData{blockEventData: data, SuggestionID: suggested.ID.String(), Action: SuggestedAction(suggested.Action)})
}
