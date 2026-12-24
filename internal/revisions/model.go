package revisions

import (
	"context"
	"errors"

	"github.com/jackc/pgx/v5/pgtype"

	"github.com/observebase/observebase/internal/llm/catalogue"
	"github.com/observebase/observebase/internal/logattrs"
)

const (
	CodeModelNotAllowed  = catalogue.CodeModelNotAllowed
	CodeEffortNotAllowed = catalogue.CodeEffortNotAllowed
	CodeModelUnpriced    = catalogue.CodeModelUnpriced
)

var (
	ErrModelNotAllowed  = catalogue.ErrModelNotAllowed
	ErrEffortNotAllowed = catalogue.ErrEffortNotAllowed
	ErrModelUnpriced    = catalogue.ErrModelUnpriced
)

type choiceKey struct{}

type chosen struct {
	choice catalogue.Choice
	models *catalogue.Catalogue
}

func WithCatalogue(c catalogue.Source) Option {
	return func(s *Service) { s.catalogue = c }
}

func (s *Service) CatalogueFor(ctx context.Context) (catalogue.Catalogue, error) {
	if picked, ok := ctx.Value(choiceKey{}).(chosen); ok && picked.models != nil {
		return *picked.models, nil
	}
	return s.catalogue.For(ctx)
}

func ChoiceCode(err error) (string, bool) {
	switch {
	case errors.Is(err, ErrModelNotAllowed):
		return CodeModelNotAllowed, true
	case errors.Is(err, ErrEffortNotAllowed):
		return CodeEffortNotAllowed, true
	case errors.Is(err, ErrModelUnpriced):
		return CodeModelUnpriced, true
	}
	return "", false
}

func (s *Service) ResolveChoice(ctx context.Context, model, effort *string) (catalogue.Choice, error) {
	if (model == nil && effort == nil) || !s.BuiltIn(ctx) {
		return catalogue.Choice{}, nil
	}
	models, err := s.catalogue.For(ctx)
	if err != nil {
		return catalogue.Choice{}, err
	}
	return models.Resolve(model, effort)
}

func (s *Service) WithRequestedChoice(ctx context.Context, model, effort *string) (context.Context, error) {
	if !s.BuiltIn(ctx) {
		return withChoice(ctx, catalogue.Choice{}, nil), nil
	}
	models, err := s.catalogue.For(ctx)
	if err != nil {
		return ctx, err
	}
	if model == nil && effort == nil {
		return withChoice(ctx, catalogue.Choice{}, &models), nil
	}
	choice, err := models.Resolve(model, effort)
	if err != nil {
		return ctx, err
	}
	return withChoice(ctx, choice, &models), nil
}

func withChoice(ctx context.Context, choice catalogue.Choice, models *catalogue.Catalogue) context.Context {
	return context.WithValue(ctx, choiceKey{}, chosen{choice: choice, models: models})
}

func choiceOf(ctx context.Context) catalogue.Choice {
	picked, _ := ctx.Value(choiceKey{}).(chosen)
	return picked.choice
}

func (s *Service) runColumns(ctx context.Context, assignee Assignee) (model, effort pgtype.Text, err error) {
	if agent, _ := AgentScopeOf(ctx); !assignee.builtin() || agent.A2A || !s.BuiltIn(ctx) {
		return pgtype.Text{}, pgtype.Text{}, nil
	}
	models, err := s.CatalogueFor(ctx)
	if err != nil {
		return pgtype.Text{}, pgtype.Text{}, err
	}
	picked := models.RunModel(choiceOf(ctx).Model)
	if err := models.CheckPriced(picked); err != nil {
		return pgtype.Text{}, pgtype.Text{}, err
	}
	chosenEffort := choiceOf(ctx).Effort
	return pgtype.Text{String: picked, Valid: picked != ""}, pgtype.Text{String: chosenEffort, Valid: chosenEffort != ""}, nil
}

func (s *Service) effortOf(ctx context.Context, row Run, usage *Usage) string {
	if usage != nil && usage.Effort != "" {
		return usage.Effort
	}
	if row.Effort.Valid || !row.Model.Valid || !s.BuiltIn(ctx) {
		return row.Effort.String
	}
	models, err := s.CatalogueFor(ctx)
	if err != nil {
		s.logger.WarnContext(ctx, "read the model catalogue to show a run's effort", logattrs.Failure("run_effort_catalogue_failed", err, logAttrs(row)...)...)
		return ""
	}
	return models.RunEffort(models.RunModel(row.Model.String), "", RequestOf(row).Investigates())
}
