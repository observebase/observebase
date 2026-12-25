package knowledge

import (
	"context"
	"errors"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/observebase/observebase/internal/actor"
	"github.com/observebase/observebase/internal/auth"
	"github.com/observebase/observebase/internal/db"
	"github.com/observebase/observebase/internal/db/dbsqlc"
	"github.com/observebase/observebase/internal/folders"
	"github.com/observebase/observebase/internal/grantmode"
	"github.com/observebase/observebase/internal/httpapi"
	"github.com/observebase/observebase/internal/origin"
)

const (
	KindRunbook = "runbook"
	KindLesson  = "lesson"

	MaxTitleRunes   = 120
	MaxBodyRunes    = 8000
	MaxServices     = 10
	MaxServiceRunes = 200
	maxRelevant     = 8
	maxRelevantText = 4000
)

type Action string

const (
	ActionEdit    Action = "edit"
	ActionDelete  Action = "delete"
	ActionSuggest Action = "suggest"
)

var (
	ErrNotFound    = errors.New("knowledge not found")
	ErrForbidden   = folders.ErrForbidden
	ErrPersonOnly  = errors.New("only a signed-in user can change knowledge; suggest the change instead")
	ErrProvisioned = errors.New("this entry comes from a file in the server's provisioning directory; change that file instead")
)

type InvalidError struct {
	Err error
}

func (e *InvalidError) Error() string { return e.Err.Error() }

func (e *InvalidError) Unwrap() error { return e.Err }

type ChangedError struct {
	Version int
}

func (e *ChangedError) Error() string {
	return "someone changed this entry since you read it; read it again"
}

type Summary struct {
	ID             string
	Kind           string
	Title          string
	Services       []string
	Version        int
	Author         actor.Actor
	ApprovedBy     string
	SourcePath     string
	SourceGone     bool
	CreatedAt      time.Time
	UpdatedAt      time.Time
	AllowedActions []Action
}

type Entry struct {
	Summary
	Body string
}

type ListQuery struct {
	Kind    string
	Service string
	Words   string
	After   *httpapi.TimeCursor
	Limit   int
}

type Page struct {
	Entries    []Summary
	Next       *httpapi.TimeCursor
	CanCreate  bool
	CanSuggest bool
}

type Service struct {
	db     *db.DB
	access *folders.Access
}

func New(database *db.DB, access *folders.Access) *Service {
	return &Service{db: database, access: access}
}

func ValidKind(kind string) bool { return kind == KindRunbook || kind == KindLesson }

type Place struct {
	Folder    folders.Folder
	Abilities folders.Abilities
}

func (s *Service) Place(ctx context.Context, by auth.Principal) (Place, error) {
	levels, err := s.access.Levels(ctx, by)
	if err != nil {
		return Place{}, err
	}
	for _, f := range levels.Folders() {
		if f.General {
			return Place{Folder: f, Abilities: levels.Of(f.ID)}, nil
		}
	}
	return Place{}, nil
}

func ByPerson(ctx context.Context, by auth.Principal) bool {
	return by.Kind == auth.KindUser && actor.In(ctx, by, "").RunID == "" && origin.From(ctx).Kind != origin.MCP && grantmode.From(ctx) != grantmode.Propose
}

func (s *Service) mayEdit(ctx context.Context, by auth.Principal) error {
	place, err := s.Place(ctx, by)
	switch {
	case err != nil:
		return err
	case !place.Abilities.View:
		return ErrNotFound
	case !place.Abilities.Edit:
		return ErrForbidden
	case !ByPerson(ctx, by):
		return ErrPersonOnly
	}
	return nil
}

func (s *Service) Create(ctx context.Context, by auth.Principal, in Input) (Entry, error) {
	if err := s.mayEdit(ctx, by); errors.Is(err, ErrNotFound) {
		return Entry{}, ErrForbidden
	} else if err != nil {
		return Entry{}, err
	}
	in, err := Clean(in)
	if err != nil {
		return Entry{}, err
	}
	who := actor.In(ctx, by, "")
	return s.writeTx(ctx, by, func(q *dbsqlc.Queries) (dbsqlc.Knowledge, error) {
		return Insert(ctx, q, in, who, who)
	})
}

func (s *Service) Update(ctx context.Context, by auth.Principal, id pgtype.UUID, version int, fields Fields) (Entry, error) {
	if err := s.mayEdit(ctx, by); err != nil {
		return Entry{}, err
	}
	return s.writeTx(ctx, by, func(q *dbsqlc.Queries) (dbsqlc.Knowledge, error) {
		before, err := LockAt(ctx, q, id, version)
		if err != nil {
			return before, err
		}
		next, err := Clean(fields.On(InputOf(before)))
		if err != nil {
			return before, err
		}
		return Change(ctx, q, before, next, actor.In(ctx, by, ""))
	})
}

func (s *Service) writeTx(ctx context.Context, by auth.Principal, write func(*dbsqlc.Queries) (dbsqlc.Knowledge, error)) (Entry, error) {
	var row dbsqlc.Knowledge
	err := s.db.InTx(ctx, func(q *dbsqlc.Queries) error {
		var err error
		row, err = write(q)
		return err
	})
	if err != nil {
		return Entry{}, err
	}
	return s.entry(ctx, by, row)
}

