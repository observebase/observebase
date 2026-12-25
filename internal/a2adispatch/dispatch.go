package a2adispatch

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/url"
	"sync"
	"sync/atomic"
	"time"

	"github.com/jackc/pgx/v5/pgtype"

	"github.com/observebase/observebase/internal/a2a"
	"github.com/observebase/observebase/internal/agent/tools"
	"github.com/observebase/observebase/internal/claims"
	"github.com/observebase/observebase/internal/db"
	"github.com/observebase/observebase/internal/db/dbsqlc"
	"github.com/observebase/observebase/internal/egress"
	"github.com/observebase/observebase/internal/logattrs"
	"github.com/observebase/observebase/internal/ratelimit"
	"github.com/observebase/observebase/internal/revisions"
	"github.com/observebase/observebase/internal/studio"
	"github.com/observebase/observebase/internal/ttlcache"
	"github.com/observebase/observebase/internal/workspace"
)

const (
	Job        = "a2a_dispatch"
	Every      = 15 * time.Second
	PollEvery  = 15 * time.Second
	CheckEvery = time.Minute

	pollSlack        = 2 * time.Second
	sendFor          = 8 * time.Second
	probeEvery       = time.Minute
	workspacesAtOnce = 4
	agentsAtOnce     = 4
	runsAtOnce       = 4
	cleanupFor       = 5 * time.Second
	renewEvery       = 5 * time.Second
	leaderFor        = 2*Every + pollSlack
)

type Agents interface {
	A2AAuth(ctx context.Context, row dbsqlc.Agent) (a2a.Auth, error)
	SetReachable(ctx context.Context, id pgtype.UUID, reachable bool) error
}

type Finisher interface {
	Finish(ctx context.Context, req revisions.Request, in tools.RunFinish) (tools.RunFinished, error)
}

type Config struct {
	DB        *db.DB
	Claims    *claims.Service
	Runs      *revisions.Service
	Agents    Agents
	Finisher  Finisher
	Egress    *egress.Client
	PublicURL *url.URL
	Share     func(total int) int
	Logger    *slog.Logger
	Now       func() time.Time
}

type Dispatcher struct {
	db       *db.DB
	claims   *claims.Service
	runs     *revisions.Service
	agents   Agents
	finisher Finisher
	egress   *egress.Client
	logger   *slog.Logger
	now      func() time.Time
	sendFor  time.Duration
	pushTo   *url.URL

	known      *workspace.Keyed[*known]
	streams    *streams
	leaderFor  time.Duration
	holdEvery  time.Duration
	lastPass   atomic.Int64
	pushLimit  ratelimit.Gate
	pushMisses *ratelimit.Window
	seenMu     sync.Mutex
	seen       *ttlcache.Cache[string, struct{}]
	applying   sync.WaitGroup
	applies    runLocks

	renewEvery   time.Duration
	pushRenewals renewals
	applySlots   chan struct{}
	slotWait     time.Duration
}

type dialed struct {
	stamp time.Time
	agent a2a.Agent
	card  a2a.Card
}

type known struct {
	mu      sync.Mutex
	polled  map[pgtype.UUID]map[string]time.Time
	probed  map[pgtype.UUID]time.Time
	dialed  map[pgtype.UUID]dialed
	failing map[pgtype.UUID]bool
}

func newKnown() *known {
	return &known{polled: map[pgtype.UUID]map[string]time.Time{}, probed: map[pgtype.UUID]time.Time{}, dialed: map[pgtype.UUID]dialed{}, failing: map[pgtype.UUID]bool{}}
}

const (
	followPoll   = ""
	followStream = "stream"
	followPush   = "push"
)

type record struct {
	TaskID    string    `json:"task_id,omitempty"`
	ContextID string    `json:"context_id,omitempty"`
	Epoch     int32     `json:"claim_epoch"`
	SentAt    time.Time `json:"sent_at,omitzero"`
	Follow    string    `json:"follow,omitempty"`
	PushHash  []byte    `json:"push_hash,omitempty"`
	Answered  string    `json:"answered,omitempty"`
}

func (r record) unanswered() bool { return r.TaskID == "" && !r.SentAt.IsZero() }

