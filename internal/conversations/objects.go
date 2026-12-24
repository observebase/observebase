package conversations

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/observebase/observebase/internal/anchor"
	"github.com/observebase/observebase/internal/auth"
	"github.com/observebase/observebase/internal/conversations/digest"
	"github.com/observebase/observebase/internal/conversations/subject"
	"github.com/observebase/observebase/internal/db"
	"github.com/observebase/observebase/internal/db/dbsqlc"
	"github.com/observebase/observebase/internal/folders"
	"github.com/observebase/observebase/internal/lifecycle"
	"github.com/observebase/observebase/internal/objects"
	"github.com/observebase/observebase/internal/revisions"
)

const (
	kindChat   = "chat"
	kindThread = "thread"

	stateChatActive = "active"
)

type Place struct {
	Folder     string
	AdminsOnly bool
	ReadOnly   bool
}

type AgentChatReader func(ctx context.Context, by auth.Principal, agent pgtype.UUID) (Place, error)

func (s *Service) ReadAgentChatsWith(read AgentChatReader) {
	s.agentChats = read
}

func (s *Service) Objects() []objects.Kind {
	return []objects.Kind{chatObjects{s}, threadObjects{s}}
}

type chatObjects struct{ s *Service }

func (chatObjects) Name() string { return kindChat }

func (k chatObjects) Card(ctx context.Context, p auth.Principal, ref objects.Ref, budget int) (objects.Card, error) {
	chat, err := k.s.readableChat(ctx, p, ref.ID)
	if err != nil {
		return objects.Card{}, err
	}
	rows, err := k.s.db.Queries().ListConversationThreadCards(ctx, dbsqlc.ListConversationThreadCardsParams{ConversationID: chat.row.ID, RowLimit: objects.MaxLinksPerKind})
	if err != nil {
		return objects.Card{}, fmt.Errorf("list the threads of a chat: %w", err)
	}
	var text strings.Builder
	fmt.Fprintf(&text, "Chat, %s, subject: %s.\n", chat.visibilityWords(), chat.row.SubjectKind)
	fmt.Fprintf(&text, "Last message: %s. Open threads: %d.", chat.row.LastMessageAt.Time.UTC().Format("2006-01-02T15:04:05Z"), chat.row.OpenThreads)
	card := objects.Card{
		Ref:        objects.Ref{Kind: kindChat, ID: chat.row.ID.String()},
		Title:      chat.title,
		Folder:     chat.place.Folder,
		AdminsOnly: chat.place.AdminsOnly,
	}
	if chat.subject.Kind != "" {
		card.Links = append(card.Links, chat.subject)
	}
	if len(rows) > 0 {
		text.WriteString("\nLatest threads:")
	}
	for _, row := range rows {
		if text.Len() > budget {
			break
		}
		fmt.Fprintf(&text, "\n- %s: %s", threadStatus(row.ResolvedAt), threadSummary(row.Digest, row.Body))
		card.Links = append(card.Links, objects.Ref{Kind: kindThread, ID: row.ID.String()})
	}
	card.Text = text.String()
	return card, nil
}

func (k chatObjects) State(ctx context.Context, p auth.Principal, ref objects.Ref) (lifecycle.View, error) {
	if _, err := k.s.readableChat(ctx, p, ref.ID); err != nil {
		return lifecycle.View{}, err
	}
	return lifecycle.ViewOf[string, string](stateChatActive, nil), nil
}

type threadObjects struct{ s *Service }

func (threadObjects) Name() string { return kindThread }

func (k threadObjects) Card(ctx context.Context, p auth.Principal, ref objects.Ref, _ int) (objects.Card, error) {
	row, chat, err := k.s.readableThreadCard(ctx, p, ref.ID)
	if err != nil {
		return objects.Card{}, err
	}
	words, panel, block := anchorOf(row.Refs, row.DashboardVersion)
	replies := "no replies"
	if row.Replies > 0 {
		replies = fmt.Sprintf("%d replies", row.Replies)
	}
	var text strings.Builder
	fmt.Fprintf(&text, "Thread, %s, %s", threadStatus(row.ResolvedAt), replies)
	if words != "" {
		fmt.Fprintf(&text, ", anchored to %s", words)
	}
	fmt.Fprintf(&text, ".\n%s", row.Body)
	if line := digestLine(row.Digest); line != "" {
		fmt.Fprintf(&text, "\nDigest: %s", line)
	}
	card := objects.Card{
		Ref:        objects.Ref{Kind: kindThread, ID: row.ID.String()},
		Title:      objects.Cut(firstLine(row.Body), titleBytes),
		Text:       text.String(),
		Links:      []objects.Ref{{Kind: kindChat, ID: row.ConversationID.String()}},
		Folder:     chat.place.Folder,
		AdminsOnly: chat.place.AdminsOnly,
	}
	if chat.subject.Kind != "" {
		card.Links = append(card.Links, chat.subject)
	}
	if row.DashboardID.Valid && panel != "" {
		card.Links = append(card.Links, objects.Ref{Kind: "panel", ID: panel, Parent: row.DashboardID.String()})
	}
	if chat.subject.Kind == "observation" && block != "" {
		card.Links = append(card.Links, objects.Ref{Kind: "block", ID: block, Parent: chat.subject.ID})
	}
	return card, nil
}

