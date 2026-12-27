package transcript

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/observebase/observebase/internal/activity"
	"github.com/observebase/observebase/internal/auth"
	"github.com/observebase/observebase/internal/datasource"
	"github.com/observebase/observebase/internal/db"
	"github.com/observebase/observebase/internal/db/dbsqlc"
	"github.com/observebase/observebase/internal/folders"
	"github.com/observebase/observebase/internal/objects"
	"github.com/observebase/observebase/internal/revisions"
)

var ErrNoInput = errors.New("a suggest run, a run that answers in no chat, or one whose start message is gone has no run input")

type Reads interface {
	CauseReads
	ThreadReads
	SiblingReads
	DefinitionReads
	NoteReads
	GetTranscriptSubject(ctx context.Context, id pgtype.UUID) (dbsqlc.GetTranscriptSubjectRow, error)
	GetAgentBookmark(ctx context.Context, id pgtype.UUID) (dbsqlc.GetAgentBookmarkRow, error)
	GetConversationBookmark(ctx context.Context, id pgtype.UUID) (dbsqlc.GetConversationBookmarkRow, error)
}

type Levels interface {
	Levels(ctx context.Context, p auth.Principal) (folders.Levels, error)
}

type Builder struct {
	Cards  Cards
	Log    *activity.Store
	Access Levels
	Now    func() time.Time
}

type Source struct {
	RunID          string
	Kind           string
	Intent         string
	Finish         string
	ConversationID pgtype.UUID
	ThreadID       pgtype.UUID
	MessageID      pgtype.UUID
	AgentID        pgtype.UUID
	Picked         bool
	Asked          bool
	TriggerID      pgtype.UUID
	CreatedAt      time.Time
	ObservationID  string
	ThreadAsk      bool
	ContinueNote   string
	AgentFolders   []pgtype.UUID
	WriteFolders   []pgtype.UUID
	Requester      auth.Principal
	Access         datasource.Access
}

func SourceOf(run revisions.Run, req revisions.Request, writeFolders []pgtype.UUID, access datasource.Access) (Source, error) {
	s := Source{
		RunID: uuidText(run.ID), Kind: run.RunKind, Intent: run.Intent, Finish: finishOf(req),
		ConversationID: run.ConversationID, ThreadID: run.ThreadID, MessageID: run.MessageID, AgentID: run.AgentID,
		CreatedAt: run.CreatedAt.Time, ObservationID: req.ObservationID, ThreadAsk: req.ThreadAsk, ContinueNote: req.ContinueNote,
		Requester: req.RequestedBy, WriteFolders: writeFolders, Access: access,
	}
	if picked := run.Input.AgentID; picked.Valid {
		s.AgentID, s.Picked, s.Asked = picked, true, true
	}
	if agent := req.CustomAgent; agent != nil {
		s.Asked = s.Asked || agent.Asked
		s.TriggerID, _ = db.ParseUUID(agent.TriggerID)
		for _, f := range agent.FolderIDs {
			id, err := db.ParseUUID(f)
			if err != nil {
				return Source{}, fmt.Errorf("the custom agent's folder %q: %w", f, err)
			}
			s.AgentFolders = append(s.AgentFolders, id)
		}
	}
	return s, nil
}

func finishOf(req revisions.Request) string {
	switch {
	case req.Intent == revisions.IntentSuggest:
		return ""
	case req.Intent == revisions.IntentApply && req.Source == revisions.SourceObservebase:
		return ResultVersion
	case req.Intent == revisions.IntentApply:
		return ResultProposal
	}
	return ResultAnswer
}