func New(c Config) *Dispatcher {
	if c.DB == nil || c.Claims == nil || c.Runs == nil || c.Agents == nil || c.Finisher == nil || c.Egress == nil {
		panic("a2adispatch.New needs a database, the claims and runs services, the A2A agents, a finisher and the egress client")
	}
	if c.Logger == nil {
		c.Logger = slog.Default()
	}
	if c.Now == nil {
		c.Now = time.Now
	}
	d := &Dispatcher{
		db: c.DB, claims: c.Claims, runs: c.Runs, agents: c.Agents, finisher: c.Finisher, egress: c.Egress, logger: c.Logger, now: c.Now, sendFor: sendFor, pushTo: c.PublicURL,
		known: workspace.NewKeyed(newKnown), streams: newStreams(), leaderFor: leaderFor, holdEvery: CheckEvery,
		pushLimit:  ratelimit.Gate{PerClient: ratelimit.New(pushesPerClient, time.Minute, nil), Total: ratelimit.NewShared(pushesInTotal, time.Minute, c.Share)},
		pushMisses: ratelimit.NewShared(pushMissesPerClient, time.Minute, nil),
		seen:       ttlcache.New[string, struct{}]("a2a_pushes_seen", seenFor, seenBytes),
		renewEvery: renewEvery,
		applySlots: make(chan struct{}, appliesAtOnce),
		slotWait:   slotWait,
	}
	d.passed()
	return d
}

func (d *Dispatcher) Close() {
	d.streams.close()
	d.applying.Wait()
}

func (d *Dispatcher) passed() {
	d.lastPass.Store(time.Now().UnixNano())
}

func (d *Dispatcher) leaderGone() bool {
	return time.Since(time.Unix(0, d.lastPass.Load())) > d.leaderFor
}

func (d *Dispatcher) InEveryWorkspace(served workspace.Set) func(context.Context) error {
	var mu sync.Mutex
	var next int
	return func(ctx context.Context) error {
		all := served.All()
		d.streams.keepWorkspaces(all)
		if len(all) == 0 {
			return nil
		}
		mu.Lock()
		start := next % len(all)
		next = start + 1
		mu.Unlock()
		return atOnce(ctx, len(all), workspacesAtOnce, func(i int) error {
			return d.Pass(workspace.With(ctx, all[(start+i)%len(all)]))
		})
	}
}

func atOnce(ctx context.Context, n, limit int, fn func(int) error) error {
	errs := make([]error, n+1)
	next := make(chan int)
	var wg sync.WaitGroup
	for range min(n, limit) {
		wg.Go(func() {
			for i := range next {
				errs[i] = fn(i)
			}
		})
	}
handing:
	for i := range n {
		select {
		case next <- i:
		case <-ctx.Done():
			errs[n] = ctx.Err()
			break handing
		}
	}
	close(next)
	wg.Wait()
	return errors.Join(errs...)
}

func (d *Dispatcher) Pass(ctx context.Context) error {
	d.passed()
	listedAt := time.Now()
	agents, err := d.db.Queries().ListA2AAgents(ctx)
	if err != nil {
		return fmt.Errorf("list the A2A agents: %w", err)
	}
	d.streams.keepAgents(ctx, agents, listedAt)
	d.known.For(ctx).keep(agents)
	return atOnce(ctx, len(agents), agentsAtOnce, func(i int) error { return d.serve(ctx, agents[i]) })
}

func claimerOf(row dbsqlc.Agent) claims.Claimer {
	return claims.Claimer{Kind: revisions.AssignA2A, ID: row.ID.String()}
}

func (d *Dispatcher) serve(ctx context.Context, row dbsqlc.Agent) error {
	c := claimerOf(row)
	listedAt := time.Now()
	q := d.db.Queries()
	ids, err := q.ListHeldRuns(ctx, revisions.Claimant{Kind: c.Kind, ID: c.ID}.Key())
	held, err := revisions.LoadRunsOf(ctx, q, ids, err)
	if err != nil {
		return fmt.Errorf("list the runs A2A agent %s holds: %w", row.ID, err)
	}
	d.streams.keepHeld(ctx, row.ID, held, listedAt)
	k := d.known.For(ctx)
	k.keepPolled(row.ID, held)
	unreachable := studio.State(row.State) == studio.StateUnreachable
	if len(held) == 0 && unreachable {
		d.probe(ctx, row)
		return nil
	}
	agent, card, err := d.dial(ctx, row)
	if err != nil {
		if k.dialFailed(row.ID) {
			d.logger.WarnContext(ctx, "A2A agent cannot be called", logattrs.Failure("a2a_dial_failed", err, slog.String("custom_agent_id", row.ID.String()))...)
		}
		return nil
	}
	_ = atOnce(ctx, len(held), runsAtOnce, func(i int) error {
		d.follow(ctx, row, agent, held[i])
		return nil
	})
	if unreachable {
		d.probe(ctx, row)
		return nil
	}
	d.dispatch(ctx, row, agent, card)
	return nil
}

