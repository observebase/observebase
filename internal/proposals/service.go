package proposals

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/jackc/pgx/v5/pgtype"

	"github.com/observebase/observebase/internal/activity"
	"github.com/observebase/observebase/internal/actor"
	"github.com/observebase/observebase/internal/auth"
	"github.com/observebase/observebase/internal/dashboards"
	"github.com/observebase/observebase/internal/db"
	"github.com/observebase/observebase/internal/db/dbsqlc"
	"github.com/observebase/observebase/internal/folders"
	"github.com/observebase/observebase/internal/grantmode"
	"github.com/observebase/observebase/internal/httpapi"
	"github.com/observebase/observebase/internal/knowledge"
	"github.com/observebase/observebase/internal/lifecycle"
	"github.com/observebase/observebase/internal/placement"
	"github.com/observebase/observebase/internal/queryproxy"
	"github.com/observebase/observebase/pkg/spec"
)

const (
	defaultLimit = 50
	maxLimit     = 100

	dashboardForeignKey = "proposals_dashboard_id_fkey"

	StateFilterAll = "all"
)

type Service struct {
	db         *db.DB
	access     *folders.Access
	dashboards *dashboards.Service
	knowledge  *knowledge.Service
	logger     *slog.Logger
	notifier   ClosedNotifier
	principals PrincipalLoader
}

func New(database *db.DB, access *folders.Access, dashboardService *dashboards.Service, knowledgeService *knowledge.Service, logger *slog.Logger) *Service {
	return &Service{db: database, access: access, dashboards: dashboardService, knowledge: knowledgeService, logger: logger}
}

type Proposal struct {
	Item
	Spec      *spec.Dashboard
	Changes   []spec.UnitChange
	Diff      []spec.Change
	Conflicts []spec.Conflict
	Panels    []PanelChange
	Counts    PanelCounts
	Target    *int
	Waiting   *WaitingFor
	Warning   string
	Check     *dashboards.QueryCheck
}

type ListQuery struct {
	DashboardID pgtype.UUID
	State       string
	RunID       pgtype.UUID
	Limit       int
	Cursor      string
}

type Page struct {
	Items      []Item
	NextCursor string
}

func (s *Service) dashboardAccess(ctx context.Context, by auth.Principal, id pgtype.UUID) (folders.DashboardAccess, error) {
	access, err := s.access.Dashboard(ctx, by, id)
	if errors.Is(err, folders.ErrNotFound) || errors.Is(err, folders.ErrNoAccess) {
		return folders.DashboardAccess{}, dashboards.ErrNotFound
	}
	return access, err
}

func (s *Service) load(ctx context.Context, by auth.Principal, id pgtype.UUID) (head, folders.DashboardAccess, error) {
	h, err := s.head(ctx, id)
	if err != nil {
		return head{}, folders.DashboardAccess{}, err
	}
	access, err := s.dashboardAccess(ctx, by, h.row.DashboardID)
	if errors.Is(err, dashboards.ErrNotFound) {
		return head{}, folders.DashboardAccess{}, ErrNotFound
	}
	return h, access, err
}

func (s *Service) Access(ctx context.Context, by auth.Principal, id pgtype.UUID) (pgtype.UUID, folders.Abilities, error) {
	h, access, err := s.load(ctx, by, id)
	if err != nil {
		return pgtype.UUID{}, folders.Abilities{}, err
	}
	return h.row.DashboardID, access.Abilities, nil
}

