package app

import (
	"cmp"
	"context"
	"fmt"
	"log/slog"
	"net/url"

	"github.com/observebase/observebase/internal/config"
	"github.com/observebase/observebase/internal/llm/catalogue"
	"github.com/observebase/observebase/internal/llm/listing"
	"github.com/observebase/observebase/internal/logattrs"
	"github.com/observebase/observebase/internal/revisions"
)

func configuredModel(llm config.LLM) (provider, model string, ok bool) {
	if llm.Provider == "" {
		return "", "", false
	}
	return llm.Provider, cmp.Or(llm.Model, llm.Provider), true
}

func checkModel(cfg config.Config, logger *slog.Logger) (bool, error) {
	provider, model, ok := configuredModel(cfg.LLM)
	if !ok {
		logger.Info("no llm provider in the environment; agents use the providers connected in Settings")
		return true, nil
	}
	logger.Info("llm provider configured", slog.String("provider", provider), slog.String("model", model))
	for _, name := range append([]string{model}, cfg.LLM.Models...) {
		if err := requirePricedModel(cfg, name); err != nil {
			return false, described("invalid_config", err)
		}
	}
	return true, nil
}

func requirePricedModel(cfg config.Config, model string) error {
	setting := ""
	switch {
	case cfg.Workspace.AgentRunMaxCostUSD > 0:
		setting = "OBSERVEBASE_AGENT_RUN_MAX_COST_USD"
	case cfg.Workspace.AgentDailyMaxCostUSD > 0:
		setting = "OBSERVEBASE_AGENT_DAILY_MAX_COST_USD"
	}
	if model == "" || setting == "" {
		return nil
	}
	if price, ok := cfg.LLM.Prices.Lookup(model); !ok || !price.Complete() {
		return fmt.Errorf("%s is set but model %q has no price for every token class; add it to OBSERVEBASE_LLM_PRICES_FILE", setting, model)
	}
	return nil
}

func warnOptInLogging(logger *slog.Logger, cfg config.Config) {
	if cfg.LLM.LogProviderErrors {
		logger.Warn("provider error messages are logged; a provider can echo prompt text in them")
	}
}

func withBuiltInAgent(models catalogue.Source, opts []revisions.Option, capability func(context.Context) bool) []revisions.Option {
	return append(opts, revisions.WithBuiltInAgentWhen(capability), revisions.WithCatalogue(models))
}

func offersAModel(models catalogue.Source, logger *slog.Logger) func(context.Context) bool {
	return func(ctx context.Context) bool {
		offered, err := models.For(ctx)
		if err != nil {
			logger.WarnContext(ctx, "the model catalogue could not be read", logattrs.Failure("internal", err)...)
			return false
		}
		return !offered.Empty()
	}
}

func defaultModelOf(models catalogue.Source) func(context.Context) (provider, model string) {
	return func(ctx context.Context) (string, string) {
		offered, err := models.For(ctx)
		if err != nil {
			return "", ""
		}
		chosen, ok := offered.Default()
		if !ok {
			return "", ""
		}
		return chosen.ProviderName(), chosen.Model
	}
}

func environmentList(llm config.LLM) listing.Request {
	if llm.Provider != config.LLMProviderAnthropic && llm.Provider != config.LLMProviderOpenAI {
		return listing.Request{}
	}
	req := listing.Request{Provider: llm.Provider, APIKey: llm.APIKey.Reveal()}
	if llm.BaseURL != nil {
		req.BaseURL = llm.BaseURL.String()
	}
	return req
}

func catalogueOf(llm config.LLM) catalogue.Input {
	defaultEffort := llm.Effort
	if llm.Provider == config.LLMProviderAnthropic {
		defaultEffort = cmp.Or(llm.Effort, "medium")
	}
	_, model, _ := configuredModel(llm)
	models := llm.Models
	if len(models) == 0 {
		models = []string{model}
	}
	return catalogue.Input{
		Provider:       llm.Provider,
		Models:         models,
		Efforts:        config.LLMEfforts(llm.Provider),
		Effort:         defaultEffort,
		QuestionEffort: llm.QuestionEffort,
		Prices:         llm.Prices,
	}
}

func chosenModel(resolve func(context.Context, *string, *string) (catalogue.Choice, error)) func(context.Context, *string, *string) (string, error) {
	return func(ctx context.Context, model, effort *string) (string, error) {
		choice, err := resolve(ctx, model, effort)
		return choice.Model, err
	}
}

func pricedBy(models catalogue.Source) func(context.Context, *string) (bool, error) {
	return func(ctx context.Context, model *string) (bool, error) {
		available, err := models.For(ctx)
		return available.Priced(model), err
	}
}

func hostOf(u *url.URL) string {
	if u == nil {
		return ""
	}
	return u.Hostname()
}
