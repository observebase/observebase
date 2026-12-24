package app

import (
	"context"
	"errors"
	"log/slog"
	"net"
	"net/netip"
	"net/url"

	"github.com/observebase/observebase/internal/agent/tools"
	"github.com/observebase/observebase/internal/claims"
	"github.com/observebase/observebase/internal/config"
	"github.com/observebase/observebase/internal/drafts"
	"github.com/observebase/observebase/internal/harness"
	"github.com/observebase/observebase/internal/llm/catalogue"
	"github.com/observebase/observebase/internal/logattrs"
	"github.com/observebase/observebase/internal/modellists"
	"github.com/observebase/observebase/internal/modelproviders"
)

var errSidecarAddr = errors.New("the built-in agent needs OBSERVEBASE_HTTP_ADDR to listen on all addresses or on a loopback address")

func loopbackURL(addr string) (*url.URL, error) {
	host, port, err := net.SplitHostPort(addr)
	if err != nil {
		return nil, err
	}
	ip, parseErr := netip.ParseAddr(host)
	switch {
	case host == "" || (parseErr == nil && ip.IsUnspecified()):
		host = "127.0.0.1"
	case host == "localhost" || (parseErr == nil && ip.IsLoopback()):
	default:
		return nil, errSidecarAddr
	}
	return &url.URL{Scheme: "http", Host: net.JoinHostPort(host, port)}, nil
}

type sidecarSetup struct {
	path     string
	url      *url.URL
	drafts   *drafts.Queue
	lists    *modellists.Queue
	defaults func(context.Context, claims.ModelSettings) (claims.ModelSettings, bool, error)
}

func (s *sidecarSetup) resolveDraftModelWith(defaults func(context.Context, claims.ModelSettings) (claims.ModelSettings, bool, error)) {
	if s != nil {
		s.defaults = defaults
	}
}

func (s *sidecarSetup) draftSettings(ctx context.Context, base *claims.ModelSettings) (drafts.Model, error) {
	if s.defaults == nil {
		return drafts.Model{Settings: base}, nil
	}
	settings, priced, err := s.defaults(ctx, *base)
	var gone *claims.UnavailableError
	if errors.As(err, &gone) {
		return drafts.Model{}, tools.ErrDraftUnavailable
	}
	if err != nil {
		return drafts.Model{}, err
	}
	return drafts.Model{Settings: &settings, Unpriced: !priced}, nil
}

func prepareAgentRuntime(cfg config.Config, providerConfigured bool, modelCalls drafts.Metrics, logger *slog.Logger) (*sidecarSetup, error) {
	if !providerConfigured {
		return nil, nil
	}
	path, err := harness.FindBinary()
	if err != nil {
		return runtimeMissing(cfg, logger, described("agent_runtime_unavailable", err))
	}
	serverURL, err := loopbackURL(cfg.HTTPAddr)
	if err != nil {
		return runtimeMissing(cfg, logger, described("invalid_config", err))
	}
	model := modelSettingsOf(cfg.LLM, cfg.Agent.SessionRenewBytes)
	setup := &sidecarSetup{path: path, url: serverURL, lists: modellists.New(modellists.Config{Timeout: tools.ModelListDeadline})}
	setup.drafts = drafts.New(drafts.Config{
		Model: func(ctx context.Context) (drafts.Model, error) {
			return setup.draftSettings(ctx, model(false))
		},
		Timeout: tools.DraftDeadline, Metrics: modelCalls, Prices: cfg.LLM.Prices,
	})
	return setup, nil
}

func runtimeMissing(cfg config.Config, logger *slog.Logger, problem error) (*sidecarSetup, error) {
	if cfg.LLM.Provider != "" {
		return nil, problem
	}
	logger.Warn("the agent runtime cannot start, so agents stay off until it can", logattrs.Failure("agent_runtime_unavailable", problem)...)
	return nil, nil
}

func (s *sidecarSetup) internalURL() *url.URL {
	if s == nil {
		return nil
	}
	return s.url
}

func (s *sidecarSetup) draftQueue() tools.DraftQueue {
	if s == nil {
		return nil
	}
	return s.drafts
}