func (b *Builder) Build(ctx context.Context, q Reads, src Source) (RunInput, error) {
	if !src.ConversationID.Valid || src.Finish == "" {
		return RunInput{}, ErrNoInput
	}
	if src.Access.By.ID == "" && !src.Access.System {
		return RunInput{}, datasource.ErrNoAccess
	}
	reader := objects.Reader{InRun: true, Everyone: src.Access.Audience == datasource.AudienceEveryone, ReadsAdmins: src.Access.Reads(datasource.AudienceAdmins)}
	levels, err := b.Access.Levels(ctx, src.Requester)
	if err != nil {
		return RunInput{}, fmt.Errorf("read the requester's folders: %w", err)
	}
	in := RunInput{
		Version: Version,
		Run:     Run{ID: src.RunID, Kind: src.Kind, Intent: src.Intent, Place: placeOf(src)},
		Layers:  Layers{Thread: []Message{}, Siblings: []Digest{}, References: []Card{}, Notes: []Note{}, Changes: []string{}},
		Finish:  Finish{Result: src.Finish, Tool: EndTool},
	}
	own, err := b.definition(ctx, q, src, levels, reader, &in)
	if err != nil {
		return RunInput{}, err
	}
	cause, err := ReadCause(ctx, q, CauseRequest{MessageID: src.MessageID, ObservationID: src.ObservationID, ThreadAsk: src.ThreadAsk, ContinueNote: src.ContinueNote})
	if err != nil {
		return RunInput{}, err
	}
	if cause.Kind == "" {
		return RunInput{}, ErrNoInput
	}
	in.Layers.Cause = cause
	if err := b.cards(ctx, q, src, reader, &in); err != nil {
		return RunInput{}, err
	}
	if err := b.place(ctx, q, src, cause, levels, &in); err != nil {
		return RunInput{}, err
	}
	if in.Layers.Definition.Kind == KindCustomAgent && src.AgentID.Valid {
		if in.Layers.Notes, in.LeftOut.Notes, err = ReadNotes(ctx, q, NotesRequest{AgentID: src.AgentID, Asked: src.Asked, WriteFolders: src.WriteFolders}, levels); err != nil {
			return RunInput{}, err
		}
	}
	if err := b.changes(ctx, q, src, own, levels, reader, &in); err != nil {
		return RunInput{}, err
	}
	return Fit(in, DefaultTotal), nil
}

func (b *Builder) cards(ctx context.Context, q Reads, src Source, reader objects.Reader, in *RunInput) error {
	view := View{Reader: reader}
	if src.ObservationID != "" {
		view.About = append(view.About, src.ObservationID)
	}
	for _, f := range src.WriteFolders {
		view.WriteFolders = append(view.WriteFolders, uuidText(f))
	}
	ref, err := subjectRef(ctx, q, src.ConversationID)
	if err != nil {
		return err
	}
	in.Layers.Subject, in.LeftOut.Subject, err = Subject(ctx, b.Cards, src.Requester, ref, view)
	if err != nil {
		return fmt.Errorf("read the subject card: %w", err)
	}
	if ref.ID != "" {
		view.About = append(view.About, ref.ID)
	}
	in.Layers.References, in.LeftOut.References, err = References(ctx, b.Cards, src.Requester, in.Layers.Cause.Refs, in.Layers.Subject, view)
	if err != nil {
		return fmt.Errorf("read the reference cards: %w", err)
	}
	return nil
}

func placeOf(src Source) Place {
	p := Place{ChatID: uuidText(src.ConversationID)}
	if src.ThreadID.Valid {
		id := uuidText(src.ThreadID)
		p.ThreadID = &id
	}
	if src.MessageID.Valid {
		p.MessageID = uuidText(src.MessageID)
	}
	return p
}

func (b *Builder) definition(ctx context.Context, q Reads, src Source, levels folders.Levels, reader objects.Reader, in *RunInput) (string, error) {
	var names []FolderName
	for _, f := range levels.Folders() {
		names = append(names, FolderName{Name: f.Title, AdminsOnly: f.AdminsOnly})
	}
	in.Layers.Definition, in.LeftOut.Definition = BuildDefinition(DefinitionInput{Kind: KindObserver, Name: "Observer", Reads: src.Requester.Name, Folders: names}, reader)
	if src.Picked {
		var err error
		in.Layers.Definition, in.LeftOut.Definition, err = ReadPickedDefinition(ctx, q, src.AgentID, src.Requester.Name, names, reader)
		return KindObserver, err
	}
	if src.AgentID.Valid {
		def, left, err := ReadDefinition(ctx, q, src.AgentID, src.Requester.Name, names, reader)
		if err != nil || def.Kind != KindObserver {
			in.Layers.Definition, in.LeftOut.Definition = def, left
			return def.Kind, err
		}
	}
	agent, err := sharedChatAgent(ctx, q, src.ConversationID)
	if err != nil || !agent.Valid {
		return KindObserver, err
	}
	in.Layers.Definition, in.LeftOut.Definition, err = ReadDefinition(ctx, q, agent, src.Requester.Name, names, reader)
	return KindObserver, err
}

func sharedChatAgent(ctx context.Context, q Reads, conversation pgtype.UUID) (pgtype.UUID, error) {
	row, err := q.GetTranscriptSubject(ctx, conversation)
	if err != nil {
		return pgtype.UUID{}, fmt.Errorf("read the run's subject: %w", err)
	}
	if row.SubjectKind == "agent" && row.Visibility == "shared" {
		return row.SubjectID, nil
	}
	return pgtype.UUID{}, nil
}

