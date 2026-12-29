package studio

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"time"

	"github.com/jackc/pgx/v5/pgtype"

	"github.com/observebase/observebase/internal/activity"
	"github.com/observebase/observebase/internal/auth"
	"github.com/observebase/observebase/internal/db"
	"github.com/observebase/observebase/internal/db/dbsqlc"
	"github.com/observebase/observebase/internal/egress"
	"github.com/observebase/observebase/internal/folders"
	"github.com/observebase/observebase/internal/forbidden"
	"github.com/observebase/observebase/internal/httpapi"
	"github.com/observebase/observebase/internal/lifecycle"
	"github.com/observebase/observebase/internal/logattrs"
	"github.com/observebase/observebase/internal/observations"
	"github.com/observebase/observebase/internal/revisions"
	"github.com/observebase/observebase/internal/sealed"
	"github.com/observebase/observebase/internal/workspace"
)

type Observations interface {
	Create(ctx context.Context, by auth.Principal, in observations.CreateInput) (observations.Observation, error)
	CreateWith(ctx context.Context, by auth.Principal, in observations.CreateInput, alsoInTx func(q *dbsqlc.Queries, id pgtype.UUID) error) (observations.Observation, error)
	Update(ctx context.Context, by auth.Principal, id pgtype.UUID, in observations.UpdateInput) (observations.Observation, error)
	Delete(ctx context.Context, by auth.Principal, id pgtype.UUID) error
	Access(ctx context.Context, by auth.Principal, id pgtype.UUID) (observations.Placement, error)
	AddBlock(ctx context.Context, by auth.Principal, observationID pgtype.UUID, in observations.BlockInput) (observations.Block, error)
	UpdateBlock(ctx context.Context, by auth.Principal, blockID pgtype.UUID, in observations.BlockChange) (observations.Block, error)
}

type ToolInfo struct {
	Name        string
	Description string
}

type Tools interface {
	Check(ctx context.Context, owner auth.Principal, names []string) error
	Allowable(ctx context.Context, owner auth.Principal) []ToolInfo
}

func (s *Service) Catalogue(ctx context.Context, by auth.Principal, agent *pgtype.UUID) ([]ToolInfo, error) {
	if agent == nil {
		return s.Tools.Allowable(ctx, by), nil
	}
	row, err := s.open(ctx, by, *agent)
	if err != nil {
		return nil, err
	}
	if err := permit(by, row, ActionUpdate); err != nil {
		return nil, err
	}
	owner, err := s.ownerOf(ctx, by, row)
	switch {
	case errors.Is(err, auth.ErrPrincipalGone):
		return nil, &InvalidInputError{Code: CodeScopeNotRead, Message: "the owner of this agent is gone, so its tools cannot be listed", Cause: err}
	case err != nil:
		return nil, err
	}
	return s.Tools.Allowable(ctx, owner), nil
}

type Principals interface {
	Principal(ctx context.Context, kind auth.PrincipalKind, id string) (auth.Principal, error)
}

type AgentRuns interface {
	EndRunsOfDeletedAgent(ctx context.Context, q *dbsqlc.Queries, savepoint db.Savepoint, agentID pgtype.UUID) ([]revisions.Run, error)
}

type A2ATasks interface {
	CancelTasks(ctx context.Context, agent dbsqlc.Agent, runs []revisions.Run)
}

type Config struct {
	DB                 *db.DB
	Access             *folders.Access
	Observations       Observations
	Tools              Tools
	Principals         Principals
	Runs               Runs
	AgentRuns          AgentRuns
	A2ATasks           A2ATasks
	DatasourceReadable revisions.DatasourceReadable
	Choice             func(ctx context.Context, model, effort *string) (string, error)
	Priced             func(ctx context.Context, model *string) (bool, error)
	Activity           ActivitySource
	Rules              RuleReader
	Now                func() time.Time
	BuiltIn            func(ctx context.Context) bool
	Logger             *slog.Logger
	Key                sealed.Sealer
	Egress             *egress.Client
	MayAsk             func(ctx context.Context, by auth.Principal, agent pgtype.UUID) (bool, error)

	TriggersStartPaused bool
}

type Service struct {
	store *store
	Config
}

func (s *Service) builtInOff(ctx context.Context) bool { return s.BuiltIn != nil && !s.BuiltIn(ctx) }

func (s *Service) offFor(ctx context.Context, row dbsqlc.Agent) bool {
	return s.builtInOff(ctx) && !isA2A(row)
}

