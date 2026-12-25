package services

import (
	"errors"
	"time"

	"github.com/jackc/pgx/v5/pgtype"
)

type OwnerKind string

const (
	OwnerUser      OwnerKind = "user"
	OwnerUserGroup OwnerKind = "user_group"
)

const MaxMapEdges = 2000

var (
	ErrNotFound       = errors.New("service not found")
	errOwnerMalformed = errors.New("owner needs a kind, user or user_group, and the id of one")
)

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
	ID        string
	Name      string
	Owner     *Owner
	Links     []Link
	Sources   []Source
	CreatedAt time.Time
	UpdatedAt time.Time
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
