package proposals

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"slices"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/observebase/observebase/internal/activity"
	"github.com/observebase/observebase/internal/actor"
	"github.com/observebase/observebase/internal/auth"
	"github.com/observebase/observebase/internal/dashboards"
	"github.com/observebase/observebase/internal/db/dbsqlc"
	"github.com/observebase/observebase/internal/folders"
	"github.com/observebase/observebase/internal/httpapi"
	"github.com/observebase/observebase/internal/knowledge"
	"github.com/observebase/observebase/internal/placement"
	"github.com/observebase/observebase/internal/usertext"
	"github.com/observebase/observebase/internal/workspace"
	"github.com/observebase/observebase/pkg/spec"
)

const (
	SubjectDashboard = "dashboard"
	SubjectKnowledge = "knowledge"

	UnitField spec.UnitKind = "field"

	maxOpenKnowledge  = 200
	knowledgeSlotLock = "proposals:knowledge"
)

var ErrTooManySuggestions = errors.New("200 suggestions already wait for a review; merge or discard some first")

type ConflictError struct {
	Fields []string
}

func (e *ConflictError) Error() string {
	return "the entry changed in the same fields since this was suggested; choose a side for each"
}

type KnowledgeProposal struct {
	Item
	KnowledgeID string
	Entry       knowledge.Input
	Base        *knowledge.Input
	Current     *knowledge.Input
	Changed     []string
	Conflicts   []string
}

type SuggestInput struct {
	KnowledgeID pgtype.UUID
	Version     int
	Fields      knowledge.Fields
	Summary     string
}

type KnowledgeQuery struct {
	KnowledgeID pgtype.UUID
	State       string
	Limit       int
	Cursor      string
}

type KnowledgePage struct {
	Items      []KnowledgeProposal
	NextCursor string
}

type knowledgeRevision struct {
	Entry knowledge.Input  `json:"entry"`
	Base  *knowledge.Input `json:"base"`
}

type knowledgeEventData struct {
	Subject  string `json:"subject"`
	Revision int    `json:"revision"`
	Version  int    `json:"version,omitempty"`
}

func (s *Service) OnKnowledge(ctx context.Context, id pgtype.UUID) (bool, error) {
	h, err := s.head(ctx, id)
	return err == nil && h.row.SubjectKind == SubjectKnowledge, err
}

func (s *Service) loadKnowledge(ctx context.Context, by auth.Principal, id pgtype.UUID) (head, knowledge.Place, error) {
	h, err := s.head(ctx, id)
	if err != nil {
		return head{}, knowledge.Place{}, err
	}
	place, err := s.knowledge.Place(ctx, by)
	if err == nil && (h.row.SubjectKind != SubjectKnowledge || !place.Abilities.View) {
		err = ErrNotFound
	}
	return h, place, err
}

func knowledgeFacts(ctx context.Context, by auth.Principal, row dbsqlc.Proposal, abilities folders.Abilities) facts {
	f := factsOf(ctx, by, row, abilities)
	f.edit = f.edit && knowledge.ByPerson(ctx, by)
	return f
}

func (s *Service) Suggest(ctx context.Context, by auth.Principal, in SuggestInput) (KnowledgeProposal, error) {
	place, err := s.knowledge.Place(ctx, by)
	switch {
	case err != nil:
		return KnowledgeProposal{}, err
	case !place.Abilities.View && in.KnowledgeID.Valid:
		return KnowledgeProposal{}, knowledge.ErrNotFound
	case !place.Abilities.Comment:
		return KnowledgeProposal{}, ErrForbidden
	}
	if in.Summary != "" {
		if in.Summary, err = usertext.Clean("summary", in.Summary, usertext.Line(maxTitleRunes)); err != nil {
			return KnowledgeProposal{}, &knowledge.InvalidError{Err: err}
		}
	}
	who := actor.In(ctx, by, "")
	awaits := dashboards.AwaitsEditors
	if by.Kind == auth.KindUser && place.Abilities.Edit {
		awaits = dashboards.AwaitsRequester
	}
	var id pgtype.UUID
	err = s.db.InTx(ctx, func(q *dbsqlc.Queries) error {
		if err := placement.RunWrite(ctx, q, who, place.Folder.ID); err != nil {
			return err
		}
		if err := q.LockKnowledgeProposals(ctx, workspace.LockKey(ctx, knowledgeSlotLock)); err != nil {
			return err
		}
		var err error
		if in.KnowledgeID.Valid {
			id, err = suggestChange(ctx, q, in, who, awaits)
		} else {
			id, err = suggestNew(ctx, q, in, who, awaits)
		}
		return err
	})
	if err != nil {
		return KnowledgeProposal{}, err
	}
	s.logger.InfoContext(ctx, "knowledge suggested", slog.String("actor_id", who.ID), slog.String("proposal_id", id.String()))
	return s.GetKnowledge(ctx, by, id)
}