func (s *Service) Propose(ctx context.Context, by auth.Principal, in dashboards.ProposeInput) (dashboards.ProposalRef, error) {
	access, err := s.dashboardAccess(ctx, by, in.DashboardID)
	switch {
	case err != nil:
		return dashboards.ProposalRef{}, err
	case !access.Abilities.Comment:
		return dashboards.ProposalRef{}, ErrForbidden
	}
	saveBase, err := s.dashboards.VersionSpec(ctx, in.DashboardID, in.BaseVersion)
	if errors.Is(err, dashboards.ErrNotFound) {
		return dashboards.ProposalRef{}, &dashboards.InvalidInputError{Message: "parent_version is not a version of this dashboard"}
	}
	if err != nil {
		return dashboards.ProposalRef{}, err
	}
	if !in.Checked {
		if in.QueryCheck, err = s.dashboards.CheckProposal(ctx, by, in.DashboardID, in.BaseVersion, in.Spec, in.Partial); err != nil {
			return dashboards.ProposalRef{}, err
		}
	}
	who := actor.In(ctx, by, in.RequestID.String())
	cols, err := who.Columns()
	if err != nil {
		return dashboards.ProposalRef{}, err
	}
	raw, err := json.Marshal(in.Spec)
	if err != nil {
		return dashboards.ProposalRef{}, fmt.Errorf("marshal proposed spec: %w", err)
	}
	var ref dashboards.ProposalRef
	err = s.db.InTx(ctx, func(q *dbsqlc.Queries) error {
		var err error
		ref, err = s.write(ctx, q, in, saveBase, revisionContent{spec: raw, base: in.BaseVersion, summary: in.Summary, check: in.QueryCheck}, who, cols)
		return err
	})
	switch {
	case isForeignKey(err, dashboardForeignKey):
		return dashboards.ProposalRef{}, dashboards.ErrNotFound
	case err != nil:
		return dashboards.ProposalRef{}, err
	}
	s.logger.InfoContext(ctx, "proposal saved",
		slog.String("actor_id", who.ID), slog.String("proposal_id", ref.ID), slog.String("dashboard_id", in.DashboardID.String()),
		slog.Int("revision", ref.Revision), slog.Bool("opened", ref.Opened))
	return ref, nil
}

func (s *Service) write(ctx context.Context, q *dbsqlc.Queries, in dashboards.ProposeInput, saveBase *spec.Dashboard, next revisionContent, who actor.Actor, cols actor.Columns) (dashboards.ProposalRef, error) {
	if err := s.dashboards.Placement().SaveProposal(ctx, q, in.DashboardID, queryproxy.DatasourceRefs(in.Spec)); err != nil {
		return dashboards.ProposalRef{}, err
	}
	if err := placement.AnswerOnDashboard(ctx, q, cols.RunID, in.DashboardID); err != nil {
		return dashboards.ProposalRef{}, err
	}
	if err := lockSlot(ctx, q, in.DashboardID, cols); err != nil {
		return dashboards.ProposalRef{}, err
	}
	locked, found, err := lockOpen(ctx, q, in.DashboardID, cols)
	if err != nil {
		return dashboards.ProposalRef{}, err
	}
	var ref dashboards.ProposalRef
	if !found {
		ref, err = insertProposal(ctx, q, in, next, who, cols)
	} else {
		ref, err = foldIntoOpen(ctx, q, in, saveBase, locked, next, who)
	}
	if err != nil || in.InTx == nil {
		return ref, err
	}
	return ref, in.InTx(q)
}

func foldIntoOpen(ctx context.Context, q *dbsqlc.Queries, in dashboards.ProposeInput, saveBase *spec.Dashboard, locked openProposal, next revisionContent, who actor.Actor) (dashboards.ProposalRef, error) {
	h, err := readHead(ctx, q, locked.id)
	if err != nil {
		return dashboards.ProposalRef{}, err
	}
	if next.spec, next.base, err = foldOnto(ctx, q, in, saveBase, h); err != nil {
		return dashboards.ProposalRef{}, err
	}
	return addRevision(ctx, q, locked.id, h.row.Title, in.DashboardID, awaitsOf(in), next, who)
}

func awaitsOf(in dashboards.ProposeInput) dashboards.Awaits {
	if in.Awaits == dashboards.AwaitsRequester {
		return dashboards.AwaitsRequester
	}
	return dashboards.AwaitsEditors
}

type revisionContent struct {
	spec    []byte
	base    int
	summary string
	check   dashboards.QueryCheck
}