func New(cfg Config) *Service {
	return &Service{store: &store{db: cfg.DB}, Config: cfg}
}

func isOwner(by auth.Principal, row dbsqlc.Agent) bool {
	return string(by.Kind) == row.OwnerKind && by.ID == row.OwnerID.String()
}

func ownerMayChange(owner auth.Principal) bool { return owner.Role.AtLeast(auth.RoleEditor) }

func capabilities(by auth.Principal, row dbsqlc.Agent) func(lifecycle.Who) bool {
	return func(w lifecycle.Who) bool {
		switch w {
		case lifecycle.Requester:
			return isOwner(by, row) && !isA2A(row)
		case lifecycle.RequesterWhoEdits:
			return isOwner(by, row) && !isA2A(row) && ownerMayChange(by)
		case lifecycle.Admin:
			return by.Role.AtLeast(auth.RoleAdmin)
		case lifecycle.Editor:
			return by.Role.AtLeast(auth.RoleEditor)
		}
		return false
	}
}

func permit(by auth.Principal, row dbsqlc.Agent, a Action) error {
	allowed := capabilities(by, row)
	from := State(row.State)
	if mv, found := Machine.Find(from, a); found {
		for _, w := range mv.Who {
			if w != lifecycle.System && allowed(w) {
				return nil
			}
		}
	}
	if !allowedInSomeState(a, allowed) {
		return notAllowed(isOwner(by, row) && !isA2A(row))
	}
	refusal := Machine.Refuse(from, a, allowed)
	if why, ok := noRunReasons[from]; ok && a == ActionRun {
		refusal.Reason = why
		refusal.Cause = errors.New(row.Name + " " + why)
	}
	return refusal
}

func allowedInSomeState(a Action, allowed func(lifecycle.Who) bool) bool {
	return slices.ContainsFunc(Machine.Moves, func(mv lifecycle.Move[State, Action]) bool {
		return mv.Action == a && slices.ContainsFunc(mv.Who, allowed)
	})
}

const didNotStart = "so this run did not start"

var noRunReasons = map[State]string{
	StatePaused:            "is paused, " + didNotStart,
	StatePausedBudget:      "has used its monthly budget, " + didNotStart + "; it runs again when the month turns (UTC) or its budget is raised or turned off",
	StateStoppedLostAccess: "is stopped because its owner lost access to part of its scope, " + didNotStart,
	StateUnreachable:       "did not answer at its endpoint, " + didNotStart + "; it runs again once it answers or an Admin resumes it",
}

func needEditor() error {
	return forbidden.Need(folders.ErrForbidden, forbidden.NeedsRole(string(auth.RoleEditor)))
}

func notAllowed(asOwner bool) error {
	message := ownerOrAdminMessage
	if asOwner {
		message = ownerBelowEditorMessage
	}
	return forbidden.Need(folders.ErrForbidden, forbidden.Body{Error: message, Code: forbidden.Code})
}

func (s *Service) visible(ctx context.Context, by auth.Principal, row dbsqlc.Agent) bool {
	if isOwner(by, row) || by.Role.AtLeast(auth.RoleAdmin) {
		return true
	}
	if !row.ObservationID.Valid {
		return false
	}
	placed, err := s.Observations.Access(ctx, by, row.ObservationID)
	return err == nil && placed.Abilities.View
}

func (s *Service) open(ctx context.Context, by auth.Principal, id pgtype.UUID) (dbsqlc.Agent, error) {
	return s.openWith(ctx, by, id, s.store.get)
}

func (s *Service) openKept(ctx context.Context, by auth.Principal, id pgtype.UUID) (dbsqlc.Agent, error) {
	return s.openWith(ctx, by, id, s.store.getKept)
}

func (s *Service) openListed(ctx context.Context, by auth.Principal, id pgtype.UUID) (row dbsqlc.Agent, whole bool, err error) {
	row, err = s.store.getKept(ctx, id)
	if err != nil {
		return dbsqlc.Agent{}, false, err
	}
	whole = s.visible(ctx, by, row)
	if !whole && (isA2A(row) || row.DeletedAt.Valid) {
		return dbsqlc.Agent{}, false, ErrNotFound
	}
	return row, whole, nil
}

func (s *Service) openWith(ctx context.Context, by auth.Principal, id pgtype.UUID, get func(context.Context, pgtype.UUID) (dbsqlc.Agent, error)) (dbsqlc.Agent, error) {
	row, err := get(ctx, id)
	if err != nil {
		return dbsqlc.Agent{}, err
	}
	if !s.visible(ctx, by, row) {
		return dbsqlc.Agent{}, ErrNotFound
	}
	return row, nil
}

