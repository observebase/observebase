package conversations

import (
	"context"
	"encoding/json"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5/pgtype"

	"github.com/observebase/observebase/internal/actor"
	"github.com/observebase/observebase/internal/anchor"
	"github.com/observebase/observebase/internal/auth"
	"github.com/observebase/observebase/internal/conversations/subject"
	"github.com/observebase/observebase/internal/db/dbsqlc"
	"github.com/observebase/observebase/internal/lifecycle"
	"github.com/observebase/observebase/internal/origin"
	"github.com/observebase/observebase/internal/revisions"
)

const (
	StatusOpen     = "open"
	StatusResolved = "resolved"
	StatusAll      = "all"
)

type Thread struct {
	ID                string
	Target            Target
	DashboardID       string
	Version           *int
	PanelID           string
	PanelPresent      bool
	Status            string
	AllowedActions    []string
	Unread            bool
	CreatedAt         time.Time
	UpdatedAt         time.Time
	ResolvedAt        *time.Time
	ResolvedBy        *actor.Actor
	ResolvedByVersion *int
	Anchor            *anchor.Anchor
	BlockID           string
	Agent             *revisions.Assignee
	AgentOff          bool
	AgentState        AgentState
	Asking            bool
}

func (t Thread) recipientState() threadAgent {
	return threadAgent{Agent: t.Agent, Off: t.AgentOff}
}

type Message struct {
	ID          string
	ThreadID    string
	IsRoot      bool
	Body        string
	Author      actor.Actor
	AuthorEmail string
	CreatedAt   time.Time
	UpdatedAt   time.Time
	EditedAt    *time.Time
	Mentions    []Mention
	CanEdit     bool
	CanDelete   bool
	BlockID     string
	ReplyTo     *ReplyTo
	Run         *StartedRun
	Answer      *Answer
	Reactions   []Reaction
	Question    *revisions.QuestionView
}

type ReplyTo struct {
	ID      string
	Author  actor.Actor
	Excerpt string
}

type rights struct {
	Comment, Edit, Started bool
}

func (r rights) can(w lifecycle.Who) bool {
	switch w {
	case lifecycle.Commenter:
		return r.Comment
	case lifecycle.Requester:
		return r.Comment && r.Started
	case lifecycle.Editor:
		return r.Edit
	}
	return false
}

func (sc scope) rights(started bool) rights {
	return rights{Comment: sc.abilities.Comment, Edit: sc.abilities.Edit, Started: started}
}

func threadOf(row threadRoot, latestPanels map[string]struct{}, r rights) Thread {
	_, present := latestPanels[row.PanelID.String]
	t := Thread{
		ID:             row.ID.String(),
		Target:         targetOf(row),
		PanelID:        row.PanelID.String,
		PanelPresent:   !row.PanelID.Valid || present,
		Status:         row.Status,
		AllowedActions: allowedActions(row.Status, r, isTopLevel(row)),
		CreatedAt:      row.CreatedAt.Time.UTC(),
		UpdatedAt:      row.UpdatedAt.Time.UTC(),
	}
	if row.DashboardID.Valid {
		t.DashboardID = row.DashboardID.String()
	}
	if row.DashboardVersion.Valid {
		version := int(row.DashboardVersion.Int32)
		t.Version = &version
	}
	if row.ResolvedAt.Valid {
		at := row.ResolvedAt.Time.UTC()
		t.ResolvedAt = &at
	}
	if row.ResolvedByKind.Valid {
		resolver := actor.FromColumns(actor.Columns{
			Kind:   row.ResolvedByKind.String,
			ID:     row.ResolvedByID,
			Name:   row.ResolvedByName.String,
			Origin: row.ResolvedOrigin,
			Client: row.ResolvedOriginClient,
			RunID:  row.ResolvedRunID,
		})
		t.ResolvedBy = &resolver
	}
	if row.ResolvedByVersion.Valid {
		version := int(row.ResolvedByVersion.Int32)
		t.ResolvedByVersion = &version
	}
	if len(row.Anchor) > 0 {
		var at anchor.Anchor
		if json.Unmarshal(row.Anchor, &at) == nil {
			t.Anchor = &at
		}
	}
	if row.BlockID.Valid {
		t.BlockID = row.BlockID.String()
	}
	if row.AgentKind.Valid {
		t.Agent = &revisions.Assignee{Kind: revisions.AssigneeKind(row.AgentKind.String), ID: row.AgentID}
	}
	t.AgentOff = row.AgentOff
	t.AgentState = t.recipientState().state()
	return t
}

func messageOf(row threadMessage, mentions []Mention, reader auth.Principal, canComment bool) Message {
	m := Message{
		ID:       row.ID.String(),
		ThreadID: row.ThreadID.String(),
		IsRoot:   row.IsRoot,
		Body:     row.Body,
		Author: actor.FromColumns(actor.Columns{
			Kind:   row.AuthorKind,
			ID:     row.AuthorID,
			Name:   row.AuthorName,
			Origin: row.Origin,
			Client: row.OriginClient,
			RunID:  row.RunID,
		}),
		AuthorEmail: row.AuthorEmail.String,
		CreatedAt:   row.CreatedAt.Time.UTC(),
		UpdatedAt:   row.UpdatedAt.Time.UTC(),
		Mentions:    mentions,
		CanEdit:     canComment && !row.RunID.Valid && row.AuthorKind == string(reader.Kind) && row.AuthorID.String() == reader.ID,
	}
	if row.ObservationBlockID.Valid {
		m.BlockID = row.ObservationBlockID.String()
	}
	if row.EditedAt.Valid {
		at := row.EditedAt.Time.UTC()
		m.EditedAt = &at
	}
	return m
}

func replyToOf(row dbsqlc.ListReplyQuotesRow) *ReplyTo {
	return &ReplyTo{
		ID: row.QuotedID.String(),
		Author: actor.FromColumns(actor.Columns{
			Kind:   row.AuthorKind,
			ID:     row.AuthorID,
			Name:   row.AuthorName,
			Origin: row.Origin,
			Client: row.OriginClient,
			RunID:  row.RunID,
		}),
		Excerpt: row.Excerpt,
	}
}

func actorOf(ctx context.Context, by auth.Principal) actor.Actor {
	return actor.Of(by, origin.From(ctx), "")
}

type threadRoot = dbsqlc.ThreadRootsRow

func getThread(ctx context.Context, q *dbsqlc.Queries, id pgtype.UUID) (threadRoot, error) {
	return subject.Thread(ctx, q, id)
}

func getThreadOfMessage(ctx context.Context, q *dbsqlc.Queries, id pgtype.UUID) (threadRoot, error) {
	thread, err := q.GetThreadOfMessage(ctx, id)
	if err != nil {
		return threadRoot{}, err
	}
	return getThread(ctx, q, thread)
}

func threadsByID(ctx context.Context, q *dbsqlc.Queries, ids []pgtype.UUID) (map[pgtype.UUID]threadRoot, error) {
	rows, err := q.ThreadRoots(ctx, ids)
	if err != nil {
		return nil, fmt.Errorf("read thread roots: %w", err)
	}
	byID := make(map[pgtype.UUID]threadRoot, len(rows))
	for _, r := range rows {
		byID[r.ID] = r
	}
	return byID, nil
}