func foldOnto(ctx context.Context, q *dbsqlc.Queries, in dashboards.ProposeInput, saveBase *spec.Dashboard, h head) ([]byte, int, error) {
	var headSpec spec.Dashboard
	if err := json.Unmarshal(h.spec, &headSpec); err != nil {
		return nil, 0, fmt.Errorf("decode proposal spec: %w", err)
	}
	headBase := saveBase
	if h.baseVersion != in.BaseVersion {
		raw, err := q.GetDashboardVersionSpec(ctx, dbsqlc.GetDashboardVersionSpecParams{ID: in.DashboardID, Version: httpapi.Int32(h.baseVersion)})
		if err != nil {
			return nil, 0, fmt.Errorf("get proposal base version spec: %w", err)
		}
		headBase = &spec.Dashboard{}
		if err := json.Unmarshal(raw, headBase); err != nil {
			return nil, 0, fmt.Errorf("decode proposal base version spec: %w", err)
		}
	}
	folded, base, err := fold(headBase, &headSpec, saveBase, in.Spec, h.baseVersion, in.BaseVersion)
	if err != nil {
		return nil, 0, err
	}
	raw, err := json.Marshal(folded)
	if err != nil {
		return nil, 0, fmt.Errorf("marshal folded spec: %w", err)
	}
	return raw, base, nil
}

func insertProposal(ctx context.Context, q *dbsqlc.Queries, in dashboards.ProposeInput, next revisionContent, who actor.Actor, cols actor.Columns) (dashboards.ProposalRef, error) {
	row, err := q.InsertProposal(ctx, dbsqlc.InsertProposalParams{
		DashboardID:  in.DashboardID,
		Title:        truncate(next.summary, maxTitleRunes),
		AuthorKind:   cols.Kind,
		AuthorID:     cols.ID,
		AuthorName:   cols.Name,
		Origin:       cols.Origin,
		OriginClient: cols.Client,
		RunID:        cols.RunID,
		Awaits:       string(awaitsOf(in)),
	})
	if err != nil {
		return dashboards.ProposalRef{}, fmt.Errorf("insert proposal: %w", err)
	}
	if err := insertRevision(ctx, q, row.ID, int(row.Revision), next); err != nil {
		return dashboards.ProposalRef{}, err
	}
	base := next.base
	if err := appendEvent(ctx, q, activity.TypeProposalOpened, who, row.ID, in.DashboardID, eventData{Title: row.Title, Revision: int(row.Revision), BaseVersion: &base}); err != nil {
		return dashboards.ProposalRef{}, err
	}
	return dashboards.ProposalRef{ID: row.ID.String(), Revision: int(row.Revision), Opened: true, Awaits: awaitsOf(in)}, nil
}

func addRevision(ctx context.Context, q *dbsqlc.Queries, id pgtype.UUID, title string, dashboardID pgtype.UUID, awaits dashboards.Awaits, next revisionContent, who actor.Actor) (dashboards.ProposalRef, error) {
	if summary := truncate(next.summary, maxTitleRunes); summary != "" {
		title = summary
	}
	revision, err := q.AdvanceProposalRevision(ctx, dbsqlc.AdvanceProposalRevisionParams{ID: id, Title: title, Awaits: string(awaits)})
	if err != nil {
		return dashboards.ProposalRef{}, fmt.Errorf("advance proposal revision: %w", err)
	}
	if err := insertRevision(ctx, q, id, int(revision), next); err != nil {
		return dashboards.ProposalRef{}, err
	}
	base := next.base
	if err := appendEvent(ctx, q, activity.TypeProposalUpdated, who, id, dashboardID, eventData{Title: title, Revision: int(revision), BaseVersion: &base}); err != nil {
		return dashboards.ProposalRef{}, err
	}
	return dashboards.ProposalRef{ID: id.String(), Revision: int(revision), Awaits: awaits}, nil
}

func insertRevision(ctx context.Context, q *dbsqlc.Queries, id pgtype.UUID, revision int, next revisionContent) error {
	err := q.InsertProposalRevision(ctx, dbsqlc.InsertProposalRevisionParams{
		ProposalID:     id,
		Revision:       httpapi.Int32(revision),
		BaseVersion:    httpapi.Int32(next.base),
		Spec:           next.spec,
		Summary:        next.summary,
		CheckedPanels:  pgtype.Int4{Int32: httpapi.Int32(next.check.Checked), Valid: true},
		PanelsWithData: pgtype.Int4{Int32: httpapi.Int32(next.check.WithData), Valid: true},
	})
	if err != nil {
		return fmt.Errorf("insert proposal revision: %w", err)
	}
	return nil
}