func suggestNew(ctx context.Context, q *dbsqlc.Queries, in SuggestInput, who actor.Actor, awaits dashboards.Awaits) (pgtype.UUID, error) {
	entry, err := knowledge.Clean(in.Fields.On(knowledge.Input{}))
	if err != nil {
		return pgtype.UUID{}, err
	}
	return openKnowledge(ctx, q, in, knowledgeRevision{Entry: entry}, 0, who, awaits)
}

func suggestChange(ctx context.Context, q *dbsqlc.Queries, in SuggestInput, who actor.Actor, awaits dashboards.Awaits) (pgtype.UUID, error) {
	row, err := knowledge.LockAt(ctx, q, in.KnowledgeID, in.Version)
	if err != nil {
		return pgtype.UUID{}, err
	}
	current := knowledge.InputOf(row)
	open, onto, err := openSuggestion(ctx, q, row, who)
	if err != nil {
		return pgtype.UUID{}, err
	}
	entry, err := knowledge.Clean(in.Fields.On(onto))
	if err != nil {
		return pgtype.UUID{}, err
	}
	if len(knowledge.Diff(current, entry)) == 0 {
		return pgtype.UUID{}, &knowledge.InvalidError{Err: errors.New("nothing in the suggestion differs from the entry")}
	}
	revision := knowledgeRevision{Entry: entry, Base: &current}
	if !open.Valid {
		return openKnowledge(ctx, q, in, revision, int(row.Version), who, awaits)
	}
	number, err := q.AdvanceProposalRevision(ctx, dbsqlc.AdvanceProposalRevisionParams{ID: open, Title: entry.Title, Awaits: string(awaits)})
	if err != nil {
		return pgtype.UUID{}, fmt.Errorf("advance proposal revision: %w", err)
	}
	return open, reviseKnowledge(ctx, q, activity.TypeProposalUpdated, open, int(number), in.Summary, revision, int(row.Version), who)
}

func openSuggestion(ctx context.Context, q *dbsqlc.Queries, row dbsqlc.Knowledge, who actor.Actor) (pgtype.UUID, knowledge.Input, error) {
	current := knowledge.InputOf(row)
	cols, err := who.Columns()
	if err != nil {
		return pgtype.UUID{}, current, err
	}
	id, err := q.LockOpenKnowledgeProposal(ctx, dbsqlc.LockOpenKnowledgeProposalParams{KnowledgeID: row.ID, AuthorKind: cols.Kind, AuthorID: cols.ID, RunID: cols.RunID})
	if errors.Is(err, pgx.ErrNoRows) {
		return pgtype.UUID{}, current, nil
	}
	if err != nil {
		return pgtype.UUID{}, current, fmt.Errorf("find open proposal: %w", err)
	}
	h, err := readHead(ctx, q, id)
	if err != nil || h.baseVersion != int(row.Version) {
		return id, current, err
	}
	revision, err := revisionOf(h.spec)
	return id, revision.Entry, err
}

func openKnowledge(ctx context.Context, q *dbsqlc.Queries, in SuggestInput, revision knowledgeRevision, base int, who actor.Actor, awaits dashboards.Awaits) (pgtype.UUID, error) {
	waiting, err := q.CountOpenKnowledgeProposals(ctx)
	if err != nil {
		return pgtype.UUID{}, fmt.Errorf("count open proposals: %w", err)
	}
	if waiting >= maxOpenKnowledge {
		return pgtype.UUID{}, ErrTooManySuggestions
	}
	cols, err := who.Columns()
	if err != nil {
		return pgtype.UUID{}, err
	}
	row, err := q.InsertKnowledgeProposal(ctx, dbsqlc.InsertKnowledgeProposalParams{
		KnowledgeID: in.KnowledgeID, Title: revision.Entry.Title, AuthorKind: cols.Kind, AuthorID: cols.ID, AuthorName: cols.Name,
		Origin: cols.Origin, OriginClient: cols.Client, RunID: cols.RunID, Awaits: string(awaits),
	})
	if err != nil {
		return pgtype.UUID{}, fmt.Errorf("insert proposal: %w", err)
	}
	return row.ID, reviseKnowledge(ctx, q, activity.TypeProposalOpened, row.ID, int(row.Revision), in.Summary, revision, base, who)
}