func (s *Service) ownerOf(ctx context.Context, by auth.Principal, row dbsqlc.Agent) (auth.Principal, error) {
	if isOwner(by, row) {
		return by, nil
	}
	return s.Principals.Principal(ctx, auth.PrincipalKind(row.OwnerKind), row.OwnerID.String())
}

func (s *Service) Create(ctx context.Context, by auth.Principal, in Input) (Agent, error) {
	if in.A2A != nil {
		return s.createA2A(ctx, by, in)
	}
	if !by.Role.AtLeast(auth.RoleEditor) {
		return Agent{}, needEditor()
	}
	checked, err := clean(in)
	if err != nil {
		return Agent{}, err
	}
	if err := s.checkAll(ctx, by, &checked, checks{scope: true, tools: true, choice: true, price: true}); err != nil {
		return Agent{}, err
	}
	if err := s.checkTell(ctx, nil, nil, checked); err != nil {
		return Agent{}, err
	}
	taken, err := s.store.nameTaken(ctx, checked.name, pgtype.UUID{})
	switch {
	case err != nil:
		return Agent{}, err
	case taken:
		return Agent{}, errNameTaken(checked.name)
	}
	params, err := s.store.insertParams(by, checked)
	if err != nil {
		return Agent{}, err
	}
	triggers, err := s.prepareTriggers(ctx, by, checked, in.Triggers)
	if err != nil {
		return Agent{}, err
	}
	row, err := s.saveNew(ctx, by, checked.name, in.ObservationFolderID, func(q *dbsqlc.Queries, observation pgtype.UUID) (dbsqlc.Agent, error) {
		return s.store.insertIn(ctx, q, by, params, observation, in.BuildNew)
	}, triggers)
	if err != nil {
		return Agent{}, err
	}
	s.Logger.InfoContext(ctx, "custom agent created", slog.String("actor_id", by.ID), slog.String("custom_agent_id", row.ID.String()))
	return s.one(ctx, by, row)
}

func (s *Service) saveNew(ctx context.Context, by auth.Principal, name string, folder pgtype.UUID, insert func(q *dbsqlc.Queries, observation pgtype.UUID) (dbsqlc.Agent, error), triggers []dbsqlc.InsertAgentTriggerParams) (dbsqlc.Agent, error) {
	var row dbsqlc.Agent
	_, err := s.Observations.CreateWith(ctx, by, observations.CreateInput{Title: name, FolderID: folder}, func(q *dbsqlc.Queries, observation pgtype.UUID) error {
		var err error
		if row, err = insert(q, observation); err != nil {
			return err
		}
		if err := s.insertTriggers(ctx, q, row, triggers); err != nil {
			return err
		}
		snap, err := snapshotOf(ctx, q, row)
		if err != nil {
			return err
		}
		return writeVersion(ctx, q, by, snap, nil, created)
	})
	if errors.Is(err, observations.ErrFolderNotFound) {
		return row, &InvalidInputError{Code: CodeScopeNotRead, Message: "observation_folder_id names a folder that does not exist or that you cannot see", Cause: err}
	}
	return row, err
}

func (s *Service) prepareTriggers(ctx context.Context, owner auth.Principal, in checked, triggers []TriggerInput) ([]dbsqlc.InsertAgentTriggerParams, error) {
	if len(triggers) > MaxTriggersPerAgent {
		return nil, &InvalidInputError{Code: CodeTriggerLimit, Message: fmt.Sprintf("an agent has at most %d triggers", MaxTriggersPerAgent)}
	}
	standIn := dbsqlc.Agent{DatasourceUids: in.datasources}
	out := make([]dbsqlc.InsertAgentTriggerParams, len(triggers))
	for i, t := range triggers {
		params, err := s.prepareTrigger(ctx, owner, standIn, t)
		if err != nil {
			return nil, atTrigger(i, err)
		}
		out[i] = params
	}
	return out, nil
}

func atTrigger(index int, err error) error {
	var invalid *InvalidInputError
	if errors.As(err, &invalid) {
		return &InvalidInputError{Code: invalid.Code, Message: fmt.Sprintf("triggers[%d]: %s", index, invalid.Message), Cause: err}
	}
	return err
}

