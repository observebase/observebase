package claims

import (
	"context"
	"errors"
	"log/slog"
	"net/url"
	"strings"
	"sync/atomic"
	"time"
	"unicode/utf8"

	"github.com/jackc/pgx/v5"

	"github.com/observebase/observebase/internal/config"
	"github.com/observebase/observebase/internal/db"
	"github.com/observebase/observebase/internal/events"
	"github.com/observebase/observebase/internal/links"
	"github.com/observebase/observebase/internal/revisions"
	"github.com/observebase/observebase/internal/workspace"
)

const (
	maxWait              = 30 * time.Second
	pollEvery            = 5 * time.Second
	maxWaitersPerClaimer = 2
	maxWaiters           = 64
	retryAfter           = 5 * time.Second
	touchEvery           = 15 * time.Second
	maxClientRunes       = 200
	maxNoteRunes         = 500
)

var (
	ErrNotAWorker     = errors.New("this credential does not take runs")
	ErrNotYourRun     = errors.New("this run is not claimed by you at that attempt")
	ErrInvalidOutcome = errors.New("outcome must be succeeded or failed")
)

type Config struct {
	DB          *db.DB
	Runs        *revisions.Service
	Listen      events.Listener
	Served      *workspace.Served
	Links       links.Base
	InternalURL *url.URL
	InstanceID  string
	Model       func(question bool) *ModelSettings
	Providers   ModelProviders
	Agent       *AgentSettings
	Settings    Settings
	BuiltIn     func(ctx context.Context) bool
	Logger      *slog.Logger
}

type Settings interface {
	For(ctx context.Context) (config.WorkspaceSettings, error)
}

type Service struct {
	db            *db.DB
	runs          *revisions.Service
	listen        events.Listener
	served        *workspace.Served
	links         links.Base
	internalURL   *url.URL
	instanceID    string
	model         func(question bool) *ModelSettings
	providers     ModelProviders
	agent         *AgentSettings
	settings      Settings
	builtIn       func(ctx context.Context) bool
	logger        *slog.Logger
	steps         *revisions.Steps
	hubs          *workspace.Keyed[*hub]
	anyWorkspace  *hub
	nextWorkspace atomic.Uint32
	runPlaces     runPlaces
	waiting       atomic.Int64
	poll          time.Duration
}

func New(c Config) *Service {
	if c.DB == nil || c.Runs == nil || c.Listen == nil || c.Served == nil {
		panic("claims.New needs a database, the runs service, a listener, and the served workspaces")
	}
	s := &Service{
		db:          c.DB,
		runs:        c.Runs,
		listen:      c.Listen,
		served:      c.Served,
		links:       c.Links,
		internalURL: c.InternalURL,
		instanceID:  c.InstanceID,
		model:       c.Model,
		providers:   c.Providers,
		agent:       c.Agent,
		settings:    c.Settings,
		builtIn:     c.BuiltIn,
		logger:      c.Logger,
		steps:       revisions.NewSteps(c.DB, c.Logger),
		poll:        pollEvery,
	}
	s.hubs = workspace.NewKeyed(func() *hub { return newHub(&s.waiting) })
	s.anyWorkspace = newHub(&s.waiting)
	return s
}

func (s *Service) workspaceSettings(ctx context.Context) (config.WorkspaceSettings, error) {
	if s.settings == nil {
		return config.DefaultWorkspaceSettings(), nil
	}
	return s.settings.For(ctx)
}

func tokenExpiry(runTimeout time.Duration) time.Time {
	if runTimeout > 0 {
		return time.Now().Add(runTimeout)
	}
	return time.Now().Add(revisions.LeaseTTL)
}

type Claimer struct {
	Kind   revisions.AssigneeKind
	ID     string
	User   string
	Client string
}

func (c Claimer) claimant() revisions.Claimant {
	return revisions.Claimant{Kind: c.Kind, ID: c.ID, User: c.User}
}

type claimerKey struct{}

func WithClaimer(ctx context.Context, c Claimer) context.Context {
	return context.WithValue(ctx, claimerKey{}, c)
}

func ClaimerFrom(ctx context.Context) (Claimer, bool) {
	c, ok := ctx.Value(claimerKey{}).(Claimer)
	return c, ok
}

func (s *Service) eligible(ctx context.Context, c Claimer) error {
	switch c.Kind {
	case revisions.AssignBuiltin:
		if c.ID == "" || c.ID != s.instanceID {
			return ErrNotAWorker
		}
		return nil
	case revisions.AssignMCP:
		return nil
	case revisions.AssignServiceAccount:
		id, err := db.ParseUUID(c.ID)
		if err != nil {
			return ErrNotAWorker
		}
		account, err := s.db.Queries().GetServiceAccount(ctx, id)
		if errors.Is(err, pgx.ErrNoRows) || (err == nil && !account.TakesRuns) {
			return ErrNotAWorker
		}
		return err
	case revisions.AssignA2A:
		id, err := db.ParseUUID(c.ID)
		if err != nil {
			return ErrNotAWorker
		}
		takes, err := s.db.Queries().A2AAgentTakesRuns(ctx, id)
		if err == nil && !takes {
			return ErrNotAWorker
		}
		return err
	}
	return ErrNotAWorker
}

func CleanText(s string, maxRunes int) string {
	s = strings.TrimSpace(strings.ToValidUTF8(strings.ReplaceAll(s, "\x00", ""), ""))
	if utf8.RuneCountInString(s) > maxRunes {
		return string([]rune(s)[:maxRunes])
	}
	return s
}
