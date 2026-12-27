package activity

import (
	"context"
	"errors"
	"fmt"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/observebase/observebase/internal/audit"
	"github.com/observebase/observebase/internal/auth"
	"github.com/observebase/observebase/internal/db"
	"github.com/observebase/observebase/internal/db/dbsqlc"
	"github.com/observebase/observebase/internal/folders"
	"github.com/observebase/observebase/internal/health/repairprompt"
	"github.com/observebase/observebase/internal/httpapi"
)

type View string

const (
	ViewForYou     View = "for_you"
	ViewEverything View = "everything"
	ViewProposals  View = "proposals"
	ViewMentions   View = "mentions"
)

var Views = []View{ViewForYou, ViewEverything, ViewProposals, ViewMentions}

type Triage string

const (
	TriageOpen   Triage = "open"
	TriageUnread Triage = "unread"
	TriageDone   Triage = "done"
)

var Triages = []Triage{TriageOpen, TriageUnread, TriageDone}

func ParseTriage(s string) (Triage, bool) {
	for _, f := range Triages {
		if string(f) == s {
			return f, true
		}
	}
	return "", false
}

type Reason string

const (
	ReasonProposal         Reason = "proposal"
	ReasonRequestedBlock   Reason = "requested_block"
	ReasonSuggestedChange  Reason = "suggested_change"
	ReasonMention          Reason = "mention"
	ReasonReply            Reason = "reply"
	ReasonRunFailed        Reason = "run_failed"
	ReasonRepaired         Reason = "repaired"
	ReasonProposalClosed   Reason = "proposal_closed"
	ReasonAccessRequest    Reason = "access_request"
	ReasonDatasourceAccess Reason = "datasource_access"
	ReasonCustomAgentWake  Reason = "custom_agent_wake"
	ReasonCustomAgentFound Reason = "custom_agent_finding"
	ReasonQuestion         Reason = "question"
)

var Reasons = []Reason{ReasonProposal, ReasonRequestedBlock, ReasonSuggestedChange, ReasonMention, ReasonReply, ReasonRunFailed, ReasonRepaired, ReasonProposalClosed, ReasonAccessRequest, ReasonDatasourceAccess, ReasonCustomAgentWake, ReasonCustomAgentFound, ReasonQuestion}

const (
	UnreadCap = 100
)

var (
	ErrUnknownSeq = errors.New("no activity has that seq")
	ErrUserOnly   = errors.New("the inbox belongs to a signed-in user")
)

type InboxItem struct {
	Event
	Reason      Reason
	Unread      bool
	Done        bool
	TargetTitle string
	Excerpt     string
	Question    string
	ChatID      string
	ThreadID    string
}

type InboxPage struct {
	Items       []InboxItem
	Next        string
	UnreadCount int
}

func ParseView(s string) (View, bool) {
	for _, v := range Views {
		if string(v) == s {
			return v, true
		}
	}
	return "", false
}

func reasonsOf(v View) []string {
	switch v {
	case ViewProposals:
		return []string{string(ReasonProposal), string(ReasonProposalClosed)}
	case ViewMentions:
		return []string{string(ReasonMention), string(ReasonReply)}
	}
	out := make([]string, len(Reasons))
	for i, r := range Reasons {
		out[i] = string(r)
	}
	return out
}

type inboxReader struct {
	audience folders.Audience
	editable []pgtype.UUID
}

func (s *Store) inboxReader(ctx context.Context, by auth.Principal) (inboxReader, error) {
	if by.Kind != auth.KindUser {
		return inboxReader{}, ErrUserOnly
	}
	levels, err := s.access.Levels(ctx, by)
	if err != nil {
		return inboxReader{}, err
	}
	audience, err := folders.AudienceOf(by, levels)
	if err != nil {
		return inboxReader{}, err
	}
	editable := []pgtype.UUID{}
	for _, f := range levels.Folders() {
		if levels.Of(f.ID).Edit {
			editable = append(editable, f.ID)
		}
	}
	return inboxReader{audience: audience, editable: editable}, nil
}

