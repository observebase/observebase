package modelproviders

import (
	"cmp"
	"context"
	"errors"
	"fmt"

	"github.com/jackc/pgx/v5"

	"github.com/observebase/observebase/internal/claims"
	"github.com/observebase/observebase/internal/config"
	"github.com/observebase/observebase/internal/db/dbsqlc"
	"github.com/observebase/observebase/internal/egress"
	"github.com/observebase/observebase/internal/llm/catalogue"
	"github.com/observebase/observebase/internal/sealed"
)

const defaultAnthropicEffort = "medium"

func (s *Service) For(ctx context.Context) (catalogue.Catalogue, error) {
	offered, err := s.offered(ctx)
	if err != nil || offered.Empty() {
		return offered, err
	}
	chosen, err := loadDefaultModel(ctx, s.db.Queries())
	if err != nil {
		return catalogue.Catalogue{}, err
	}
	return offered.WithDefault(chosen), nil
}

func (s *Service) offered(ctx context.Context) (catalogue.Catalogue, error) {
	rows, err := s.db.Queries().ListModelProviders(ctx)
	if err != nil {
		return catalogue.Catalogue{}, fmt.Errorf("list model providers: %w", err)
	}
	lists, err := s.lists(ctx)
	if err != nil {
		return catalogue.Catalogue{}, err
	}
	costLimited, err := s.costLimited(ctx)
	if err != nil {
		return catalogue.Catalogue{}, err
	}
	parts := make([]catalogue.Catalogue, 0, len(rows)+1)
	if s.env.Provider != "" {
		parts = append(parts, s.envCatalogue(lists[EnvironmentKey], costLimited))
	}
	for _, row := range rows {
		parts = append(parts, s.catalogueOf(row, lists[row.Uid], costLimited))
	}
	return catalogue.Merge(parts...), nil
}

func (s *Service) costLimited(ctx context.Context) (bool, error) {
	if s.limits == nil {
		return false, nil
	}
	settings, err := s.limits.For(ctx)
	if err != nil {
		return false, fmt.Errorf("read the workspace cost limits: %w", err)
	}
	return settings.AgentRunMaxCostUSD > 0 || settings.AgentDailyMaxCostUSD > 0, nil
}

func (s *Service) envCatalogue(list ModelList, costLimited bool) catalogue.Catalogue {
	in := s.env
	in.Fetched, in.Hidden, in.PricedOnly = list.Models, list.Hidden, costLimited
	return catalogue.New(in)
}

func (s *Service) catalogueOf(row dbsqlc.ModelProvider, list ModelList, costLimited bool) catalogue.Catalogue {
	effort, questionEffort := row.DefaultEffort.String, row.DefaultEffort.String
	if row.Kind == KindAnthropic {
		effort = cmp.Or(effort, defaultAnthropicEffort)
		questionEffort = cmp.Or(row.DefaultEffort.String, config.DefaultQuestionEffort)
	}
	prices := s.prices
	if row.Kind == KindOpenAICompatible {
		prices = prices.OperatorOnly()
	}
	return catalogue.New(catalogue.Input{
		Provider:       row.Uid,
		ProviderLabel:  row.Label,
		Record:         true,
		Models:         row.Models,
		Fetched:        list.Models,
		Hidden:         list.Hidden,
		PricedOnly:     costLimited,
		Efforts:        effortsOf(row.Kind),
		Effort:         effort,
		QuestionEffort: questionEffort,
		Prices:         prices,
	})
}

const noProviderMessage = "no model is connected; an Admin adds a provider in Settings, under Agents and models"

func unavailable(reason string) error { return &claims.UnavailableError{Reason: reason} }

func (s *Service) DefaultSettings(ctx context.Context, base claims.ModelSettings) (settings claims.ModelSettings, priced bool, err error) {
	models, err := s.For(ctx)
	if err != nil {
		return base, false, err
	}
	chosen, ok := models.Default()
	if !ok {
		return base, false, unavailable(noProviderMessage)
	}
	if err := models.CheckPriced(chosen.Stored()); err != nil {
		return base, false, err
	}
	if chosen.Environment {
		base.Model, base.Effort = chosen.Model, ""
		if chosen.DefaultEffort != nil {
			base.Effort = *chosen.DefaultEffort
		}
		return base, chosen.Priced, nil
	}
	settings, _, err = s.ProviderSettings(ctx, base, chosen.Stored())
	return settings, chosen.Priced, err
}

func (s *Service) RuntimeStarted() bool { return s.lister != nil }

func (s *Service) ProviderSettings(ctx context.Context, base claims.ModelSettings, stored string) (claims.ModelSettings, bool, error) {
	uid, model, named := parseStored(stored)
	if !named && base.Provider != "" {
		return base, false, nil
	}
	if !named {
		if stored != "" {
			return base, true, unavailable("the server no longer sets a model provider, so " + stored + " cannot be called")
		}
		models, err := s.For(ctx)
		if err != nil {
			return base, true, err
		}
		chosen, ok := models.Default()
		if !ok {
			return base, true, unavailable(noProviderMessage)
		}
		uid, model = chosen.Provider, chosen.Model
	}
	row, err := s.db.Queries().GetModelProviderByUID(ctx, uid)
	if errors.Is(err, pgx.ErrNoRows) {
		return base, true, unavailable("the model provider this run asked for no longer exists")
	}
	if err != nil {
		return base, true, fmt.Errorf("get model provider: %w", err)
	}
	settings := base
	settings.Model = model
	settings.Effort = row.DefaultEffort.String
	if base.Provider == config.LLMProviderReplay {
		return settings, true, nil
	}
	if err := s.checkDialable(ctx, row); err != nil {
		return base, true, err
	}
	settings.Provider = harnessProvider(row.Kind)
	settings.BaseURL = row.BaseUrl.String
	settings.PrivateNetworks = s.privateNetworks(row)
	settings.APIKey = ""
	if len(row.KeyCiphertext) > 0 {
		key, err := s.key.Open(ctx, sealed.PurposeModelProviderKey, row.ID, row.KeyCiphertext)
		switch {
		case errors.Is(err, sealed.ErrNoKey):
			return base, true, unavailable("OBSERVEBASE_SECRET_KEY is not set, so the key of model provider " + row.Label + " cannot be read")
		case errors.Is(err, sealed.ErrUnreadable):
			return base, true, unavailable("the key of model provider " + row.Label + " cannot be read with the current OBSERVEBASE_SECRET_KEY; enter it again")
		case err != nil:
			return base, true, err
		}
		settings.APIKey = string(key)
	}
	return settings, true, nil
}

func (s *Service) checkDialable(ctx context.Context, row dbsqlc.ModelProvider) error {
	var host *endpoint
	if row.BaseUrl.Valid {
		stored, problem := endpointOf(row.BaseUrl.String)
		if problem != nil {
			return unavailable("the address of model provider " + row.Label + " is refused: " + problem.Message)
		}
		host = &stored
	} else if !row.Provisioned {
		host = s.dialedByApp(row.Kind, nil)
	}
	if host == nil {
		return nil
	}
	list, err := s.domains.Allowed(ctx)
	if err != nil {
		return err
	}
	switch err := s.refusal(list, host, false); {
	case errors.Is(err, egress.ErrNotAllowed):
		return unavailable(host.host + " is not on the outbound allowlist, so model provider " + row.Label + " cannot be called")
	case errors.Is(err, ErrAddressRefused):
		return unavailable("the address of model provider " + row.Label + " cannot be called while the outbound allowlist is set by configuration")
	case err != nil:
		return err
	}
	return nil
}