func subjectRef(ctx context.Context, q Reads, conversation pgtype.UUID) (objects.Ref, error) {
	row, err := q.GetTranscriptSubject(ctx, conversation)
	if err != nil {
		return objects.Ref{}, fmt.Errorf("read the run's subject: %w", err)
	}
	if !row.SubjectID.Valid {
		return objects.Ref{}, nil
	}
	kind := row.SubjectKind
	if kind == "agent" {
		kind = "custom_agent"
	}
	return objects.Ref{Kind: kind, ID: uuidText(row.SubjectID)}, nil
}

func (b *Builder) place(ctx context.Context, q Reads, src Source, cause Cause, levels folders.Levels, in *RunInput) error {
	before := cause.Message.CreatedAt
	if src.CreatedAt.After(before) {
		before = src.CreatedAt
	}
	place := PlaceRequest{ConversationID: src.ConversationID, ThreadID: src.ThreadID, CauseID: src.MessageID, Before: before}
	thread, left, err := ReadThread(ctx, q, place)
	if err != nil {
		return err
	}
	in.Layers.Thread, in.LeftOut.Thread = thread, left
	if in.Layers.Chat, err = ReadChat(ctx, q, place); err != nil {
		return err
	}
	siblings, err := ReadSiblings(ctx, q, SiblingRequest{Place: place, TriggerID: src.TriggerID, Levels: levels, WriteFolders: src.WriteFolders})
	if err != nil {
		return err
	}
	in.Layers.Siblings = slices.DeleteFunc(siblings, func(d Digest) bool {
		return slices.ContainsFunc(in.Layers.Chat.Digests, func(c Digest) bool { return c.ThreadID == d.ThreadID })
	})
	return nil
}

func (b *Builder) changes(ctx context.Context, q Reads, src Source, own string, levels folders.Levels, reader objects.Reader, in *RunInput) error {
	if b.Log == nil {
		return nil
	}
	from, owned, err := bookmark(ctx, q, src, own)
	if err != nil {
		return err
	}
	audience, err := titledAudience(src.Requester, levels, reader, src.WriteFolders)
	if err != nil {
		return err
	}
	now := time.Now
	if b.Now != nil {
		now = b.Now
	}
	summary, err := Changes(ctx, b.Log, audience, Scope{Folders: src.AgentFolders, WriteFolders: src.WriteFolders, Scoped: len(src.AgentFolders) > 0}, from, now(), budgets[LayerChanges])
	if err != nil {
		return fmt.Errorf("read what changed: %w", err)
	}
	in.Layers.Changes = append(in.Layers.Changes, summary.Lines()...)
	in.LeftOut.Changes = leftOutIf(summary.Cut)
	if owned {
		in.Seen = bookmarkAt(src, own, summary.Position)
	}
	return nil
}

func titledAudience(requester auth.Principal, levels folders.Levels, reader objects.Reader, write []pgtype.UUID) (folders.Audience, error) {
	audience, err := folders.AudienceOf(requester, levels)
	if err != nil {
		return folders.Audience{}, fmt.Errorf("read the requester's audience: %w", err)
	}
	audience.Folders = titledFolders(levels, reader, write)
	return audience, nil
}

func titledFolders(levels folders.Levels, reader objects.Reader, write []pgtype.UUID) []pgtype.UUID {
	rule := reader.TitleRule(false)
	var kept []pgtype.UUID
	for _, f := range levels.Folders() {
		if rule.Show(f.AdminsOnly, slices.Contains(write, f.ID)) == objects.LeftOut {
			continue
		}
		kept = append(kept, f.ID)
	}
	return kept
}

func bookmark(ctx context.Context, q Reads, src Source, kind string) (at activity.Position, owned bool, err error) {
	var xid pgtype.Uint64
	var seq pgtype.Int8
	requester, _ := db.ParseUUID(src.Requester.ID)
	if kind == KindObserver {
		var row dbsqlc.GetConversationBookmarkRow
		row, err = q.GetConversationBookmark(ctx, src.ConversationID)
		xid, seq, owned = row.SeenXid, row.SeenSeq, row.Private && row.OwnerID.Valid && row.OwnerID == requester
	} else {
		var row dbsqlc.GetAgentBookmarkRow
		row, err = q.GetAgentBookmark(ctx, src.AgentID)
		xid, seq, owned = row.SeenXid, row.SeenSeq, row.OwnerID.Valid && row.OwnerID == requester
	}
	switch {
	case errors.Is(err, pgx.ErrNoRows):
		return activity.Position{}, false, nil
	case err != nil:
		return activity.Position{}, false, fmt.Errorf("read the run's bookmark: %w", err)
	case !xid.Valid || !owned:
		return activity.Position{}, owned, nil
	}
	return activity.At(xid.Uint64, seq.Int64), owned, nil
}
