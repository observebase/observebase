package savedsearches

import (
	"errors"
	"net/url"
	"strings"
	"time"

	"github.com/jackc/pgx/v5/pgtype"

	"github.com/observebase/observebase/internal/actor"
	"github.com/observebase/observebase/internal/folders"
	"github.com/observebase/observebase/internal/links"
)

type Kind string

const (
	KindLogs    Kind = "logs"
	KindTraces  Kind = "traces"
	KindMetrics Kind = "metrics"
)

func (k Kind) Valid() bool {
	return k == KindLogs || k == KindTraces || k == KindMetrics
}

const ModeTable = "table"

const (
	CodeInvalid               = "invalid_saved_search"
	CodeQueryInvalid          = "query_invalid"
	CodeUnknownDatasource     = "unknown_datasource"
	CodeUnsupportedDatasource = "unsupported_datasource"
)

var (
	ErrNotFound        = errors.New("saved search not found")
	ErrFolderNotFound  = errors.New("folder not found")
	ErrInvalidCursor   = errors.New("invalid cursor")
	ErrNothingToUpdate = errors.New("give a title, folder_id, query, filters, from or to to change")
)

type InvalidInputError struct {
	Code    string
	Message string
	Cause   error
}

func (e *InvalidInputError) Error() string { return e.Message }

func (e *InvalidInputError) Unwrap() error { return e.Cause }

type Filters struct {
	Columns []string `json:"columns,omitempty"`
	Service string   `json:"service,omitempty"`
	Span    string   `json:"span,omitempty"`
	Min     string   `json:"min,omitempty"`
	Max     string   `json:"max,omitempty"`
	Errors  bool     `json:"errors,omitempty"`
	Mode    string   `json:"mode,omitempty"`
}

type SavedSearch struct {
	ID            string
	Kind          Kind
	Title         string
	DatasourceUID string
	Query         *string
	Filters       Filters
	From, To      string
	FolderID      string
	Actor         actor.Actor
	CreatedAt     time.Time
	UpdatedAt     time.Time
	Folder        folders.Folder
	Abilities     folders.Abilities
	URL           string
}

type CreateInput struct {
	Kind          Kind
	Title         string
	DatasourceUID string
	Query         *string
	Filters       []byte
	From, To      string
	FolderID      pgtype.UUID
}

type UpdateInput struct {
	Title    *string
	FolderID pgtype.UUID
	Query    *string
	Filters  []byte
	From, To *string
}

func (in UpdateInput) changesContent() bool {
	return in.Query != nil || len(in.Filters) > 0 || in.From != nil || in.To != nil
}

type ListFilter struct {
	Kind     Kind
	FolderID pgtype.UUID
}

type Listing struct {
	SavedSearches []SavedSearch
	NextCursor    string
	Total         int
}

func URL(base *url.URL, s SavedSearch) string {
	switch s.Kind {
	case KindLogs:
		return links.Logs(base, s.DatasourceUID, s.address())
	case KindMetrics:
		return links.Metrics(base, s.DatasourceUID, s.address())
	}
	return links.Traces(base, s.DatasourceUID, s.address())
}

func (s SavedSearch) address() url.Values {
	query := url.Values{"from": {s.From}, "to": {s.To}}
	if s.Query != nil {
		query.Set("q", *s.Query)
	}
	switch s.Kind {
	case KindLogs:
		if len(s.Filters.Columns) > 0 {
			query.Set("cols", strings.Join(s.Filters.Columns, ","))
		}
		return query
	case KindMetrics:
		if s.Filters.Mode == ModeTable {
			query.Set("mode", ModeTable)
		}
		return query
	}
	for name, value := range map[string]string{"service": s.Filters.Service, "span": s.Filters.Span, "min": s.Filters.Min, "max": s.Filters.Max} {
		if value != "" {
			query.Set(name, value)
		}
	}
	if s.Filters.Errors {
		query.Set("errors", "1")
	}
	return query
}
