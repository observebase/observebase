package revisions

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/observebase/observebase/internal/auth"
	"github.com/observebase/observebase/internal/db"
	"github.com/observebase/observebase/internal/db/dbsqlc"
	"github.com/observebase/observebase/internal/httpapi"
	"github.com/observebase/observebase/internal/workspace"
	"github.com/observebase/observebase/pkg/spec"
)

const codeInvalidDraft spec.IssueCode = "invalid_request"

func (s *Service) SubmitSuggestion(ctx context.Context, dashboardID pgtype.UUID, version int, panelID, prompt string, draft json.RawMessage, by auth.Principal) (Run, error) {
	if !s.BuiltIn(ctx) {
		return Run{}, ErrUnavailable
	}
	requesterID, err := db.ParseUUID(by.ID)
	if err != nil {
		return Run{}, fmt.Errorf("requester id: %w", err)
	}
	if err := s.checkRun(ctx, RunTarget{Intent: IntentSuggest, DashboardID: dashboardID}, by); err != nil {
		return Run{}, err
	}
	if err := s.checkSuggestion(ctx, dashboardID, version, panelID, draft); err != nil {
		return Run{}, err
	}
	modelColumn, effortColumn, err := s.runColumns(ctx, Assignee{})
	if err != nil {
		return Run{}, err
	}
	var row Run
	err = s.db.InTx(ctx, func(q *dbsqlc.Queries) error {
		if err := takeSuggestSlot(ctx, q, requesterID); err != nil {
			return err
		}
		input := requestInput(ctx, prompt)
		input.PanelID = pgtype.Text{String: panelID, Valid: true}
		input.BaseVersion = pgtype.Int4{Int32: httpapi.Int32(version), Valid: true}
		if row, err = insertRun(ctx, q, newRun{
			kind: runKindRevise, intent: IntentSuggest, by: by, dashboard: dashboardID, model: modelColumn, effort: effortColumn, input: input,
		}); err != nil {
			return fmt.Errorf("enqueue suggest request: %w", err)
		}
		if err := insertDraft(ctx, q, row, draft); err != nil {
			return err
		}
		row.Draft = draft
		if row, err = InheritRestricted(ctx, q, row); err != nil {
			return err
		}
		if err := notifyWorkers(ctx, q, row.ID.String()); err != nil {
			return err
		}
		return nil
	})
	if db.IsForeignKeyViolation(err) {
		return Run{}, ErrDashboardNotFound
	}
	return row, err
}

func (s *Service) checkSuggestion(ctx context.Context, dashboardID pgtype.UUID, version int, panelID string, draft json.RawMessage) error {
	if s.specs == nil {
		return fmt.Errorf("read version spec: no spec reader configured")
	}
	if len(draft) > MaxDraftBytes {
		return ErrDraftBodyTooLarge
	}
	if _, _, err := s.baseVersionFor(ctx, dashboardID, &version); err != nil {
		return err
	}
	base, err := s.specs.VersionSpec(ctx, dashboardID, version)
	if err != nil {
		return fmt.Errorf("read version spec: %w", err)
	}
	entry, ok := base.FindPanel(panelID)
	if !ok || !entry.Panel.Type.IsEditable() {
		return ErrNotSuggestible
	}
	if len(draft) == 0 {
		return nil
	}
	return s.checkDraft(base, entry, draft)
}

func (s *Service) GetSuggestion(ctx context.Context, dashboardID, id pgtype.UUID, by auth.Principal) (Run, error) {
	q := s.db.Queries()
	found, err := q.GetSuggestRun(ctx, dbsqlc.GetSuggestRunParams{ID: id, DashboardID: dashboardID})
	row, err := LoadRunOf(ctx, q, found, err)
	if errors.Is(err, pgx.ErrNoRows) {
		return Run{}, ErrRequestNotFound
	}
	if err != nil {
		return Run{}, fmt.Errorf("get suggest request: %w", err)
	}
	if row.RequestedByKind != string(by.Kind) || row.RequestedByID.String() != by.ID {
		return Run{}, ErrRequestNotFound
	}
	s.recordRunView(ctx, row)
	return row, nil
}

func (s *Service) checkDraft(base *spec.Dashboard, entry spec.PanelEntry, draft json.RawMessage) error {
	keepsID := &DraftError{Issues: []spec.Issue{{
		Path:    entry.Pointer,
		Code:    codeInvalidDraft,
		Message: fmt.Sprintf("the draft must keep id %q and stay a data, text or dashboard list panel", entry.Panel.ID),
	}}}
	var head struct {
		ID string `json:"id"`
	}
	if json.Unmarshal(draft, &head) == nil && head.ID != entry.Panel.ID {
		return keepsID
	}
	candidate, err := spec.ApplyPanelPatch(base, spec.PanelPatch{Upsert: []json.RawMessage{draft}})
	var patchErr *spec.PatchError
	switch {
	case errors.As(err, &patchErr):
		return &DraftError{Issues: patchErr.Issues}
	case err != nil:
		return fmt.Errorf("place draft panel: %w", err)
	}
	placed, ok := placedPanel(candidate, entry)
	if !ok {
		return keepsID
	}
	raw, err := json.Marshal(placed)
	if err != nil {
		return fmt.Errorf("marshal draft panel: %w", err)
	}
	if len(raw) > spec.MaxSuggestedPanelBytes {
		return ErrDraftTooLarge
	}
	return nil
}

func placedPanel(candidate *spec.Dashboard, entry spec.PanelEntry) (*spec.Panel, bool) {
	for _, e := range candidate.AllPanels() {
		if e.Pointer == entry.Pointer {
			return e.Panel, e.Panel.ID == entry.Panel.ID && e.Panel.Type.IsEditable()
		}
	}
	return nil, false
}

func takeSuggestSlot(ctx context.Context, q *dbsqlc.Queries, requesterID pgtype.UUID) error {
	if err := q.LockRunQueue(ctx, workspace.LockKey(ctx, "agent_requests:suggest")); err != nil {
		return fmt.Errorf("lock suggest requests: %w", err)
	}
	mine, err := q.CountActiveSuggestRequestsBy(ctx, requesterID)
	if err != nil {
		return fmt.Errorf("count active suggest requests of requester: %w", err)
	}
	if mine >= MaxActiveSuggestPerPrincipal {
		return ErrTooManySuggestions
	}
	all, err := q.CountActiveSuggestRequests(ctx)
	if err != nil {
		return fmt.Errorf("count active suggest requests: %w", err)
	}
	if all >= MaxActiveSuggest {
		return ErrAgentBusy
	}
	return nil
}

func insertDraft(ctx context.Context, q *dbsqlc.Queries, row Run, draft json.RawMessage) error {
	if len(draft) == 0 {
		return nil
	}
	body, err := json.Marshal(map[string]any{"panel_id": row.Input.PanelID.String, "draft": draft})
	if err != nil {
		return fmt.Errorf("encode the suggestion draft: %w", err)
	}
	if err := q.InsertSuggestDraft(ctx, dbsqlc.InsertSuggestDraftParams{
		RunID: row.ID, DashboardID: row.DashboardID, BaseVersion: row.Input.BaseVersion, Body: body,
	}); err != nil {
		return fmt.Errorf("store the suggestion draft: %w", err)
	}
	return nil
}
