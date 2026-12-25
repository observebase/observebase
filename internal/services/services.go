package services

import (
	"errors"
	"fmt"
	"net/url"
	"strings"
	"time"

	"github.com/jackc/pgx/v5/pgtype"

	"github.com/observebase/observebase/internal/usertext"
)

type OwnerKind string

const (
	OwnerUser      OwnerKind = "user"
	OwnerUserGroup OwnerKind = "user_group"
)

const (
	MaxNameRunes    = 200
	MaxLinks        = 20
	MaxMapEdges     = 2000
	maxLinkTitle    = 80
	maxLinkURLRunes = 2000
	maxOwnerChoices = 20
)

const CodeInvalid = "invalid_service"

var (
	ErrNotFound       = errors.New("service not found")
	ErrExists         = errors.New("a service with this name exists")
	ErrFull           = errors.New("5,000 services were already added; delete one first")
	ErrEmptyChange    = errors.New("give owner, links or both to change")
	ErrRoleTooLow     = errors.New("the caller's role does not allow this")
	errOwnerMalformed = &InvalidError{Message: "owner needs a kind, user or user_group, and the id of one"}
	errOwnerMissing   = &InvalidError{Message: "owner must name an active user or a user group of this workspace"}
)

type InvalidError struct {
	Message string
	Cause   error
}

func (e *InvalidError) Error() string { return e.Message }

func (e *InvalidError) Unwrap() error { return e.Cause }

func invalid(format string, args ...any) *InvalidError {
	return &InvalidError{Message: fmt.Sprintf(format, args...)}
}

type Owner struct {
	Kind OwnerKind `json:"kind"`
	ID   string    `json:"id"`
	Name string    `json:"name"`
}

type OwnerRef struct {
	Kind OwnerKind
	ID   pgtype.UUID
}

type Link struct {
	Title string `json:"title"`
	URL   string `json:"url"`
}

type Source struct {
	DatasourceUID string
	Signal        string
	FirstSeenAt   time.Time
	LastSeenAt    time.Time
}

type Service struct {
	ID      string
	Name    string
	Owner   *Owner
	Links   []Link
	Sources []Source
}

func (s Service) LastSeenAt() *time.Time {
	var last *time.Time
	for _, source := range s.Sources {
		if last == nil || source.LastSeenAt.After(*last) {
			last = &source.LastSeenAt
		}
	}
	return last
}

type Dependency struct {
	CallerID    string
	CalleeID    string
	Datasources []string
	FirstSeenAt time.Time
	LastSeenAt  time.Time
}

type Map struct {
	Services     []Service
	Dependencies []Dependency
	Truncated    bool
}

type Neighbour struct {
	Dependency
	Service Service
}

func (m Map) Around(id string) (calls, calledBy []Neighbour) {
	byID := make(map[string]Service, len(m.Services))
	for _, s := range m.Services {
		byID[s.ID] = s
	}
	for _, d := range m.Dependencies {
		switch id {
		case d.CallerID:
			calls = append(calls, Neighbour{Dependency: d, Service: byID[d.CalleeID]})
		case d.CalleeID:
			calledBy = append(calledBy, Neighbour{Dependency: d, Service: byID[d.CallerID]})
		}
	}
	return calls, calledBy
}

type ListFilter struct {
	Search string
	Owner  *OwnerRef
}

type Change struct {
	SetOwner bool
	Owner    *OwnerRef
	Links    *[]Link
}

func cleanName(raw string) (string, error) {
	name, err := usertext.Clean("name", raw, usertext.Line(MaxNameRunes))
	if err != nil {
		return "", &InvalidError{Message: err.Error(), Cause: err}
	}
	return name, nil
}

func cleanLinks(raw []Link) ([]Link, error) {
	if len(raw) > MaxLinks {
		return nil, invalid("links takes at most %d links", MaxLinks)
	}
	links := make([]Link, len(raw))
	for i, link := range raw {
		title, err := usertext.Clean("the title of a link", link.Title, usertext.Line(maxLinkTitle))
		if err != nil {
			return nil, &InvalidError{Message: err.Error(), Cause: err}
		}
		address, err := usertext.Clean("the url of a link", link.URL, usertext.Line(maxLinkURLRunes))
		if err != nil {
			return nil, &InvalidError{Message: err.Error(), Cause: err}
		}
		parsed, err := url.Parse(address)
		if err != nil || parsed.Host == "" || parsed.User != nil || !strings.EqualFold(parsed.Scheme, "https") && !strings.EqualFold(parsed.Scheme, "http") {
			return nil, invalid("the url of a link must be an http or https address without a username or password")
		}
		links[i] = Link{Title: title, URL: address}
	}
	return links, nil
}