func (d *Dispatcher) dial(ctx context.Context, row dbsqlc.Agent) (a2a.Agent, a2a.Card, error) {
	k := d.known.For(ctx)
	if cached, ok := k.cachedDial(row); ok {
		return cached.agent, cached.card, nil
	}
	card, err := a2a.ParseCard(row.Card, row.AllowPrivate)
	if err != nil {
		return nil, a2a.Card{}, err
	}
	auth, err := d.agents.A2AAuth(ctx, row)
	if err != nil {
		return nil, a2a.Card{}, err
	}
	agent, err := a2a.Dial(ctx, d.egress, card, a2a.Options{Auth: auth, Reach: egress.ReachFor(row.AllowPrivate, row.PrivateGranted)})
	if err != nil {
		return nil, a2a.Card{}, err
	}
	k.storeDial(row, agent, card)
	return agent, card, nil
}

func (d *Dispatcher) followOf(card a2a.Card) string {
	switch {
	case card.Streaming:
		return followStream
	case card.PushNotifications && d.pushTo != nil:
		return followPush
	}
	return followPoll
}

func (d *Dispatcher) pollEvery(run revisions.Run, rec record) time.Duration {
	if rec.Follow == followPush || rec.Follow == followStream && d.streams.live(run) {
		return CheckEvery
	}
	return PollEvery
}

func (d *Dispatcher) probe(ctx context.Context, row dbsqlc.Agent) {
	if !d.known.For(ctx).probeDue(row.ID, d.now()) {
		return
	}
	if _, err := a2a.FetchCard(ctx, d.egress, row.CardUrl.String, egress.ReachFor(row.AllowPrivate, row.PrivateGranted)); err != nil {
		return
	}
	d.reachable(ctx, row, true)
}

func (d *Dispatcher) reachable(ctx context.Context, row dbsqlc.Agent, reachable bool) {
	state := studio.State(row.State)
	if reachable == (state != studio.StateUnreachable) {
		return
	}
	if err := d.agents.SetReachable(cleanup(ctx), row.ID, reachable); err != nil {
		d.logger.WarnContext(ctx, "record whether an A2A agent answers", logattrs.Failure("a2a_reachability_failed", err, slog.String("custom_agent_id", row.ID.String()))...)
	}
}

func runKey(run revisions.Run) string {
	return fmt.Sprintf("%s/%d", run.ID, run.ClaimEpoch)
}

func (k *known) keep(rows []dbsqlc.Agent) {
	listed := make(map[pgtype.UUID]bool, len(rows))
	for _, row := range rows {
		listed[row.ID] = true
	}
	k.mu.Lock()
	defer k.mu.Unlock()
	dropUnlisted(k.polled, listed)
	dropUnlisted(k.probed, listed)
	dropUnlisted(k.dialed, listed)
	dropUnlisted(k.failing, listed)
}

func dropUnlisted[V any](m map[pgtype.UUID]V, listed map[pgtype.UUID]bool) {
	for id := range m {
		if !listed[id] {
			delete(m, id)
		}
	}
}

func (k *known) keepPolled(agent pgtype.UUID, held []revisions.Run) {
	k.mu.Lock()
	defer k.mu.Unlock()
	before := k.polled[agent]
	kept := make(map[string]time.Time, len(held))
	for _, run := range held {
		if at, ok := before[runKey(run)]; ok {
			kept[runKey(run)] = at
		}
	}
	k.polled[agent] = kept
}

func (k *known) markPolled(agent pgtype.UUID, run revisions.Run, at time.Time) {
	k.mu.Lock()
	defer k.mu.Unlock()
	if k.polled[agent] == nil {
		k.polled[agent] = map[string]time.Time{}
	}
	k.polled[agent][runKey(run)] = at
}

func (k *known) due(agent pgtype.UUID, run revisions.Run, now time.Time, every time.Duration) bool {
	k.mu.Lock()
	defer k.mu.Unlock()
	if last, ok := k.polled[agent][runKey(run)]; ok && now.Sub(last) < every-pollSlack {
		return false
	}
	if k.polled[agent] == nil {
		k.polled[agent] = map[string]time.Time{}
	}
	k.polled[agent][runKey(run)] = now
	return true
}

