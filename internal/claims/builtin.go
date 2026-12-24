package claims

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"net/url"

	"github.com/jackc/pgx/v5/pgtype"

	"github.com/observebase/observebase/internal/config"
	"github.com/observebase/observebase/internal/revisions"
	"github.com/observebase/observebase/internal/workspace"
)

type ModelSettings struct {
	Provider              string   `json:"provider"`
	Model                 string   `json:"model"`
	APIKey                string   `json:"api_key"`
	BaseURL               string   `json:"base_url"`
	PrivateNetworks       []string `json:"private_networks"`
	Effort                string   `json:"effort"`
	MaxTokens             int      `json:"max_tokens"`
	RequestTimeoutSeconds int      `json:"request_timeout_seconds"`
	IdleTimeoutSeconds    int      `json:"idle_timeout_seconds"`
	ReplayDir             string   `json:"replay_dir"`
	LogProviderErrors     bool     `json:"log_provider_errors"`
	SessionRenewBytes     int      `json:"session_renew_bytes"`
}

type AgentSettings struct {
	InvestigationCalls    int            `json:"investigation_calls"`
	InvestigationCallsMax int            `json:"investigation_calls_max"`
	DefaultCalls          int            `json:"default_calls"`
	TaskCalls             map[string]int `json:"task_calls"`
	ChatCalls             int            `json:"chat_calls"`
	SaveCalls             int            `json:"save_calls"`
	SuggestCalls          int            `json:"suggest_calls"`
	Loop                  bool           `json:"loop"`
	Grounding             string         `json:"grounding"`
	BriefSweep            bool           `json:"brief_sweep"`
	SessionRenewBytes     int            `json:"session_renew_bytes"`
	MaxModelCalls         int            `json:"max_model_calls"`
	CodeMode              bool           `json:"code_mode"`
}

func (s *Service) agentFor(c Claimer, workspace config.WorkspaceSettings) *AgentSettings {
	if c.Kind != revisions.AssignBuiltin || s.agent == nil {
		return nil
	}
	kept := *s.agent
	kept.TaskCalls = maps.Clone(s.agent.TaskCalls)
	kept.MaxModelCalls = workspace.AgentRunMaxModelCalls
	return &kept
}

func (s *Service) BuiltIn() Claimer {
	return Claimer{Kind: revisions.AssignBuiltin, ID: s.instanceID}
}

type ModelProviders interface {
	ProviderSettings(ctx context.Context, base ModelSettings, model string) (ModelSettings, bool, error)
}

type UnavailableError struct {
	Reason string
}

func (e *UnavailableError) Error() string { return e.Reason }

func (s *Service) modelFor(ctx context.Context, c Claimer, req revisions.Request) (*ModelSettings, error) {
	if c.Kind != revisions.AssignBuiltin || s.model == nil {
		return nil, nil
	}
	settings := s.model(req.Investigates())
	if settings == nil {
		return nil, nil
	}
	named := false
	if s.providers != nil {
		var err error
		if *settings, named, err = s.providers.ProviderSettings(ctx, *settings, req.Model); err != nil {
			return nil, err
		}
	}
	if !named && req.Model != "" {
		settings.Model = req.Model
	}
	settings.Effort = req.Effort
	return settings, nil
}

func (s *Service) sessionBase(ctx context.Context, c Claimer) *url.URL {
	if c.Kind == revisions.AssignBuiltin && s.internalURL != nil {
		return s.links.Under(ctx, s.internalURL)
	}
	return s.links.For(ctx)
}

func (s *Service) claimsIn(ctx context.Context, c Claimer) []context.Context {
	if c.Kind != revisions.AssignBuiltin {
		return []context.Context{ctx}
	}
	served := s.served.All()
	start := int(s.nextWorkspace.Add(1))
	out := make([]context.Context, 0, len(served))
	for i := range served {
		in := workspace.With(ctx, served[(start+i)%len(served)])
		if s.builtIn == nil || s.builtIn(in) {
			out = append(out, in)
		}
	}
	return out
}

func (s *Service) placesOf(ctx context.Context, c Claimer, run pgtype.UUID) []context.Context {
	if c.Kind != revisions.AssignBuiltin {
		return []context.Context{ctx}
	}
	served := s.served.All()
	out := make([]context.Context, 0, len(served))
	held, known := s.runPlaces.of(run)
	if known && s.served.Serves(held) {
		out = append(out, workspace.With(ctx, held))
	}
	for _, w := range served {
		if !known || w != held {
			out = append(out, workspace.With(ctx, w))
		}
	}
	return out
}

func (s *Service) hubFor(ctx context.Context, c Claimer) *hub {
	if c.Kind == revisions.AssignBuiltin {
		return s.anyWorkspace
	}
	return s.hubs.For(ctx)
}

func (s *Service) ReleaseHeld(ctx context.Context, c Claimer) error {
	var errs []error
	for _, w := range s.served.All() {
		if err := s.releaseHeldIn(workspace.With(ctx, w), c); err != nil {
			errs = append(errs, err)
		}
	}
	return errors.Join(errs...)
}

func (s *Service) releaseHeldIn(ctx context.Context, c Claimer) error {
	q := s.db.Queries()
	ids, err := q.ListHeldRuns(ctx, c.claimant().Key())
	held, err := revisions.LoadRunsOf(ctx, q, ids, err)
	if err != nil {
		return fmt.Errorf("list the runs a claimer holds: %w", err)
	}
	for _, row := range held {
		_ = s.runs.Release(ctx, row)
	}
	return nil
}