func (k threadObjects) State(ctx context.Context, p auth.Principal, ref objects.Ref) (lifecycle.View, error) {
	row, chat, err := k.s.readableThreadCard(ctx, p, ref.ID)
	if err != nil {
		return lifecycle.View{}, err
	}
	r := rights{Comment: chat.abilities.Comment, Edit: chat.abilities.Edit}
	if r.Comment {
		if r.Started, err = k.s.startedBy(ctx, k.s.db.Queries(), p, row.ID); err != nil {
			return lifecycle.View{}, err
		}
	}
	status := threadStatus(row.ResolvedAt)
	return lifecycle.ViewOf(status, allowedActions(status, r, false)), nil
}

const titleBytes = 120

type readableChat struct {
	row       dbsqlc.GetConversationCardRow
	title     string
	owner     string
	readOnly  bool
	subject   objects.Ref
	place     Place
	abilities folders.Abilities
}

func (c readableChat) visibilityWords() string {
	switch {
	case c.row.Visibility != visibilityPrivate:
		return "shared"
	case c.readOnly && c.owner != "":
		return "private to " + c.owner + ", read only for you"
	case c.readOnly:
		return "private, read only for you"
	}
	return "private"
}

func (s *Service) readableChat(ctx context.Context, by auth.Principal, rawID string) (readableChat, error) {
	id, err := db.ParseUUID(rawID)
	if err != nil {
		return readableChat{}, objects.ErrNotFound
	}
	row, err := s.db.Queries().GetConversationCard(ctx, id)
	switch {
	case errors.Is(err, pgx.ErrNoRows):
		return readableChat{}, objects.ErrNotFound
	case err != nil:
		return readableChat{}, fmt.Errorf("read a chat: %w", err)
	}
	if row.Visibility == visibilityPrivate {
		return s.readablePrivateChat(ctx, by, row)
	}
	view, err := s.subjectOf(ctx, by, row)
	if err != nil {
		return readableChat{}, err
	}
	title := row.Title.String
	if title == "" {
		title = "Discussion"
	}
	return readableChat{row: row, title: title, subject: view.ref, place: view.place, abilities: view.abilities}, nil
}

func (s *Service) readablePrivateChat(ctx context.Context, by auth.Principal, row dbsqlc.GetConversationCardRow) (readableChat, error) {
	if s.chats == nil {
		return readableChat{}, ErrChatsUnreadable
	}
	read, _, err := s.chats.Chat(ctx, by, row.ID)
	switch {
	case errors.Is(err, revisions.ErrChatNotFound):
		return readableChat{}, objects.ErrNotFound
	case err != nil:
		return readableChat{}, err
	}
	chat := readableChat{row: row, title: read.Title, readOnly: read.ReadOnly, abilities: folders.Abilities{View: true, Comment: !read.ReadOnly}}
	if read.ReadOnly {
		chat.owner = read.Owner.Name
	}
	view, err := s.subjectOf(ctx, by, row)
	switch {
	case errors.Is(err, objects.ErrNotFound):
		return chat, nil
	case err != nil:
		return readableChat{}, err
	}
	chat.subject, chat.place = view.ref, view.place
	return chat, nil
}

type subjectView struct {
	ref       objects.Ref
	place     Place
	abilities folders.Abilities
}