func (s *Service) itemFor(ctx context.Context, by auth.Principal, h head, abilities folders.Abilities, latest int) Item {
	item := itemOf(h.row, h.baseVersion, h.summary, h.merged)
	item.LatestVersion = latest
	item.Behind = latest > item.BaseVersion
	item.AllowedActions = allowedActions(factsOf(ctx, by, h.row, abilities))
	return item
}

func factsOf(ctx context.Context, by auth.Principal, row dbsqlc.Proposal, abilities folders.Abilities) facts {
	return facts{
		state:   State(row.State),
		author:  string(by.Kind) == row.AuthorKind && by.ID == row.AuthorID.String(),
		edit:    abilities.Edit,
		propose: grantmode.From(ctx) == grantmode.Propose,
	}
}

func (s *Service) PreviewDashboard(ctx context.Context, by auth.Principal, id pgtype.UUID) (*spec.Dashboard, error) {
	h, _, err := s.load(ctx, by, id)
	if err != nil {
		return nil, err
	}
	var d spec.Dashboard
	if err := json.Unmarshal(h.spec, &d); err != nil {
		return nil, fmt.Errorf("decode proposal spec: %w", err)
	}
	return &d, nil
}

func (s *Service) Get(ctx context.Context, by auth.Principal, id pgtype.UUID) (Proposal, error) {
	h, access, err := s.load(ctx, by, id)
	if err != nil {
		return Proposal{}, err
	}
	_, latest, err := s.dashboards.Get(ctx, h.row.DashboardID)
	if errors.Is(err, dashboards.ErrNotFound) {
		return Proposal{}, ErrNotFound
	}
	if err != nil {
		return Proposal{}, err
	}
	var headSpec spec.Dashboard
	if err := json.Unmarshal(h.spec, &headSpec); err != nil {
		return Proposal{}, fmt.Errorf("decode proposal spec: %w", err)
	}
	base, err := s.dashboards.VersionSpec(ctx, h.row.DashboardID, h.baseVersion)
	if err != nil {
		return Proposal{}, err
	}
	p := Proposal{
		Item:      s.itemFor(ctx, by, h, access.Abilities, latest.Number),
		Spec:      &headSpec,
		Changes:   spec.Changes(base, &headSpec),
		Diff:      spec.Diff(base, &headSpec),
		Conflicts: []spec.Conflict{},
		Check:     h.check,
	}
	p.Panels, p.Counts = panelPreview(base, &headSpec, p.Changes, p.Diff)
	p.Target = targetVersion(p.Item)
	if p.Waiting, err = s.waitingFor(ctx, p.Item, h.row); err != nil {
		return Proposal{}, err
	}
	if err := s.countComments(ctx, h.row.DashboardID, p.Panels); err != nil {
		return Proposal{}, err
	}
	if p.State == StateOpen && p.Behind {
		merge, err := spec.Merge3(base, latest.Spec, &headSpec)
		if err != nil {
			return Proposal{}, fmt.Errorf("merge proposal onto the latest version: %w", err)
		}
		p.Conflicts = append(p.Conflicts, merge.Conflicts...)
	}
	err = s.withAgents(ctx, by, &p.Item)
	return p, err
}

func (s *Service) withAgents(ctx context.Context, by auth.Principal, items ...*Item) error {
	actors := make([]actor.Actor, len(items))
	pointers := make([]*actor.Actor, len(items))
	for i, item := range items {
		actors[i] = authorActor(*item)
		pointers[i] = &actors[i]
	}
	err := actor.Resolve(ctx, s.db.Queries(), s.access.Sight(by), pointers...)
	for i, item := range items {
		item.Agent = actors[i].Agent
	}
	return err
}

func (s *Service) countComments(ctx context.Context, dashboardID pgtype.UUID, changes []PanelChange) error {
	removed := removedPanels(changes)
	if len(removed) == 0 {
		return nil
	}
	rows, err := s.db.Queries().CountPanelComments(ctx, dbsqlc.CountPanelCommentsParams{DashboardID: dashboardID, PanelIds: removed})
	if err != nil {
		return fmt.Errorf("count comments on removed panels: %w", err)
	}
	counts := make(map[string]int, len(rows))
	for _, r := range rows {
		counts[r.PanelID] = int(r.Comments)
	}
	withComments(changes, counts)
	return nil
}

