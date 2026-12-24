package answers

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/jackc/pgx/v5/pgtype"

	"github.com/observebase/observebase/internal/auth"
	"github.com/observebase/observebase/internal/db"
	"github.com/observebase/observebase/internal/folders"
	"github.com/observebase/observebase/internal/lifecycle"
	"github.com/observebase/observebase/internal/objects"
)

func (s *Service) Objects() []objects.Kind {
	return []objects.Kind{answerObjects{s}}
}

type answerObjects struct{ s *Service }

func (answerObjects) Name() string { return "answer" }

func (k answerObjects) Card(ctx context.Context, p auth.Principal, ref objects.Ref, _ int) (objects.Card, error) {
	f, err := k.s.readable(ctx, p, ref.ID, k.s.Read)
	if err != nil {
		return objects.Card{}, err
	}
	card := objects.Card{Ref: objects.Ref{Kind: "answer", ID: f.ID}, Title: f.Title, AdminsOnly: f.Restricted}
	where := "a chat, not saved"
	if f.Saved() {
		where = "its observation"
		card.Links = append(card.Links, objects.Ref{Kind: "observation", ID: f.ObservationID})
	}
	if f.Folder != nil {
		card.Folder, card.AdminsOnly = f.Folder.ID.String(), f.Restricted || f.Folder.AdminsOnly
	}
	for _, dashboard := range []string{f.DashboardID, f.AskOnID} {
		if ref := (objects.Ref{Kind: "dashboard", ID: dashboard}); dashboard != "" && !slices.Contains(card.Links, ref) {
			card.Links = append(card.Links, ref)
		}
	}
	card.Text = fmt.Sprintf("Answer in %s, from %s to %s.\n%s", where, f.From.UTC().Format(cardTime), f.To.UTC().Format(cardTime), strings.TrimSpace(f.Markdown))
	return card, nil
}

func (k answerObjects) State(ctx context.Context, p auth.Principal, ref objects.Ref) (lifecycle.View, error) {
	f, err := k.s.readable(ctx, p, ref.ID, k.s.Get)
	if err != nil {
		return lifecycle.View{}, err
	}
	if f.Saved() {
		return lifecycle.ViewOf[string, string]("saved", nil), nil
	}
	return lifecycle.ViewOf[string, string]("unsaved", nil), nil
}

const cardTime = "2006-01-02 15:04 UTC"

type answerRead func(ctx context.Context, by auth.Principal, id pgtype.UUID) (Answer, error)

func (s *Service) readable(ctx context.Context, p auth.Principal, rawID string, read answerRead) (Answer, error) {
	id, err := db.ParseUUID(rawID)
	if err != nil {
		return Answer{}, objects.ErrNotFound
	}
	f, err := read(ctx, p, id)
	if errors.Is(err, ErrNotFound) || errors.Is(err, folders.ErrNoAccess) || errors.Is(err, folders.ErrForbidden) {
		return Answer{}, objects.ErrNotFound
	}
	return f, err
}