func (s *Service) insertTriggers(ctx context.Context, q *dbsqlc.Queries, agent dbsqlc.Agent, triggers []dbsqlc.InsertAgentTriggerParams) error {
	if len(triggers) == 0 {
		return nil
	}
	if err := q.LockAgentTriggers(ctx, workspace.LockKey(ctx, "agent_triggers")); err != nil {
		return err
	}
	kinds := make([]string, len(triggers))
	for i, t := range triggers {
		kinds[i] = t.Kind
	}
	if err := s.checkLimits(ctx, q, agent.ID, kinds); err != nil {
		return err
	}
	for _, t := range triggers {
		if _, err := s.insertTrigger(ctx, q, agent, t); err != nil {
			return err
		}
	}
	return nil
}

type checks struct{ scope, tools, choice, price bool }

func (s *Service) checkAll(ctx context.Context, owner auth.Principal, in *checked, which checks) error {
	if which.scope {
		if err := s.checkScope(ctx, owner, in.datasources, in.folders); err != nil {
			return err
		}
	}
	if which.tools {
		if err := s.checkTools(ctx, owner, in.tools); err != nil {
			return err
		}
	}
	if which.choice {
		if err := s.checkChoice(ctx, in); err != nil {
			return err
		}
	}
	if !which.price || !in.limited() {
		return nil
	}
	return s.checkPriced(ctx, in.model)
}

func (s *Service) checkPriced(ctx context.Context, model *string) error {
	priced, err := s.Priced(ctx, model)
	if err != nil {
		return err
	}
	if priced {
		return nil
	}
	return &InvalidInputError{Code: CodeModelUnpriced, Message: unpricedMessage}
}

func (s *Service) checkChoice(ctx context.Context, in *checked) error {
	if in.model == nil && in.effort == nil {
		return nil
	}
	stored, err := s.Choice(ctx, in.model, in.effort)
	if code, ok := revisions.ChoiceCode(err); ok {
		return &InvalidInputError{Code: code, Message: err.Error(), Cause: err}
	}
	if err == nil && in.model != nil && stored != "" {
		in.model = &stored
	}
	return err
}

func (s *Service) checkTell(ctx context.Context, storedUsers, storedTeams []pgtype.UUID, in checked) error {
	q := s.store.db.Queries()
	err := unknownIDs("tell_user_ids", "user", in.tellUsers, storedUsers, func(ids []pgtype.UUID) ([]pgtype.UUID, error) {
		rows, err := q.CustomAgentTellUsers(ctx, ids)
		found := make([]pgtype.UUID, len(rows))
		for i, r := range rows {
			found[i] = r.ID
		}
		return found, err
	})
	if err != nil {
		return err
	}
	return unknownIDs("tell_team_ids", "user group", in.tellTeams, storedTeams, func(ids []pgtype.UUID) ([]pgtype.UUID, error) {
		rows, err := q.CustomAgentTellTeams(ctx, ids)
		found := make([]pgtype.UUID, len(rows))
		for i, r := range rows {
			found[i] = r.ID
		}
		return found, err
	})
}

func unknownIDs(field, noun string, wanted, stored []pgtype.UUID, lookup func([]pgtype.UUID) ([]pgtype.UUID, error)) error {
	var fresh []pgtype.UUID
	for _, id := range wanted {
		if !slices.Contains(stored, id) {
			fresh = append(fresh, id)
		}
	}
	if len(fresh) == 0 {
		return nil
	}
	found, err := lookup(fresh)
	if err != nil {
		return fmt.Errorf("check %s: %w", field, err)
	}
	for _, id := range fresh {
		if !slices.Contains(found, id) {
			return invalid("%s names a %s that does not exist here or cannot be told: %s", field, noun, id)
		}
	}
	return nil
}

func (s *Service) checkTools(ctx context.Context, owner auth.Principal, names []string) error {
	if len(names) == 0 {
		return nil
	}
	if err := s.Tools.Check(ctx, owner, names); err != nil {
		return &InvalidInputError{Code: CodeToolNotAllow, Message: err.Error(), Cause: err}
	}
	return nil
}

func (s *Service) checkScope(ctx context.Context, owner auth.Principal, datasources []string, folderIDs []pgtype.UUID) error {
	for _, uid := range datasources {
		if !s.DatasourceReadable(ctx, owner, uid) {
			return &InvalidInputError{Code: CodeScopeNotRead, Message: "datasource " + uid + " does not exist or its owner cannot read it"}
		}
	}
	if len(folderIDs) == 0 {
		return nil
	}
	levels, err := s.Access.Levels(ctx, owner)
	if err != nil && !errors.Is(err, folders.ErrForbidden) {
		return err
	}
	for _, id := range folderIDs {
		if !levels.Of(id).View {
			return &InvalidInputError{Code: CodeScopeNotRead, Message: "folder " + id.String() + " does not exist or its owner cannot read it"}
		}
	}
	return nil
}