func reviseKnowledge(ctx context.Context, q *dbsqlc.Queries, event string, id pgtype.UUID, number int, summary string, revision knowledgeRevision, base int, who actor.Actor) error {
	raw, err := json.Marshal(revision)
	if err != nil {
		return fmt.Errorf("marshal suggested knowledge: %w", err)
	}
	if err := insertRevision(ctx, q, id, number, revisionContent{spec: raw, base: base, summary: cmp.Or(summary, revision.Entry.Title)}); err != nil {
		return err
	}
	return appendKnowledgeEvent(ctx, q, event, who, id, revision.Entry.Title, knowledgeEventData{Subject: SubjectKnowledge, Revision: number})
}

func appendKnowledgeEvent(ctx context.Context, q *dbsqlc.Queries, typ string, who actor.Actor, id pgtype.UUID, title string, data knowledgeEventData) error {
	_, err := activity.Append(ctx, q, activity.Entry{
		Type: typ, TargetID: id, Owner: activity.General(), Actor: who, Data: data, AuditOnly: map[string]any{"title": title},
	}, nil)
	return err
}

func revisionOf(raw []byte) (knowledgeRevision, error) {
	var revision knowledgeRevision
	if err := json.Unmarshal(raw, &revision); err != nil {
		return revision, fmt.Errorf("decode suggested knowledge: %w", err)
	}
	return revision, nil
}

func conflictsWith(r knowledgeRevision, current knowledge.Input) []string {
	if r.Base == nil {
		return []string{}
	}
	moved, differs := knowledge.Diff(*r.Base, current), knowledge.Diff(current, r.Entry)
	return slices.DeleteFunc(changedFields(r), func(field string) bool {
		return !slices.Contains(moved, field) || !slices.Contains(differs, field)
	})
}

func changedFields(r knowledgeRevision) []string {
	if r.Base == nil {
		return []string{}
	}
	return knowledge.Diff(*r.Base, r.Entry)
}

func (s *Service) knowledgeItem(ctx context.Context, by auth.Principal, h head, abilities folders.Abilities, latest int) (KnowledgeProposal, error) {
	revision, err := revisionOf(h.spec)
	if err != nil {
		return KnowledgeProposal{}, err
	}
	p := KnowledgeProposal{
		Item: itemOf(h.row, h.baseVersion, h.summary, pgtype.Int4{}), KnowledgeID: h.row.KnowledgeID.String(),
		Entry: revision.Entry, Base: revision.Base, Changed: changedFields(revision), Conflicts: []string{},
	}
	p.LatestVersion = latest
	p.Behind = latest > p.BaseVersion
	p.AllowedActions = allowedActions(knowledgeFacts(ctx, by, h.row, abilities))
	return p, nil
}

func (s *Service) GetKnowledge(ctx context.Context, by auth.Principal, id pgtype.UUID) (KnowledgeProposal, error) {
	h, place, err := s.loadKnowledge(ctx, by, id)
	if err != nil {
		return KnowledgeProposal{}, err
	}
	var row dbsqlc.Knowledge
	if h.row.KnowledgeID.Valid {
		row, err = s.db.Queries().GetKnowledge(ctx, h.row.KnowledgeID)
		if errors.Is(err, pgx.ErrNoRows) {
			return KnowledgeProposal{}, ErrNotFound
		}
		if err != nil {
			return KnowledgeProposal{}, fmt.Errorf("get the entry of a proposal: %w", err)
		}
	}
	p, err := s.knowledgeItem(ctx, by, h, place.Abilities, int(row.Version))
	if err != nil {
		return KnowledgeProposal{}, err
	}
	if p.State == StateOpen && h.row.KnowledgeID.Valid {
		current := knowledge.InputOf(row)
		p.Current = &current
		p.Conflicts = conflictsWith(knowledgeRevision{Entry: p.Entry, Base: p.Base}, current)
	}
	return p, s.withAgents(ctx, by, &p.Item)
}

