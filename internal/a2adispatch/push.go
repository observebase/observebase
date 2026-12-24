package a2adispatch

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/netip"
	"strconv"
	"sync"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/observebase/observebase/internal/a2a"
	"github.com/observebase/observebase/internal/audit"
	"github.com/observebase/observebase/internal/clientgone"
	"github.com/observebase/observebase/internal/db"
	"github.com/observebase/observebase/internal/db/dbsqlc"
	"github.com/observebase/observebase/internal/logattrs"
	"github.com/observebase/observebase/internal/ratelimit"
	"github.com/observebase/observebase/internal/revisions"
	"github.com/observebase/observebase/internal/workspace"
)

const (
	PushRoute = "/a2a/push/:workspace_id/:run_id"

	pushPattern         = "POST /a2a/push/{workspace_id}/{run_id}"
	pushBytes           = 1 << 20
	pushesPerClient     = 600
	pushesInTotal       = 6000
	pushMissesPerClient = 30
	applyFor            = 30 * time.Second
	appliesAtOnce       = 16
	slotWait            = 2 * time.Second
	maxRenewals         = 1024
	seenFor             = 10 * time.Minute
	seenBytes           = 1 << 20
)

type target struct {
	in  workspace.Workspace
	run revisions.Run
	rec record
}

func (d *Dispatcher) Pushes(base context.Context, served workspace.Set) http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc(pushPattern, func(w http.ResponseWriter, r *http.Request) { d.push(base, served, w, r) })
	return mux
}

func (d *Dispatcher) push(base context.Context, served workspace.Set, w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	client := clientAddress(r)
	refused := d.pushMisses
	if !refused.Spent(ctx, client) {
		refused = d.pushLimit.Allow(ctx, client)
	}
	if refused != nil {
		w.Header().Set("Retry-After", strconv.Itoa(refused.RetryAfterSeconds(ctx)))
		writeError(w, http.StatusTooManyRequests, "rate_limited", "too many push deliveries")
		return
	}
	got, found, err := d.targetOf(ctx, served, r.PathValue("workspace_id"), r.PathValue("run_id"))
	if err != nil {
		d.failed(w, r, err)
		return
	}
	genuine := found && a2a.VerifyPush(r.Header.Get("Authorization"), got.rec.PushHash)
	if !genuine || got.rec.Epoch != got.run.ClaimEpoch {
		if !genuine {
			d.pushMisses.Allow(ctx, client)
		}
		w.Header().Set("WWW-Authenticate", "Bearer")
		writeError(w, http.StatusUnauthorized, "unauthorized", "the push is not for a run this server follows")
		return
	}
	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, pushBytes))
	var tooLarge *http.MaxBytesError
	switch {
	case errors.As(err, &tooLarge):
		writeError(w, http.StatusRequestEntityTooLarge, "too_large", "the push is larger than 1 MiB")
		return
	case err != nil:
		writeError(w, http.StatusBadRequest, "invalid_request", "the push could not be read")
		return
	}
	delivery, err := a2a.ReadPush(body)
	if err != nil {
		writeError(w, http.StatusBadRequest, "invalid_request", "the push is not an A2A task update")
		return
	}
	if d.moves(got, delivery) && d.takeSlot(ctx) {
		if !d.fresh(got, delivery) {
			d.freeSlot()
			w.WriteHeader(http.StatusNoContent)
			return
		}
		applyCtx, cancel := context.WithTimeout(workspace.With(context.WithoutCancel(base), got.in), applyFor)
		d.applying.Go(func() {
			defer d.freeSlot()
			defer cancel()
			if err := d.apply(applyCtx, got, delivery); err != nil {
				d.logger.WarnContext(applyCtx, "apply an A2A push", logattrs.Failure("a2a_push_failed", err, slog.String("agent_request_id", got.run.ID.String()))...)
			}
		})
	}
	w.WriteHeader(http.StatusNoContent)
}

func (d *Dispatcher) takeSlot(ctx context.Context) bool {
	wait, cancel := context.WithTimeout(ctx, d.slotWait)
	defer cancel()
	select {
	case d.applySlots <- struct{}{}:
		return true
	case <-wait.Done():
		return false
	}
}

func (d *Dispatcher) freeSlot() {
	<-d.applySlots
}

func (d *Dispatcher) targetOf(ctx context.Context, served workspace.Set, workspaceID, runID string) (target, bool, error) {
	w, ok := servedOf(served, workspaceID)
	id, err := db.ParseUUID(runID)
	if !ok || err != nil {
		return target{}, false, nil
	}
	in := workspace.With(ctx, w)
	run, err := d.runs.GetByID(in, id)
	switch {
	case errors.Is(err, revisions.ErrRequestNotFound):
		return target{}, false, nil
	case err != nil:
		return target{}, false, err
	case revisions.AssigneeKind(run.AssignedKind) != revisions.AssignA2A:
		return target{}, false, nil
	}
	rec, err := d.taskOf(in, run)
	switch {
	case errors.Is(err, pgx.ErrNoRows):
		return target{}, false, nil
	case err != nil:
		return target{}, false, err
	}
	return target{in: w, run: run, rec: rec}, true, nil
}