func (s *Service) subjectOf(ctx context.Context, by auth.Principal, row dbsqlc.GetConversationCardRow) (subjectView, error) {
	switch row.SubjectKind {
	case string(KindDashboard):
		return s.dashboardSubject(ctx, by, row.DashboardID, objects.Ref{Kind: string(KindDashboard), ID: row.DashboardID.String()})
	case string(KindProposal):
		dashboard, _, err := s.proposals.Access(ctx, by, row.ProposalID)
		if err != nil {
			return subjectView{}, hiddenSubject(err)
		}
		return s.dashboardSubject(ctx, by, dashboard, objects.Ref{Kind: string(KindProposal), ID: row.ProposalID.String()})
	case string(KindObservation):
		placement, err := s.observations.Access(ctx, by, row.ObservationID)
		switch {
		case err != nil:
			return subjectView{}, hiddenSubject(err)
		case !placement.Abilities.View:
			return subjectView{}, objects.ErrNotFound
		}
		return subjectView{
			ref:       objects.Ref{Kind: string(KindObservation), ID: row.ObservationID.String()},
			place:     Place{Folder: placement.Folder.String(), AdminsOnly: placement.AdminsOnly},
			abilities: placement.Abilities,
		}, nil
	case string(subject.Home):
		levels, err := s.access.Levels(ctx, by)
		if err != nil {
			return subjectView{}, hiddenSubject(err)
		}
		if abilities := levels.General(); abilities.View {
			return subjectView{abilities: abilities}, nil
		}
		return subjectView{}, objects.ErrNotFound
	case string(subject.Agent):
		if s.agentChats == nil {
			return subjectView{}, objects.ErrNotFound
		}
		place, err := s.agentChats(ctx, by, row.AgentID)
		if err != nil {
			return subjectView{}, hiddenSubject(err)
		}
		return subjectView{ref: objects.Ref{Kind: "custom_agent", ID: row.AgentID.String()}, place: place}, nil
	}
	return subjectView{}, objects.ErrNotFound
}

func (s *Service) dashboardSubject(ctx context.Context, by auth.Principal, dashboard pgtype.UUID, ref objects.Ref) (subjectView, error) {
	access, err := s.access.Dashboard(ctx, by, dashboard)
	switch {
	case err != nil:
		return subjectView{}, hiddenSubject(err)
	case !access.Abilities.View:
		return subjectView{}, objects.ErrNotFound
	}
	return subjectView{ref: ref, place: Place{Folder: access.Folder.ID.String(), AdminsOnly: access.Folder.AdminsOnly}, abilities: access.Abilities}, nil
}

func hiddenSubject(err error) error {
	if isHidden(err) || errors.Is(err, ErrNotFound) || errors.Is(err, ErrTargetNotFound) {
		return objects.ErrNotFound
	}
	return err
}

func (s *Service) readableThreadCard(ctx context.Context, by auth.Principal, rawID string) (dbsqlc.GetThreadCardRow, readableChat, error) {
	id, err := db.ParseUUID(rawID)
	if err != nil {
		return dbsqlc.GetThreadCardRow{}, readableChat{}, objects.ErrNotFound
	}
	row, err := s.db.Queries().GetThreadCard(ctx, id)
	switch {
	case errors.Is(err, pgx.ErrNoRows):
		return dbsqlc.GetThreadCardRow{}, readableChat{}, objects.ErrNotFound
	case err != nil:
		return dbsqlc.GetThreadCardRow{}, readableChat{}, fmt.Errorf("read a thread: %w", err)
	}
	chat, err := s.readableChat(ctx, by, row.ConversationID.String())
	if err != nil {
		return dbsqlc.GetThreadCardRow{}, readableChat{}, err
	}
	return row, chat, nil
}

func threadStatus(resolvedAt pgtype.Timestamptz) string {
	if resolvedAt.Valid {
		return StatusResolved
	}
	return StatusOpen
}

func digestLine(raw []byte) string {
	var d digest.Digest
	if len(raw) == 0 || json.Unmarshal(raw, &d) != nil || d.V != digest.Version {
		return ""
	}
	return d.Line()
}

func threadSummary(raw []byte, body string) string {
	if line := digestLine(raw); line != "" {
		return line
	}
	return objects.Cut(firstLine(body), digest.MaxText)
}

func firstLine(s string) string {
	line, _, _ := strings.Cut(strings.TrimSpace(s), "\n")
	return line
}

func anchorOf(refs []byte, version pgtype.Int4) (words, panel, block string) {
	var parsed struct {
		Anchor map[string]json.RawMessage `json:"anchor"`
	}
	_ = json.Unmarshal(refs, &parsed)
	text := func(key string) string {
		var value string
		_ = json.Unmarshal(parsed.Anchor[key], &value)
		delete(parsed.Anchor, key)
		return value
	}
	panel, block = text("panel_id"), text("block_id")
	annotation := text("annotation_id")
	var parts []string
	if version.Valid {
		parts = append(parts, fmt.Sprintf("version %d", version.Int32))
	}
	if panel != "" {
		parts = append(parts, "panel "+panel)
	}
	if block != "" {
		parts = append(parts, "block "+block)
	}
	if annotation != "" {
		parts = append(parts, "annotation "+annotation)
	}
	if len(parsed.Anchor) > 0 {
		if raw, err := json.Marshal(parsed.Anchor); err == nil {
			if point, err := anchor.Parse(string(raw)); err == nil {
				parts = append(parts, point.Describe())
			}
		}
	}
	return strings.Join(parts, ", "), panel, block
}