func (s *Service) List(ctx context.Context, by auth.Principal, q ListQuery) (Page, error) {
	access, err := s.dashboardAccess(ctx, by, q.DashboardID)
	if err != nil {
		return Page{}, err
	}
	params := dbsqlc.ListDashboardProposalsParams{DashboardID: q.DashboardID, RunID: q.RunID}
	if params.State, err = stateFilter(q.State); err != nil {
		return Page{}, err
	}
	limit := q.Limit
	if limit < 1 || limit > maxLimit {
		limit = defaultLimit
	}
	params.RowLimit = httpapi.Int32(limit + 1)
	after, ok := httpapi.DecodeTimeCursor(q.Cursor)
	if !ok {
		return Page{}, dashboards.ErrInvalidCursor
	}
	if after != nil {
		params.BeforeAt = pgtype.Timestamptz{Time: after.Time, Valid: true}
		params.BeforeID = after.ID
	}
	rows, err := s.db.Queries().ListDashboardProposals(ctx, params)
	if err != nil {
		return Page{}, fmt.Errorf("list proposals: %w", err)
	}
	latest, err := s.dashboards.LatestVersion(ctx, q.DashboardID)
	if err != nil {
		return Page{}, err
	}
	page := Page{Items: make([]Item, 0, min(len(rows), limit))}
	for i, r := range rows {
		if i == limit {
			last := page.Items[limit-1]
			page.NextCursor = httpapi.EncodeTimeCursor(last.CreatedAt, last.ID)
			break
		}
		h := head{row: r.Proposal, baseVersion: int(r.BaseVersion), summary: r.Summary, merged: r.MergedVersion}
		page.Items = append(page.Items, s.itemFor(ctx, by, h, access.Abilities, latest))
	}
	return page, s.withAgents(ctx, by, itemPointers(page.Items)...)
}

func stateFilter(state string) (pgtype.Text, error) {
	switch state {
	case "", string(StateOpen):
		return pgtype.Text{String: string(StateOpen), Valid: true}, nil
	case string(StateMerged), string(StateDiscarded):
		return pgtype.Text{String: state, Valid: true}, nil
	case StateFilterAll:
		return pgtype.Text{}, nil
	}
	return pgtype.Text{}, &dashboards.InvalidInputError{Message: "state must be open, merged, discarded or all"}
}

func itemPointers(items []Item) []*Item {
	out := make([]*Item, len(items))
	for i := range items {
		out[i] = &items[i]
	}
	return out
}

func checkChoices(choices []spec.Choice) error {
	for _, c := range choices {
		switch c.Kind {
		case spec.UnitPanel, spec.UnitVariable, spec.UnitSetting:
		default:
			return &dashboards.InvalidInputError{Message: "a choice's kind must be panel, variable or setting"}
		}
		if err := checkSide(c.Take); err != nil {
			return err
		}
	}
	return nil
}

func checkSide(take spec.Side) error {
	if take != spec.SideOurs && take != spec.SideTheirs {
		return &dashboards.InvalidInputError{Message: "a choice's take must be ours or theirs"}
	}
	return nil
}

