package revisions

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/observebase/observebase/internal/auth"
	"github.com/observebase/observebase/internal/db"
	"github.com/observebase/observebase/internal/lifecycle"
	"github.com/observebase/observebase/internal/objects"
)

func (s *Service) Objects() []objects.Kind {
	return []objects.Kind{runObjects{s}}
}

type runObjects struct{ s *Service }

func (runObjects) Name() string { return ContextRun }

const runCardTime = "2006-01-02 15:04 UTC"

func (k runObjects) Card(ctx context.Context, by auth.Principal, ref objects.Ref, _ int) (objects.Card, error) {
	run, err := k.shared(ctx, by, ref.ID)
	if err != nil {
		return objects.Card{}, err
	}
	agent := cmp.Or(run.AgentName, "an agent")
	started := run.CreatedAt.Time.UTC().Format(runCardTime)
	card := objects.Card{
		Ref:   objects.Ref{Kind: ContextRun, ID: run.ID.String()},
		Title: "Run of " + agent + ", " + started,
		Text:  fmt.Sprintf("Run of %s on %s, %s.", agent, started, strings.ReplaceAll(run.State, "_", " ")),
	}
	if run.ObservationID.Valid {
		card.Links = append(card.Links, objects.Ref{Kind: ContextObservation, ID: run.ObservationID.String()})
		if err := k.place(ctx, by, run.ObservationID, &card); err != nil {
			return objects.Card{}, err
		}
	}
	answer, err := k.s.db.Queries().GetFindingByAgentRequest(ctx, run.ID)
	switch {
	case errors.Is(err, pgx.ErrNoRows):
		return card, nil
	case err != nil:
		return objects.Card{}, fmt.Errorf("read the answer of a run: %w", err)
	}
	card.Title = answer.Answer.Title
	card.AdminsOnly = card.AdminsOnly || answer.KeptWithAdmins
	card.Text += "\n" + strings.TrimSpace(answer.Answer.Markdown)
	card.Links = append(card.Links, objects.Ref{Kind: "answer", ID: answer.Answer.ID.String()})
	return card, nil
}

func (k runObjects) State(ctx context.Context, by auth.Principal, ref objects.Ref) (lifecycle.View, error) {
	run, err := k.shared(ctx, by, ref.ID)
	if err != nil {
		return lifecycle.View{}, err
	}
	return lifecycle.ViewOf[string, string](run.State, nil), nil
}

func (k runObjects) shared(ctx context.Context, by auth.Principal, rawID string) (Run, error) {
	id, err := db.ParseUUID(rawID)
	if err != nil {
		return Run{}, objects.ErrNotFound
	}
	run, withoutAccess, err := k.s.pageOf(ctx, by, id).resolve(id)
	switch {
	case errors.Is(err, ErrRequestNotFound):
		return Run{}, objects.ErrNotFound
	case err != nil:
		return Run{}, err
	case withoutAccess || run.ChatID.Valid:
		return Run{}, objects.ErrNotFound
	}
	return run, nil
}

func (k runObjects) place(ctx context.Context, by auth.Principal, observation pgtype.UUID, card *objects.Card) error {
	row, err := k.s.db.Queries().ObservationByID(ctx, observation)
	if err != nil {
		return fmt.Errorf("read the observation of a run: %w", err)
	}
	folder, _, err := k.s.access.Folder(ctx, by, row.FolderID)
	if err != nil {
		return fmt.Errorf("read the folder of a run: %w", err)
	}
	card.Folder, card.AdminsOnly = folder.ID.String(), folder.AdminsOnly
	return nil
}