func servedOf(served workspace.Set, id string) (workspace.Workspace, bool) {
	parsed, err := uuid.Parse(id)
	if err != nil {
		return workspace.Workspace{}, false
	}
	for _, w := range served.All() {
		if w.ID == parsed {
			return w, true
		}
	}
	return workspace.Workspace{}, false
}

func (d *Dispatcher) moves(got target, delivery a2a.Delivery) bool {
	ev := delivery.Event
	return held(got.run) && a2a.Outcome(ev.State) != a2a.MoveNone && (got.rec.TaskID == "" || ev.TaskID == got.rec.TaskID)
}

func (d *Dispatcher) fresh(got target, delivery a2a.Delivery) bool {
	key := runKey(got.run) + "\x00" + delivery.Key
	d.seenMu.Lock()
	_, _, seen := d.seen.Get(key)
	if !seen {
		d.seen.Put(key, struct{}{}, int64(len(key)))
	}
	d.seenMu.Unlock()
	if seen {
		return false
	}
	return a2a.Outcome(delivery.Event.State) != a2a.MoveWorking || d.pushRenewals.due(runKey(got.run), time.Now(), d.renewEvery)
}

func (d *Dispatcher) apply(ctx context.Context, got target, delivery a2a.Delivery) error {
	unlock, err := d.applies.lock(ctx, got.run.ID)
	if err != nil {
		return err
	}
	defer unlock()
	run, err := d.runs.GetByID(ctx, got.run.ID)
	if err != nil || !held(run) || run.ClaimEpoch != got.run.ClaimEpoch {
		return err
	}
	got.run = run
	row, found, err := d.agentOf(ctx, got.run)
	if err != nil || !found {
		return err
	}
	agent, _, err := d.dial(ctx, row)
	if err != nil {
		return err
	}
	task := taskOfEvent(delivery.Event)
	task.ID = cmp.Or(got.rec.TaskID, delivery.Event.TaskID)
	d.settle(ctx, row, agent, got.run, task)
	return nil
}

func (d *Dispatcher) agentOf(ctx context.Context, run revisions.Run) (dbsqlc.Agent, bool, error) {
	rows, err := d.db.Queries().ListA2AAgents(ctx)
	if err != nil {
		return dbsqlc.Agent{}, false, err
	}
	for _, row := range rows {
		if row.ID == run.AssignedID {
			return row, true, nil
		}
	}
	return dbsqlc.Agent{}, false, nil
}

func (d *Dispatcher) failed(w http.ResponseWriter, r *http.Request, err error) {
	if clientgone.Is(r.Context(), err) {
		clientgone.WriteHeader(w, r, d.logger, "apply an A2A push")
		return
	}
	d.logger.WarnContext(r.Context(), "apply an A2A push", logattrs.Failure("a2a_push_failed", err)...)
	writeError(w, http.StatusInternalServerError, "internal", "the push could not be applied")
}

func clientAddress(r *http.Request) string {
	if sc, ok := audit.ScopeOf(r.Context()); ok && sc.IP.IsValid() {
		return ratelimit.ClientKey(sc.IP)
	}
	addr, err := netip.ParseAddrPort(r.RemoteAddr)
	if err != nil {
		return ratelimit.ClientKey(netip.Addr{})
	}
	return ratelimit.ClientKey(addr.Addr())
}

func writeError(w http.ResponseWriter, status int, code, message string) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(map[string]string{"error": message, "code": code})
}

func held(run revisions.Run) bool {
	state := revisions.State(run.State)
	return state == revisions.StateRunning || state == revisions.StateCanceling
}

type runLocks struct {
	mu    sync.Mutex
	locks map[pgtype.UUID]*runLock
}

type runLock struct {
	held    chan struct{}
	waiting int
}

func (l *runLocks) lock(ctx context.Context, id pgtype.UUID) (unlock func(), err error) {
	l.mu.Lock()
	if l.locks == nil {
		l.locks = map[pgtype.UUID]*runLock{}
	}
	got := l.locks[id]
	if got == nil {
		got = &runLock{held: make(chan struct{}, 1)}
		l.locks[id] = got
	}
	got.waiting++
	l.mu.Unlock()
	leave := func() {
		l.mu.Lock()
		if got.waiting--; got.waiting == 0 {
			delete(l.locks, id)
		}
		l.mu.Unlock()
	}
	select {
	case got.held <- struct{}{}:
		return func() {
			<-got.held
			leave()
		}, nil
	case <-ctx.Done():
		leave()
		return nil, ctx.Err()
	}
}

type renewals struct {
	mu sync.Mutex
	at map[string]time.Time
}

func (r *renewals) due(key string, now time.Time, every time.Duration) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	if last, ok := r.at[key]; ok && now.Sub(last) < every {
		return false
	}
	if r.at == nil {
		r.at = map[string]time.Time{}
	}
	if len(r.at) >= maxRenewals {
		for k, last := range r.at {
			if now.Sub(last) >= every {
				delete(r.at, k)
			}
		}
	}
	r.at[key] = now
	return true
}