func (s *Service) ListKnowledge(ctx context.Context, by auth.Principal, query KnowledgeQuery) (KnowledgePage, error) {
	place, err := s.knowledge.Place(ctx, by)
	if err != nil || !place.Abilities.View {
		return KnowledgePage{}, err
	}
	params := dbsqlc.ListKnowledgeProposalsParams{KnowledgeID: query.KnowledgeID, RowLimit: httpapi.Int32(query.Limit + 1)}
	if params.State, err = stateFilter(query.State); err != nil {
		return KnowledgePage{}, err
	}
	after, ok := httpapi.DecodeTimeCursor(query.Cursor)
	if !ok {
		return KnowledgePage{}, dashboards.ErrInvalidCursor
	}
	if after != nil {
		params.BeforeAt, params.BeforeID = pgtype.Timestamptz{Time: after.Time, Valid: true}, after.ID
	}
	rows, err := s.db.Queries().ListKnowledgeProposals(ctx, params)
	if err != nil {
		return KnowledgePage{}, fmt.Errorf("list proposals: %w", err)
	}
	var page KnowledgePage
	if len(rows) > query.Limit {
		rows = rows[:query.Limit]
		last := rows[query.Limit-1].Proposal
		page.NextCursor = httpapi.EncodeTimeCursor(last.CreatedAt.Time, last.ID.String())
	}
	page.Items = make([]KnowledgeProposal, len(rows))
	items := make([]*Item, len(rows))
	for i, r := range rows {
		h := head{row: r.Proposal, baseVersion: int(r.BaseVersion), summary: r.Summary, spec: r.Spec}
		if page.Items[i], err = s.knowledgeItem(ctx, by, h, place.Abilities, int(r.LatestVersion)); err != nil {
			return KnowledgePage{}, err
		}
		items[i] = &page.Items[i].Item
	}
	return page, s.withAgents(ctx, by, items...)
}

func (s *Service) MergeKnowledge(ctx context.Context, by auth.Principal, id pgtype.UUID, revision int, choices []spec.Choice) (KnowledgeProposal, error) {
	h, place, err := s.loadKnowledge(ctx, by, id)
	if err != nil {
		return KnowledgeProposal{}, err
	}
	f := knowledgeFacts(ctx, by, h.row, place.Abilities)
	switch {
	case f.state != StateOpen:
		return KnowledgeProposal{}, ProposalMachine.Refuse(f.state, ActionMerge, f.can)
	case !place.Abilities.Edit:
		return KnowledgeProposal{}, ErrForbidden
	case f.propose:
		return KnowledgeProposal{}, ErrProposeMode
	case !f.edit:
		return KnowledgeProposal{}, knowledge.ErrPersonOnly
	case revision != int(h.row.Revision):
		return KnowledgeProposal{}, &ChangedError{Revision: int(h.row.Revision)}
	}
	sides, err := fieldChoices(choices)
	if err != nil {
		return KnowledgeProposal{}, err
	}
	suggested, err := revisionOf(h.spec)
	if err != nil {
		return KnowledgeProposal{}, err
	}
	who := actor.In(ctx, by, "")
	cols, err := who.Columns()
	if err != nil {
		return KnowledgeProposal{}, err
	}
	err = s.db.InTx(ctx, func(q *dbsqlc.Queries) error {
		saved, err := saveSuggested(ctx, q, h, suggested, sides, who)
		if err != nil {
			return err
		}
		if err := closeProposal(ctx, q, h, StateMerged, cols, ""); err != nil {
			return err
		}
		if err := q.SetProposalKnowledge(ctx, dbsqlc.SetProposalKnowledgeParams{ID: h.row.ID, KnowledgeID: saved.ID}); err != nil {
			return err
		}
		return appendKnowledgeEvent(ctx, q, activity.TypeProposalMerged, who, h.row.ID, h.row.Title,
			knowledgeEventData{Subject: SubjectKnowledge, Revision: int(h.row.Revision), Version: int(saved.Version)})
	})
	if errors.Is(err, errLostClose) {
		return KnowledgeProposal{}, s.lost(ctx, id, f.can, ActionMerge)
	}
	if err != nil {
		return KnowledgeProposal{}, err
	}
	s.logger.InfoContext(ctx, "proposal merged", slog.String("actor_id", by.ID), slog.String("proposal_id", id.String()))
	return s.GetKnowledge(ctx, by, id)
}