func (k *known) probeDue(agent pgtype.UUID, now time.Time) bool {
	k.mu.Lock()
	defer k.mu.Unlock()
	if last, ok := k.probed[agent]; ok && now.Sub(last) < probeEvery {
		return false
	}
	k.probed[agent] = now
	return true
}

func (k *known) cachedDial(row dbsqlc.Agent) (dialed, bool) {
	k.mu.Lock()
	defer k.mu.Unlock()
	cached, ok := k.dialed[row.ID]
	if !ok || !cached.stamp.Equal(row.UpdatedAt.Time) {
		return dialed{}, false
	}
	return cached, true
}

func (k *known) storeDial(row dbsqlc.Agent, agent a2a.Agent, card a2a.Card) {
	k.mu.Lock()
	defer k.mu.Unlock()
	k.dialed[row.ID] = dialed{stamp: row.UpdatedAt.Time, agent: agent, card: card}
	delete(k.failing, row.ID)
}

func (k *known) dialFailed(agent pgtype.UUID) (first bool) {
	k.mu.Lock()
	defer k.mu.Unlock()
	first = !k.failing[agent]
	k.failing[agent] = true
	return first
}

func (d *Dispatcher) taskOf(ctx context.Context, run revisions.Run) (record, error) {
	raw, err := d.db.Queries().GetRunA2A(ctx, dbsqlc.GetRunA2AParams{ID: run.ID, ClaimEpoch: run.ClaimEpoch})
	if err != nil {
		return record{}, fmt.Errorf("read the A2A task of run %s: %w", run.ID, err)
	}
	var rec record
	if string(raw) != "null" {
		if err := json.Unmarshal(raw, &rec); err != nil {
			return record{}, fmt.Errorf("decode the A2A task of run %s: %w", run.ID, err)
		}
	}
	return rec, nil
}

func (d *Dispatcher) keepRecord(ctx context.Context, run revisions.Run, rec record) (bool, error) {
	rec.Epoch = run.ClaimEpoch
	raw, err := json.Marshal(rec)
	if err != nil {
		return false, err
	}
	stored, err := d.db.Queries().SetRunA2A(ctx, dbsqlc.SetRunA2AParams{A2a: raw, ID: run.ID, ClaimEpoch: run.ClaimEpoch})
	return stored == 1, err
}

func cleanup(ctx context.Context) context.Context {
	out, cancel := context.WithTimeout(context.WithoutCancel(ctx), cleanupFor)
	context.AfterFunc(out, cancel)
	return out
}

func (d *Dispatcher) timeToSend(ctx context.Context) bool {
	deadline, bounded := ctx.Deadline()
	return !bounded || time.Until(deadline) >= d.sendFor
}

func transportFailed(err error) bool {
	return errors.Is(err, a2a.ErrUnreachable)
}

func cut(err error) bool {
	return errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded)
}

func timedOut(ctx context.Context, err error) bool {
	return errors.Is(err, context.DeadlineExceeded) && ctx.Err() == nil
}

func (d *Dispatcher) CancelHeldTask(ctx context.Context, run revisions.Run) {
	ctx = cleanup(ctx)
	row, found, err := d.agentOf(ctx, run)
	if err != nil || !found {
		return
	}
	rec, err := d.taskOf(ctx, run)
	if err != nil || rec.TaskID == "" {
		return
	}
	agent, _, err := d.dial(ctx, row)
	if err != nil {
		d.logger.DebugContext(ctx, "dial an A2A agent to cancel the task of a canceled run", logattrs.Failure("a2a_dial_failed", err, slog.String("custom_agent_id", row.ID.String()))...)
		return
	}
	d.cancelTask(ctx, run, agent, rec.TaskID)
}

func (d *Dispatcher) CancelTasks(ctx context.Context, row dbsqlc.Agent, runs []revisions.Run) {
	d.streams.stopAgent(row.ID)
	ctx = cleanup(ctx)
	agent, _, err := d.dial(ctx, row)
	if err != nil {
		d.logger.DebugContext(ctx, "dial a deleted A2A agent to cancel its tasks", logattrs.Failure("a2a_dial_failed", err, slog.String("custom_agent_id", row.ID.String()))...)
		return
	}
	_ = atOnce(ctx, len(runs), runsAtOnce, func(i int) error {
		rec, err := d.taskOf(ctx, runs[i])
		if err != nil {
			return err
		}
		d.cancelTask(ctx, runs[i], agent, rec.TaskID)
		return nil
	})
}