func (s *Service) Get(ctx context.Context, by auth.Principal, id pgtype.UUID) (Agent, error) {
	row, whole, err := s.openListed(ctx, by, id)
	if err != nil {
		return Agent{}, err
	}
	out, err := s.one(ctx, by, row)
	if err != nil {
		return Agent{}, err
	}
	if !whole {
		return summaryOf(out), nil
	}
	if isOwner(by, row) || by.Role.AtLeast(auth.RoleAdmin) {
		out.Runs, err = s.runsOf(ctx, row)
	}
	return out, err
}

func (s *Service) List(ctx context.Context, by auth.Principal, filter ListFilter, page httpapi.PageRequest) (Listing, error) {
	after, ok := httpapi.DecodeTimeCursor(page.Cursor)
	if !ok || !filter.valid() {
		return Listing{}, ErrInvalidCursor
	}
	levels, err := s.Access.Levels(ctx, by)
	if err != nil && !errors.Is(err, folders.ErrForbidden) {
		return Listing{}, err
	}
	rows, total, err := s.store.list(ctx, by, by.Role.AtLeast(auth.RoleAdmin), levels.Visible(), filter.State, s.builtInOff(ctx), after, page.Limit+1, page.Offset)
	if err != nil {
		return Listing{}, err
	}
	listing := Listing{Total: total}
	if len(rows) > page.Limit {
		rows = rows[:page.Limit]
		last := rows[page.Limit-1].Agent
		listing.NextCursor = httpapi.EncodeTimeCursor(last.UpdatedAt.Time, last.ID.String())
	}
	agents := make([]dbsqlc.Agent, len(rows))
	for i, row := range rows {
		agents[i] = row.Agent
	}
	if listing.Agents, err = s.render(ctx, by, agents); err != nil {
		return listing, err
	}
	for i, row := range rows {
		if !row.Whole {
			listing.Agents[i] = summaryOf(listing.Agents[i])
		}
	}
	return listing, nil
}

func (s *Service) Update(ctx context.Context, by auth.Principal, id pgtype.UUID, patch Patch) (Agent, error) {
	if patch.empty() {
		return Agent{}, ErrNothingChanged
	}
	row, err := s.open(ctx, by, id)
	if err != nil {
		return Agent{}, err
	}
	if isA2A(row) || patch.A2A != nil {
		return s.updateA2A(ctx, by, row, patch)
	}
	plan := func(current dbsqlc.Agent) (change, error) {
		checked, err := clean(merge(current, patch))
		if err != nil {
			return change{}, err
		}
		changed := checked.differences(storedOf(current))
		if len(changed) == 0 {
			return change{}, nil
		}
		if err := s.recheck(ctx, by, current, &checked, changed); err != nil {
			return change{}, err
		}
		return change{in: checked, changed: changed}, nil
	}
	done, err := s.store.update(ctx, by, id, plan, func(current dbsqlc.Agent) error {
		return permit(by, current, ActionUpdate)
	})
	if err != nil {
		return Agent{}, err
	}
	if len(done.changed) == 0 {
		return s.one(ctx, by, done.after)
	}
	updated := done.after
	if updated.Name != done.before.Name {
		s.rename(ctx, by, updated)
	}
	if settled, err := s.resettle(ctx, updated, done.changed); err != nil {
		s.Logger.WarnContext(ctx, "custom agent budget state was not settled after a change",
			logattrs.Failure("custom_agent_settle_failed", err, slog.String("custom_agent_id", id.String()))...)
	} else {
		updated = settled
	}
	s.Logger.InfoContext(ctx, "custom agent updated", slog.String("actor_id", by.ID), slog.String("custom_agent_id", id.String()))
	return s.one(ctx, by, updated)
}