func (s *Service) Delete(ctx context.Context, by auth.Principal, id pgtype.UUID) error {
	if err := s.mayEdit(ctx, by); err != nil {
		return err
	}
	return s.db.InTx(ctx, func(q *dbsqlc.Queries) error {
		row, err := lock(ctx, q, id)
		if err != nil {
			return err
		}
		if fromFile(row) {
			return ErrProvisioned
		}
		if err := q.DeleteKnowledge(ctx, id); err != nil {
			return err
		}
		return deleted(ctx, q, actor.In(ctx, by, ""), row)
	})
}

func (s *Service) Get(ctx context.Context, by auth.Principal, id pgtype.UUID) (Entry, error) {
	row, err := s.db.Queries().GetKnowledge(ctx, id)
	if errors.Is(err, pgx.ErrNoRows) {
		return Entry{}, ErrNotFound
	}
	if err != nil {
		return Entry{}, err
	}
	return s.entry(ctx, by, row)
}

func (s *Service) entry(ctx context.Context, by auth.Principal, row dbsqlc.Knowledge) (Entry, error) {
	place, err := s.Place(ctx, by)
	if err != nil {
		return Entry{}, err
	}
	if !place.Abilities.View {
		return Entry{}, ErrNotFound
	}
	entry := Entry{Summary: summaryOf(ctx, by, row, place.Abilities), Body: row.Body}
	return entry, actor.Resolve(ctx, s.db.Queries(), s.access.Sight(by), &entry.Author)
}

func (s *Service) List(ctx context.Context, by auth.Principal, query ListQuery) (Page, error) {
	place, err := s.Place(ctx, by)
	if err != nil || !place.Abilities.View {
		return Page{}, err
	}
	page := Page{CanCreate: place.Abilities.Edit && ByPerson(ctx, by), CanSuggest: place.Abilities.Comment}
	params := dbsqlc.ListKnowledgeParams{
		Kind: optional(query.Kind), Service: optional(query.Service), Words: optional(query.Words), RowLimit: httpapi.Int32(query.Limit + 1),
	}
	if query.After != nil {
		params.CursorTime, params.CursorID = pgtype.Timestamptz{Time: query.After.Time, Valid: true}, query.After.ID
	}
	rows, err := s.db.Queries().ListKnowledge(ctx, params)
	if err != nil {
		return Page{}, err
	}
	if len(rows) > query.Limit {
		rows = rows[:query.Limit]
		last := rows[query.Limit-1]
		page.Next = &httpapi.TimeCursor{Time: last.UpdatedAt.Time, ID: last.ID}
	}
	authors := make([]*actor.Actor, len(rows))
	page.Entries = make([]Summary, len(rows))
	for i, r := range rows {
		page.Entries[i] = summaryOf(ctx, by, r, place.Abilities)
		authors[i] = &page.Entries[i].Author
	}
	return page, actor.Resolve(ctx, s.db.Queries(), s.access.Sight(by), authors...)
}

func (s *Service) Relevant(ctx context.Context, by auth.Principal, services []string, text string) ([]Summary, error) {
	place, err := s.Place(ctx, by)
	if err != nil || !place.Abilities.View {
		return nil, err
	}
	names := make([]string, len(services))
	for i, name := range services {
		names[i] = strings.ToLower(name)
	}
	if runes := []rune(text); len(runes) > maxRelevantText {
		text = string(runes[:maxRelevantText])
	}
	rows, err := s.db.Queries().RelevantKnowledge(ctx, dbsqlc.RelevantKnowledgeParams{Services: names, Words: text, RowLimit: maxRelevant})
	if err != nil {
		return nil, err
	}
	out := make([]Summary, 0, len(rows))
	for _, r := range rows {
		out = append(out, Summary{ID: r.ID.String(), Kind: r.Kind, Title: r.Title, Services: r.Services})
	}
	return out, nil
}

func optional(s string) pgtype.Text { return pgtype.Text{String: s, Valid: s != ""} }

func fromFile(r dbsqlc.Knowledge) bool { return r.SourcePath.Valid && !r.SourceGone }

func summaryOf(ctx context.Context, by auth.Principal, r dbsqlc.Knowledge, abilities folders.Abilities) Summary {
	author := actor.FromColumns(actor.Columns{Kind: r.CreatedByKind, ID: r.CreatedByID, Name: r.CreatedByName, Origin: r.Origin, Client: r.OriginClient, RunID: r.RunID})
	return Summary{
		ID: r.ID.String(), Kind: r.Kind, Title: r.Title, Services: r.Services, Version: int(r.Version),
		Author: author, ApprovedBy: r.ApprovedByName.String, SourcePath: r.SourcePath.String, SourceGone: r.SourceGone,
		CreatedAt: r.CreatedAt.Time.UTC(), UpdatedAt: r.UpdatedAt.Time.UTC(),
		AllowedActions: allowedActions(ctx, by, r, abilities),
	}
}

func allowedActions(ctx context.Context, by auth.Principal, r dbsqlc.Knowledge, abilities folders.Abilities) []Action {
	actions := []Action{}
	if fromFile(r) {
		return actions
	}
	if abilities.Edit && ByPerson(ctx, by) {
		actions = append(actions, ActionEdit, ActionDelete)
	}
	if abilities.Comment {
		actions = append(actions, ActionSuggest)
	}
	return actions
}