func (s *Service) Merge(ctx context.Context, by auth.Principal, id pgtype.UUID, revision int, choices []spec.Choice) (Proposal, error) {
	h, access, err := s.load(ctx, by, id)
	if err != nil {
		return Proposal{}, err
	}
	f := factsOf(ctx, by, h.row, access.Abilities)
	switch {
	case f.state != StateOpen:
		return Proposal{}, ProposalMachine.Refuse(f.state, ActionMerge, f.can)
	case f.propose:
		return Proposal{}, ErrProposeMode
	case !f.edit:
		return Proposal{}, ErrForbidden
	case revision != int(h.row.Revision):
		return Proposal{}, &ChangedError{Revision: int(h.row.Revision)}
	}
	if err := checkChoices(choices); err != nil {
		return Proposal{}, err
	}
	who := actor.In(ctx, by, "")
	cols, err := who.Columns()
	if err != nil {
		return Proposal{}, err
	}
	var savedVersion *int
	merged := func(ctx context.Context, q *dbsqlc.Queries, version *int) error {
		savedVersion = version
		if err := closeProposal(ctx, q, h, StateMerged, cols, ""); err != nil {
			return err
		}
		return appendEvent(ctx, q, activity.TypeProposalMerged, who, h.row.ID, h.row.DashboardID, mergedEventData{Title: h.row.Title, Revision: int(h.row.Revision), Version: version})
	}
	res, err := s.dashboards.Save(ctx, by, dashboards.SaveInput{
		DashboardID:    h.row.DashboardID,
		Parent:         h.baseVersion,
		Spec:           h.spec,
		Summary:        h.summary,
		Partial:        true,
		Merge:          true,
		Choices:        choices,
		MergedProposal: h.row.ID,
		InTx: func(q *dbsqlc.Queries, version int) error {
			return merged(ctx, q, &version)
		},
	})
	if err == nil && res.Replayed {
		err = s.db.InTx(ctx, func(q *dbsqlc.Queries) error { return merged(ctx, q, nil) })
	}
	if errors.Is(err, errLostClose) {
		return Proposal{}, s.lost(ctx, id, f.can, ActionMerge)
	}
	if err != nil {
		return Proposal{}, err
	}
	s.logger.InfoContext(ctx, "proposal merged",
		slog.String("actor_id", by.ID), slog.String("proposal_id", id.String()), slog.String("dashboard_id", h.row.DashboardID.String()))
	s.announceClosed(ctx, by, Closure{ProposalID: id, State: StateMerged, Version: savedVersion})
	p, err := s.Get(ctx, by, id)
	if savedVersion != nil {
		p.Warning = res.Dashboard.ManagedBy.EditWarning()
	}
	return p, err
}

func (s *Service) lost(ctx context.Context, id pgtype.UUID, can func(lifecycle.Who) bool, a Action) error {
	h, err := s.head(ctx, id)
	if err != nil {
		return err
	}
	if State(h.row.State) != StateOpen {
		return ProposalMachine.Refuse(State(h.row.State), a, can)
	}
	return &ChangedError{Revision: int(h.row.Revision)}
}

func cleanReason(reason string) (string, error) {
	reason = strings.TrimSpace(reason)
	if utf8.RuneCountInString(reason) > maxReasonRunes {
		return "", &dashboards.InvalidInputError{Message: fmt.Sprintf("reason must be at most %d characters", maxReasonRunes)}
	}
	if strings.ContainsRune(reason, 0) {
		return "", &dashboards.InvalidInputError{Message: "reason must not contain the NUL character"}
	}
	return reason, nil
}

func (s *Service) Discard(ctx context.Context, by auth.Principal, id pgtype.UUID, reason string) (Proposal, error) {
	reason, err := cleanReason(reason)
	if err != nil {
		return Proposal{}, err
	}
	h, access, err := s.load(ctx, by, id)
	if err != nil {
		return Proposal{}, err
	}
	f := factsOf(ctx, by, h.row, access.Abilities)
	switch {
	case f.state != StateOpen:
		return Proposal{}, ProposalMachine.Refuse(f.state, ActionDiscard, f.can)
	case !slices.Contains(allowedActions(f), ActionDiscard):
		return Proposal{}, ErrForbidden
	}
	who := actor.In(ctx, by, "")
	cols, err := who.Columns()
	if err != nil {
		return Proposal{}, err
	}
	err = s.db.InTx(ctx, func(q *dbsqlc.Queries) error {
		if err := closeProposal(ctx, q, h, StateDiscarded, cols, reason); err != nil {
			return err
		}
		return appendEvent(ctx, q, activity.TypeProposalDiscarded, who, h.row.ID, h.row.DashboardID, eventData{Title: h.row.Title, Revision: int(h.row.Revision)})
	})
	if errors.Is(err, errLostClose) {
		return Proposal{}, s.lost(ctx, id, f.can, ActionDiscard)
	}
	if err != nil {
		return Proposal{}, err
	}
	s.logger.InfoContext(ctx, "proposal discarded",
		slog.String("actor_id", by.ID), slog.String("proposal_id", id.String()), slog.String("dashboard_id", h.row.DashboardID.String()))
	s.announceClosed(ctx, by, Closure{ProposalID: id, State: StateDiscarded, Reason: reason})
	return s.Get(ctx, by, id)
}