func (s *sidecarSetup) modelListQueue() tools.ModelListQueue {
	if s == nil {
		return nil
	}
	return s.lists
}

func (s *sidecarSetup) modelLister() modelproviders.Lister {
	if s == nil {
		return nil
	}
	return s.lists
}

func (s *sidecarSetup) draftModel() tools.DraftModel {
	if s == nil {
		return nil
	}
	return s.drafts
}

func (s *sidecarSetup) modelSettings(cfg config.Config) func(question bool) *claims.ModelSettings {
	if s == nil {
		return nil
	}
	return modelSettingsOf(cfg.LLM, cfg.Agent.SessionRenewBytes)
}

func (s *sidecarSetup) agentSettings(cfg config.Config) *claims.AgentSettings {
	if s == nil {
		return nil
	}
	return agentSettingsOf(cfg.Agent)
}

const (
	defaultInvestigationCalls = 30
	defaultChatCalls          = 12
	callsBeforeSave           = 6
	callsBeforeProposal       = 12
)

func investigationCallsByTask() map[string]int {
	return map[string]int{"measure": 16, "logs": 20, "traces": 20, "incident": 30, "inventory": 12, "explain": 12}
}

func agentSettingsOf(a config.Agent) *claims.AgentSettings {
	return &claims.AgentSettings{
		InvestigationCalls:    a.InvestigationCalls,
		InvestigationCallsMax: a.InvestigationCallsMax,
		DefaultCalls:          defaultInvestigationCalls,
		TaskCalls:             investigationCallsByTask(),
		ChatCalls:             defaultChatCalls,
		SaveCalls:             callsBeforeSave,
		SuggestCalls:          callsBeforeProposal,
		Loop:                  a.InvestigationLoop,
		Grounding:             a.FindingGrounding,
		BriefSweep:            a.InvestigationBrief,
		SessionRenewBytes:     a.SessionRenewBytes,
		CodeMode:              a.CodeMode,
	}
}

func (s *sidecarSetup) supervisor(cfg config.Config, service *claims.Service, logger *slog.Logger) *harness.Supervisor {
	if s == nil {
		return nil
	}
	return harness.NewSupervisor(harness.SupervisorConfig{
		Path: s.path, ServerURL: s.url.String(), Slots: cfg.Agent.Workers,
		LogLevel: cfg.LogLevel, Proxy: cfg.OutboundProxy, Logger: logger, OnExit: observebaseAgentExit(service, s.drafts, s.lists, logger),
	})
}

func modelSettingsOf(llm config.LLM, sessionRenewBytes int) func(question bool) *claims.ModelSettings {
	models := catalogue.New(catalogueOf(llm))
	settings := claims.ModelSettings{
		Provider:              llm.Provider,
		Model:                 llm.Model,
		APIKey:                llm.APIKey.Reveal(),
		Effort:                models.RunEffort(llm.Model, "", false),
		MaxTokens:             llm.MaxTokens,
		RequestTimeoutSeconds: int(llm.RequestTimeout.Seconds()),
		IdleTimeoutSeconds:    int(llm.IdleTimeout.Seconds()),
		ReplayDir:             llm.ReplayDir,
		LogProviderErrors:     llm.LogProviderErrors,
		SessionRenewBytes:     sessionRenewBytes,
	}
	if llm.BaseURL != nil {
		settings.BaseURL = llm.BaseURL.String()
	}
	return func(question bool) *claims.ModelSettings {
		kept := settings
		if question {
			kept.Effort = models.RunEffort(llm.Model, "", true)
		}
		return &kept
	}
}

func observebaseAgentExit(service *claims.Service, queue *drafts.Queue, lists *modellists.Queue, logger *slog.Logger) func(context.Context) {
	return func(ctx context.Context) {
		queue.Lost()
		lists.Lost()
		if err := service.ReleaseHeld(ctx, service.BuiltIn()); err != nil {
			logger.Error("release the runs the harness held", logattrs.Failure("harness_release_failed", err)...)
		}
	}
}