func (s *Service) recheck(ctx context.Context, by auth.Principal, row dbsqlc.Agent, in *checked, changed []string) error {
	which := checks{
		scope:  slices.Contains(changed, "datasource_uids") || slices.Contains(changed, "folder_ids"),
		tools:  slices.Contains(changed, "tools"),
		choice: slices.Contains(changed, "model") || slices.Contains(changed, "effort"),
	}
	which.price = which.choice || !limited(row) && in.limited()
	if row.Name != in.name {
		taken, err := s.store.nameTaken(ctx, in.name, row.ID)
		switch {
		case err != nil:
			return err
		case taken:
			return errNameTaken(in.name)
		}
	}
	if err := s.checkTell(ctx, row.TellUserIds, row.TellTeamIds, *in); err != nil {
		return err
	}
	if which == (checks{}) {
		return nil
	}
	owner, err := s.ownerOf(ctx, by, row)
	switch {
	case errors.Is(err, auth.ErrPrincipalGone):
		return &InvalidInputError{Code: CodeScopeNotRead, Message: "the owner of this agent is gone, so its scope and tools cannot be checked", Cause: err}
	case err != nil:
		return err
	}
	return s.checkAll(ctx, owner, in, which)
}

func (s *Service) rename(ctx context.Context, by auth.Principal, row dbsqlc.Agent) {
	row, err := s.withLiveObservation(ctx, s.store.db.Queries(), row)
	if err != nil || !row.ObservationID.Valid {
		return
	}
	title := row.Name
	if _, err := s.Observations.Update(ctx, by, row.ObservationID, observations.UpdateInput{Title: &title}); err != nil {
		s.Logger.WarnContext(ctx, "observation of a renamed custom agent kept its old title",
			slog.String("custom_agent_id", row.ID.String()), slog.Any("cause", err))
	}
}

func (s *Service) Pause(ctx context.Context, by auth.Principal, id pgtype.UUID) (Agent, error) {
	return s.move(ctx, by, id, ActionPause, StatePaused, activity.TypeCustomAgentPaused)
}

func (s *Service) Resume(ctx context.Context, by auth.Principal, id pgtype.UUID) (Agent, error) {
	row, err := s.open(ctx, by, id)
	if err != nil {
		return Agent{}, err
	}
	if err := permit(by, row, ActionResume); err != nil {
		return Agent{}, err
	}
	if err := s.stillReadable(ctx, by, row); err != nil {
		return Agent{}, err
	}
	return s.move(ctx, by, id, ActionResume, StateActive, activity.TypeCustomAgentResumed)
}

func (s *Service) stillReadable(ctx context.Context, by auth.Principal, row dbsqlc.Agent) error {
	owner, err := s.ownerOf(ctx, by, row)
	switch {
	case errors.Is(err, auth.ErrPrincipalGone):
		return &InvalidInputError{Code: CodeScopeNotRead, Message: "the owner of this agent is gone", Cause: err}
	case err != nil:
		return err
	}
	return s.checkScope(ctx, owner, row.DatasourceUids, row.FolderIds)
}

func (s *Service) move(ctx context.Context, by auth.Principal, id pgtype.UUID, a Action, to State, typ string) (Agent, error) {
	if _, err := s.open(ctx, by, id); err != nil {
		return Agent{}, err
	}
	note := func(q *dbsqlc.Queries, moved dbsqlc.Agent) error {
		return show(ctx, q, by, typ, moved, shownChange{}, nil)
	}
	row, err := s.store.setState(ctx, id, to, note, func(current dbsqlc.Agent) error { return permit(by, current, a) })
	if err != nil {
		return Agent{}, err
	}
	s.Logger.InfoContext(ctx, "custom agent state changed",
		slog.String("actor_id", by.ID), slog.String("custom_agent_id", id.String()), slog.String("state", row.State))
	return s.one(ctx, by, row)
}

func (s *Service) Delete(ctx context.Context, by auth.Principal, id pgtype.UUID) error {
	if _, err := s.open(ctx, by, id); err != nil {
		return err
	}
	var ended []revisions.Run
	gone, err := s.store.delete(ctx, id, func(current dbsqlc.Agent) error { return permit(by, current, ActionDelete) },
		func(q *dbsqlc.Queries, savepoint db.Savepoint, current dbsqlc.Agent) error {
			if s.AgentRuns == nil {
				return errors.New("no service ends the runs of a deleted agent")
			}
			if err := q.LockCustomAgentAgainstNewRuns(ctx, current.ID); err != nil {
				return fmt.Errorf("lock the agent against new runs: %w", err)
			}
			var err error
			ended, err = s.AgentRuns.EndRunsOfDeletedAgent(ctx, q, savepoint, current.ID)
			return err
		})
	if err != nil {
		return err
	}
	if isA2A(gone) && len(ended) > 0 && s.A2ATasks != nil {
		s.A2ATasks.CancelTasks(ctx, gone, ended)
	}
	s.Logger.InfoContext(ctx, "custom agent deleted", slog.String("actor_id", by.ID), slog.String("custom_agent_id", id.String()))
	return nil
}