func saveSuggested(ctx context.Context, q *dbsqlc.Queries, h head, suggested knowledgeRevision, sides map[string]spec.Side, who actor.Actor) (dbsqlc.Knowledge, error) {
	if !h.row.KnowledgeID.Valid {
		author := actor.FromColumns(actor.Columns{
			Kind: h.row.AuthorKind, ID: h.row.AuthorID, Name: h.row.AuthorName, Origin: h.row.Origin, Client: h.row.OriginClient, RunID: h.row.RunID,
		})
		return knowledge.Insert(ctx, q, suggested.Entry, author, who)
	}
	row, err := knowledge.LockEditable(ctx, q, h.row.KnowledgeID)
	if errors.Is(err, knowledge.ErrNotFound) {
		return row, ErrNotFound
	}
	if err != nil {
		return row, err
	}
	next := knowledge.InputOf(row)
	conflicts := conflictsWith(suggested, next)
	unsettled := slices.DeleteFunc(slices.Clone(conflicts), func(field string) bool { return sides[field] != "" })
	if len(unsettled) > 0 {
		return row, &ConflictError{Fields: unsettled}
	}
	for _, field := range changedFields(suggested) {
		if slices.Contains(conflicts, field) && sides[field] == spec.SideOurs {
			continue
		}
		next = knowledge.Take(field, suggested.Entry, next)
	}
	return knowledge.Change(ctx, q, row, next, who)
}

func fieldChoices(choices []spec.Choice) (map[string]spec.Side, error) {
	fields := []string{knowledge.FieldKind, knowledge.FieldTitle, knowledge.FieldBody, knowledge.FieldServices}
	sides := make(map[string]spec.Side, len(choices))
	for _, c := range choices {
		if c.Kind != UnitField || !slices.Contains(fields, c.ID) {
			return nil, &dashboards.InvalidInputError{Message: "a choice on knowledge must have kind field and id kind, title, body or services"}
		}
		if err := checkSide(c.Take); err != nil {
			return nil, err
		}
		sides[c.ID] = c.Take
	}
	return sides, nil
}

func (s *Service) DiscardKnowledge(ctx context.Context, by auth.Principal, id pgtype.UUID, reason string) (KnowledgeProposal, error) {
	reason, err := cleanReason(reason)
	if err != nil {
		return KnowledgeProposal{}, err
	}
	h, place, err := s.loadKnowledge(ctx, by, id)
	if err != nil {
		return KnowledgeProposal{}, err
	}
	f := knowledgeFacts(ctx, by, h.row, place.Abilities)
	switch {
	case f.state != StateOpen:
		return KnowledgeProposal{}, ProposalMachine.Refuse(f.state, ActionDiscard, f.can)
	case !slices.Contains(allowedActions(f), ActionDiscard):
		return KnowledgeProposal{}, ErrForbidden
	}
	who := actor.In(ctx, by, "")
	cols, err := who.Columns()
	if err != nil {
		return KnowledgeProposal{}, err
	}
	err = s.db.InTx(ctx, func(q *dbsqlc.Queries) error {
		if err := closeProposal(ctx, q, h, StateDiscarded, cols, reason); err != nil {
			return err
		}
		return appendKnowledgeEvent(ctx, q, activity.TypeProposalDiscarded, who, h.row.ID, h.row.Title, knowledgeEventData{Subject: SubjectKnowledge, Revision: int(h.row.Revision)})
	})
	if errors.Is(err, errLostClose) {
		return KnowledgeProposal{}, s.lost(ctx, id, f.can, ActionDiscard)
	}
	if err != nil {
		return KnowledgeProposal{}, err
	}
	s.logger.InfoContext(ctx, "proposal discarded", slog.String("actor_id", by.ID), slog.String("proposal_id", id.String()))
	return s.GetKnowledge(ctx, by, id)
}
