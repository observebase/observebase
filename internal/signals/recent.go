package signals

import (
	"context"
	"errors"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/jackc/pgx/v5/pgtype"

	"github.com/observebase/observebase/internal/auth"
	"github.com/observebase/observebase/internal/datasource"
	"github.com/observebase/observebase/internal/db"
	"github.com/observebase/observebase/internal/db/dbsqlc"
	"github.com/observebase/observebase/pkg/telemetry"
)

const (
	MaxRecentPerSignal = 20
	DefaultRecentLimit = 5
	MaxRecentLimit     = 20

	maxRecentQuery    = 10_000
	maxRecentQuestion = 2_000
	maxRecentName     = 200
)

var (
	ErrNotAUser = errors.New("recent searches belong to signed-in users")
	ErrNoSource = errors.New("no datasource of that signal that the caller can query")
	ErrNoRecent = errors.New("no recent search of the caller has that id")
)

type RecentSearch struct {
	ID             string     `json:"-"`
	Signal         string     `json:"signal"`
	DatasourceUID  string     `json:"datasource_uid"`
	Language       string     `json:"language"`
	Query          string     `json:"query"`
	Question       string     `json:"question,omitempty"`
	From           *time.Time `json:"from,omitempty"`
	To             *time.Time `json:"to,omitempty"`
	ConversationID string     `json:"conversation_id,omitempty"`
	At             time.Time  `json:"-"`
}

func (r RecentSearch) validate() error {
	if !slices.Contains([]string{telemetry.Logs, telemetry.Traces, telemetry.Metrics}, r.Signal) {
		return invalidf("signal must be logs, traces or metrics")
	}
	if r.DatasourceUID == "" || len(r.DatasourceUID) > maxRecentName {
		return invalidf("datasource_uid must be a datasource uid")
	}
	if r.Language == "" || len(r.Language) > maxRecentName {
		return invalidf("language must name the query language")
	}
	if err := r.validateText(); err != nil {
		return err
	}
	return r.validateRange()
}

func (r RecentSearch) validateText() error {
	if strings.TrimSpace(r.Query) == "" || len(r.Query) > maxRecentQuery || !plainText(r.Query) {
		return invalidf("query must be text of at most 10000 bytes")
	}
	if len(r.Question) > maxRecentQuestion || !plainText(r.Question) {
		return invalidf("question must be text of at most 2000 bytes")
	}
	return nil
}

func (r RecentSearch) validateRange() error {
	if r.From != nil && r.To != nil && !r.From.Before(*r.To) {
		return invalidf("from must be before to")
	}
	if _, err := db.ParseUUID(r.ConversationID); r.ConversationID != "" && err != nil {
		return invalidf("conversation_id must be a uuid")
	}
	return nil
}

func plainText(text string) bool { return utf8.ValidString(text) && !strings.ContainsRune(text, 0) }

func (s *Service) RecordSearch(ctx context.Context, by auth.Principal, search RecentSearch) error {
	if err := search.validate(); err != nil {
		return err
	}
	if by.Kind != auth.KindUser {
		return ErrNotAUser
	}
	if !s.canSearch(ctx, search) {
		return ErrNoSource
	}
	userID, err := db.ParseUUID(by.ID)
	if err != nil {
		return err
	}
	var conversationID pgtype.UUID
	if search.ConversationID != "" {
		if conversationID, err = db.ParseUUID(search.ConversationID); err != nil {
			return err
		}
	}
	row := dbsqlc.RecordRecentSearchParams{
		UserID: userID, Signal: search.Signal, DatasourceUid: search.DatasourceUID, Language: search.Language,
		Query: search.Query, Question: search.Question, TimeFrom: timestamptz(search.From), TimeTo: timestamptz(search.To),
		ConversationID: conversationID,
	}
	return s.deps.DB.InTx(ctx, func(q *dbsqlc.Queries) error {
		if err := q.RecordRecentSearch(ctx, row); err != nil {
			return err
		}
		return q.TrimRecentSearches(ctx, dbsqlc.TrimRecentSearchesParams{UserID: userID, Signal: search.Signal, Keep: MaxRecentPerSignal})
	})
}

func (s *Service) canSearch(ctx context.Context, search RecentSearch) bool {
	return slices.ContainsFunc(s.deps.Datasources.Visible(ctx), func(in datasource.Instance) bool {
		return in.UID == search.DatasourceUID && slices.Contains(datasource.SignalsOf(in.Datasource), search.Signal)
	})
}

func (s *Service) RecentSearches(ctx context.Context, by auth.Principal, signal string, limit int) ([]RecentSearch, error) {
	if !slices.Contains([]string{telemetry.Logs, telemetry.Traces, telemetry.Metrics}, signal) {
		return nil, invalidf("signal must be logs, traces or metrics")
	}
	if limit < 1 || limit > MaxRecentLimit {
		return nil, invalidf("limit must be between 1 and 20")
	}
	if by.Kind != auth.KindUser {
		return nil, ErrNotAUser
	}
	userID, err := db.ParseUUID(by.ID)
	if err != nil {
		return nil, err
	}
	rows, err := s.deps.DB.Queries().ListRecentSearches(ctx, dbsqlc.ListRecentSearchesParams{UserID: userID, Signal: signal, RowLimit: int32(limit)})
	if err != nil {
		return nil, err
	}
	out := make([]RecentSearch, 0, len(rows))
	for _, row := range rows {
		search := RecentSearch{
			ID: row.ID.String(), Signal: row.Signal, DatasourceUID: row.DatasourceUid, Language: row.Language,
			Query: row.Query, Question: row.Question, From: timeOf(row.TimeFrom), To: timeOf(row.TimeTo), At: row.UpdatedAt.Time,
		}
		if row.ConversationID.Valid {
			search.ConversationID = row.ConversationID.String()
		}
		out = append(out, search)
	}
	return out, nil
}

func (s *Service) DeleteRecentSearch(ctx context.Context, by auth.Principal, id string) error {
	searchID, err := db.ParseUUID(id)
	if err != nil {
		return invalidf("id must be a uuid")
	}
	if by.Kind != auth.KindUser {
		return ErrNotAUser
	}
	userID, err := db.ParseUUID(by.ID)
	if err != nil {
		return err
	}
	deleted, err := s.deps.DB.Queries().DeleteRecentSearch(ctx, dbsqlc.DeleteRecentSearchParams{ID: searchID, UserID: userID})
	if err != nil {
		return err
	}
	if deleted == 0 {
		return ErrNoRecent
	}
	return nil
}

func (s *Service) ClearRecentSearches(ctx context.Context, by auth.Principal) error {
	if by.Kind != auth.KindUser {
		return ErrNotAUser
	}
	userID, err := db.ParseUUID(by.ID)
	if err != nil {
		return err
	}
	return s.deps.DB.Queries().DeleteRecentSearches(ctx, userID)
}

func timestamptz(t *time.Time) pgtype.Timestamptz {
	if t == nil {
		return pgtype.Timestamptz{}
	}
	return pgtype.Timestamptz{Time: *t, Valid: true}
}

func timeOf(t pgtype.Timestamptz) *time.Time {
	if !t.Valid {
		return nil
	}
	utc := t.Time.UTC()
	return &utc
}