func (s *Store) Inbox(ctx context.Context, by auth.Principal, view View, triage Triage, cursor string, limit int) (InboxPage, error) {
	reader, err := s.inboxReader(ctx, by)
	if err != nil {
		return InboxPage{}, err
	}
	a := reader.audience
	params := dbsqlc.ListInboxParams{
		ReaderID:     a.ReaderID,
		Editable:     reader.editable,
		Folders:      visibleFolders(a),
		Admin:        a.Admin,
		ReaderKind:   a.ReaderKind,
		Everything:   view == ViewEverything,
		Reasons:      reasonsOf(view),
		Done:         triage == TriageDone,
		UnreadOnly:   triage == TriageUnread,
		RepairPrefix: repairprompt.Prefix,
		RowLimit:     httpapi.Int32(limit + 1),
	}
	if cursor != "" {
		from, err := decodeCursor(cursor)
		if err != nil {
			return InboxPage{}, err
		}
		params.HasCursor = true
		params.CursorXid = pgtype.Uint64{Uint64: from.xid, Valid: true}
		params.CursorSeq = from.seq
	}
	q := s.db.Queries()
	rows, err := q.ListInbox(ctx, params)
	if err != nil {
		return InboxPage{}, fmt.Errorf("list inbox: %w", err)
	}
	page := InboxPage{}
	if len(rows) > limit {
		rows = rows[:limit]
		page.Next = encodeCursor(positionOf(rows[limit-1].Activity))
	}
	activities := make([]dbsqlc.Activity, len(rows))
	for i, r := range rows {
		activities[i] = r.Activity
	}
	events, err := s.eventsOf(ctx, a, activities)
	if err != nil {
		return InboxPage{}, err
	}
	page.Items = make([]InboxItem, 0, len(rows))
	for i, r := range rows {
		page.Items = append(page.Items, InboxItem{
			Event:  events[i],
			Reason: Reason(r.Reason),
			Unread: r.Unread,
			Done:   r.Done,
		})
	}
	if err := s.describeInbox(ctx, a, page.Items); err != nil {
		return InboxPage{}, err
	}
	count, err := q.InboxUnreadCount(ctx, dbsqlc.InboxUnreadCountParams{
		ReaderID:     a.ReaderID,
		Editable:     reader.editable,
		Folders:      visibleFolders(a),
		Admin:        a.Admin,
		ReaderKind:   a.ReaderKind,
		RepairPrefix: repairprompt.Prefix,
	})
	if err != nil {
		return InboxPage{}, fmt.Errorf("count unread inbox items: %w", err)
	}
	page.UnreadCount = min(int(count), UnreadCap)
	return page, nil
}

func (s *Store) MarkRead(ctx context.Context, by auth.Principal, seq int64) error {
	if by.Kind != auth.KindUser {
		return ErrUserOnly
	}
	userID, err := db.ParseUUID(by.ID)
	if err != nil {
		return folders.ErrForbidden
	}
	q := s.db.Queries()
	xid, err := q.ActivityXid(ctx, seq)
	if errors.Is(err, pgx.ErrNoRows) {
		return ErrUnknownSeq
	}
	if err != nil {
		return fmt.Errorf("get activity position: %w", err)
	}
	if err := q.MarkInboxRead(ctx, dbsqlc.MarkInboxReadParams{UserID: userID, ReadXid: xid, ReadSeq: seq}); err != nil {
		return fmt.Errorf("mark inbox read: %w", err)
	}
	return nil
}

func (s *Store) SetItemDone(ctx context.Context, by auth.Principal, seq int64, done bool) error {
	if by.Kind != auth.KindUser {
		return ErrUserOnly
	}
	userID, err := db.ParseUUID(by.ID)
	if err != nil {
		return folders.ErrForbidden
	}
	q := s.db.Queries()
	if _, err := q.ActivityXid(ctx, seq); errors.Is(err, pgx.ErrNoRows) {
		return ErrUnknownSeq
	} else if err != nil {
		return fmt.Errorf("get activity position: %w", err)
	}
	err = s.db.InTx(ctx, func(q *dbsqlc.Queries) error {
		var err error
		if done {
			err = q.SetInboxItemDone(ctx, dbsqlc.SetInboxItemDoneParams{UserID: userID, Seq: seq})
		} else {
			err = q.ReopenInboxItem(ctx, dbsqlc.ReopenInboxItemParams{UserID: userID, Seq: seq})
		}
		if err != nil {
			return err
		}
		return audit.RecordCall(ctx, q, audit.Event{})
	})
	if err != nil {
		return fmt.Errorf("set inbox item done: %w", err)
	}
	return nil
}

func (s *Store) SetItemUnread(ctx context.Context, by auth.Principal, seq int64, unread bool) error {
	if by.Kind != auth.KindUser {
		return ErrUserOnly
	}
	userID, err := db.ParseUUID(by.ID)
	if err != nil {
		return folders.ErrForbidden
	}
	q := s.db.Queries()
	if _, err := q.ActivityXid(ctx, seq); errors.Is(err, pgx.ErrNoRows) {
		return ErrUnknownSeq
	} else if err != nil {
		return fmt.Errorf("get activity position: %w", err)
	}
	if err := q.SetInboxItemUnread(ctx, dbsqlc.SetInboxItemUnreadParams{UserID: userID, Seq: seq, Unread: unread}); err != nil {
		return fmt.Errorf("set inbox item unread: %w", err)
	}
	return nil
}
