package revisions

import (
	"context"
	"log/slog"
	"math"
	"time"

	"github.com/observebase/observebase/internal/audit"
	"github.com/observebase/observebase/internal/db"
	"github.com/observebase/observebase/internal/folders"
	"github.com/observebase/observebase/internal/llm/catalogue"
	"github.com/observebase/observebase/internal/objects"
	"github.com/observebase/observebase/internal/workspace"
)

type Service struct {
	db            *db.DB
	builtIn       func(context.Context) bool
	metrics       Metrics
	logger        *slog.Logger
	panels        PanelChecker
	mentionables  Mentionables
	objects       *objects.Registry
	specs         SpecReader
	builds        Builds
	conversations Conversations
	threadReads   ThreadReader
	sharedChats   SharedChatReader

	observations RunObservations
	principals   Principals
	access       *folders.Access
	leaseTTL     time.Duration
	reads        *audit.Repeats
	claimSweep   *workspace.Keyed[*sweepGate]
	sweepEvery   time.Duration
	threadPlaces int

	datasourceReadable DatasourceReadable
	datasourceType     DatasourceTyper
	sourceTypes        SourceTypes
	customAgents       CustomAgents
	a2aRunners         A2ARunners
	responders         Responders
	heldTasks          HeldTasks
	settings           Settings
	catalogue          catalogue.Source
	queuedKick         chan queuedStart
}

func NewService(database *db.DB, logger *slog.Logger, opts ...Option) *Service {
	s := &Service{db: database, logger: logger, catalogue: catalogue.Catalogue{}, leaseTTL: LeaseTTL, metrics: noMetrics{}, reads: audit.NewRepeats(), sweepEvery: ClaimSweepEvery, threadPlaces: math.MaxInt32, queuedKick: make(chan queuedStart, queuedTurnKickBuffer)}
	s.claimSweep = workspace.NewKeyed(func() *sweepGate { return &sweepGate{every: s.sweepEvery} })
	for _, opt := range opts {
		opt(s)
	}
	return s
}

func (s *Service) BuiltIn(ctx context.Context) bool {
	return s != nil && s.builtIn != nil && s.builtIn(ctx)
}
