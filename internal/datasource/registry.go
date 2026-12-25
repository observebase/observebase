package datasource

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"maps"
	"regexp"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"golang.org/x/sync/singleflight"

	"github.com/observebase/observebase/internal/logattrs"
	"github.com/observebase/observebase/internal/workspace"
)

const (
	healthTTL       = 10 * time.Second
	recheckInterval = 2 * time.Second
	healthTimeout   = 5 * time.Second
	closeGrace      = 30 * time.Second

	SlowCheck = 2 * time.Second
)

var ErrServerOwned = errors.New("a datasource from the datasources file or built into the server already has this uid")

const UIDPattern = `^[A-Za-z0-9][A-Za-z0-9_-]{0,39}$`

var uidPattern = regexp.MustCompile(UIDPattern)

func ValidUID(uid string) bool { return uidPattern.MatchString(uid) }

const (
	SourceFile    = "file"
	SourceApp     = "app"
	SourceBuiltin = "builtin"
)

type Instance struct {
	UID         string
	Name        string
	GrafanaUIDs []string
	Datasource  Datasource
	Source      string
	Audience    Audience

	generation uint64
}

type Status struct {
	UID           string    `json:"uid"`
	Type          string    `json:"type"`
	Name          string    `json:"name"`
	Source        string    `json:"source"`
	Index         string    `json:"index,omitempty"`
	TimeField     string    `json:"time_field,omitempty"`
	QueryLanguage string    `json:"query_language,omitempty"`
	Spans         string    `json:"spans,omitempty"`
	TraceSearch   bool      `json:"trace_search,omitempty"`
	Healthy       bool      `json:"healthy"`
	Message       string    `json:"message,omitempty"`
	Detail        string    `json:"detail,omitempty"`
	CheckedAt     time.Time `json:"checked_at"`
	LatencyMs     *int64    `json:"latency_ms,omitempty"`
	Slow          bool      `json:"slow,omitempty"`

	HealthState HealthState `json:"health_state"`
	FailureKind FailureKind `json:"failure_kind,omitempty"`
}

func statusFor(in Instance) Status {
	s := Status{UID: in.UID, Type: in.Datasource.Type(), Name: in.Name, Source: in.Source, HealthState: HealthUnchecked}
	if indexed, ok := in.Datasource.(IndexSource); ok {
		s.Index, s.TimeField = indexed.Index()
		s.QueryLanguage = indexed.QueryLanguage()
	}
	spans, isSpanIndex := in.Datasource.(SpanIndexSource)
	if isSpanIndex {
		s.Spans = spans.SpanFormat()
	}
	_, reads := in.Datasource.(TraceSource)
	s.TraceSearch = reads && !isSpanIndex
	return s
}

type Registry struct {
	logger *slog.Logger
	now    func() time.Time

	generations atomic.Uint64

	ownedMu sync.RWMutex
	owned   map[string]Instance

	grants atomic.Pointer[Grants]
	spaces *workspace.Keyed[*space]
}

type space struct {
	reg   *Registry
	group singleflight.Group

	instancesMu sync.RWMutex
	instances   map[string]Instance
	generation  uint64
	retired     map[*retired]struct{}

	mu     sync.Mutex
	cached map[string]cacheEntry
}

type retired struct {
	datasource Datasource
	timer      *time.Timer
}

type cacheEntry struct {
	status   Status
	at       time.Time
	probeErr error
}

func NewRegistry(logger *slog.Logger, instances ...Instance) (*Registry, error) {
	if logger == nil {
		logger = slog.Default()
	}
	r := &Registry{
		logger: logger,
		now:    time.Now,
		owned:  make(map[string]Instance, len(instances)),
	}
	r.spaces = workspace.NewKeyed(func() *space {
		return &space{reg: r, instances: map[string]Instance{}, retired: map[*retired]struct{}{}, cached: map[string]cacheEntry{}}
	})
	for _, in := range instances {
		in, err := normalized(in)
		if err != nil {
			return nil, err
		}
		if _, dup := r.owned[in.UID]; dup {
			return nil, fmt.Errorf("duplicate datasource uid %q", in.UID)
		}
		in.generation = r.generations.Add(1)
		r.owned[in.UID] = in
	}
	return r, nil
}

func normalized(in Instance) (Instance, error) {
	switch {
	case in.UID == "":
		return Instance{}, errors.New("datasource uid is required")
	case !ValidUID(in.UID):
		return Instance{}, fmt.Errorf("datasource uid %q must match %s", in.UID, UIDPattern)
	case in.Datasource == nil:
		return Instance{}, fmt.Errorf("datasource %q has no implementation", in.UID)
	}
	if strings.TrimSpace(in.Name) == "" {
		in.Name = in.UID
	}
	if in.Source == "" {
		in.Source = SourceFile
	}
	switch in.Audience {
	case "":
		in.Audience = AudienceEveryone
	case AudienceEveryone, AudienceAdmins:
	default:
		return Instance{}, fmt.Errorf("datasource %q audience must be %s or %s", in.UID, AudienceEveryone, AudienceAdmins)
	}
	in.GrafanaUIDs = slices.Clone(in.GrafanaUIDs)
	return in, nil
}

func (r *Registry) ownedInstance(uid string) (Instance, bool) {
	r.ownedMu.RLock()
	defer r.ownedMu.RUnlock()
	in, ok := r.owned[uid]
	return in, ok
}

func (r *Registry) AddBuiltIn(in Instance) error {
	in.Audience = AudienceAdmins
	in.Source = SourceBuiltin
	in, err := normalized(in)
	if err != nil {
		return err
	}
	r.ownedMu.Lock()
	defer r.ownedMu.Unlock()
	_, taken := r.owned[in.UID]
	r.spaces.Each(func(sp *space) {
		sp.instancesMu.RLock()
		defer sp.instancesMu.RUnlock()
		if _, dup := sp.instances[in.UID]; dup {
			taken = true
		}
	})
	if taken {
		return fmt.Errorf("duplicate datasource uid %q", in.UID)
	}
	in.generation = r.generations.Add(1)
	r.owned[in.UID] = in
	return nil
}

func (r *Registry) AddWorkspaceFile(ctx context.Context, in Instance) error {
	in.Source = SourceFile
	in, err := normalized(in)
	if err != nil {
		return err
	}
	sp := r.spaces.For(ctx)
	r.ownedMu.RLock()
	defer r.ownedMu.RUnlock()
	if _, owned := r.owned[in.UID]; owned {
		return fmt.Errorf("duplicate datasource uid %q", in.UID)
	}
	sp.instancesMu.Lock()
	defer sp.instancesMu.Unlock()
	if _, dup := sp.instances[in.UID]; dup {
		return fmt.Errorf("duplicate datasource uid %q", in.UID)
	}
	in.generation = r.generations.Add(1)
	sp.generation = in.generation
	sp.instances[in.UID] = in
	return nil
}

func (r *Registry) Put(ctx context.Context, in Instance) error {
	in.Source = SourceApp
	in, err := normalized(in)
	if err != nil {
		return err
	}
	sp := r.spaces.For(ctx)
	r.ownedMu.RLock()
	if _, owned := r.owned[in.UID]; owned {
		r.ownedMu.RUnlock()
		return ErrServerOwned
	}
	sp.instancesMu.Lock()
	old, exists := sp.instances[in.UID]
	if exists && old.Source == SourceFile {
		sp.instancesMu.Unlock()
		r.ownedMu.RUnlock()
		return ErrServerOwned
	}
	in.generation = r.generations.Add(1)
	sp.generation = in.generation
	sp.instances[in.UID] = in
	sp.instancesMu.Unlock()
	r.ownedMu.RUnlock()
	sp.dropCached(in.UID)
	if exists {
		sp.retire(old.Datasource)
	}
	return nil
}

func (r *Registry) Generation(ctx context.Context) uint64 {
	sp := r.spaces.For(ctx)
	sp.instancesMu.RLock()
	latest := sp.generation
	sp.instancesMu.RUnlock()
	r.ownedMu.RLock()
	defer r.ownedMu.RUnlock()
	for _, in := range r.owned {
		latest = max(latest, in.generation)
	}
	return latest
}

func (sp *space) instance(uid string) (Instance, bool) {
	sp.instancesMu.RLock()
	in, ok := sp.instances[uid]
	sp.instancesMu.RUnlock()
	if ok {
		return in, true
	}
	return sp.reg.ownedInstance(uid)
}

func (sp *space) current(in Instance) bool {
	latest, ok := sp.instance(in.UID)
	return ok && latest.generation == in.generation
}

func (r *Registry) Remove(ctx context.Context, uid string) bool {
	sp := r.spaces.For(ctx)
	sp.instancesMu.Lock()
	old, exists := sp.instances[uid]
	if !exists || old.Source == SourceFile {
		sp.instancesMu.Unlock()
		return false
	}
	delete(sp.instances, uid)
	sp.instancesMu.Unlock()
	sp.dropCached(uid)
	sp.retire(old.Datasource)
	return true
}

func (sp *space) dropCached(uid string) {
	sp.mu.Lock()
	defer sp.mu.Unlock()
	delete(sp.cached, uid)
}

func (sp *space) retire(ds Datasource) {
	entry := &retired{datasource: ds}
	sp.instancesMu.Lock()
	entry.timer = time.AfterFunc(closeGrace, func() {
		sp.instancesMu.Lock()
		delete(sp.retired, entry)
		sp.instancesMu.Unlock()
		_ = ds.Close()
	})
	sp.retired[entry] = struct{}{}
	sp.instancesMu.Unlock()
}

func (r *Registry) For(ctx context.Context, uid string) (Instance, error) {
	in, err := r.Describe(ctx, uid)
	if err != nil {
		return Instance{}, err
	}
	NoteRead(ctx, in.Audience)
	return in, nil
}

func (r *Registry) Describe(ctx context.Context, uid string) (Instance, error) {
	access, ok := AccessFrom(ctx)
	if !ok {
		return Instance{}, ErrNoAccess
	}
	in, ok := r.spaces.For(ctx).instance(uid)
	if !ok {
		return Instance{}, ErrNotVisible
	}
	if err := r.admits(ctx, access, in); err != nil {
		return Instance{}, err
	}
	in.GrafanaUIDs = slices.Clone(in.GrafanaUIDs)
	return in, nil
}

func (r *Registry) Visible(ctx context.Context) []Instance {
	access, ok := AccessFrom(ctx)
	if !ok {
		return nil
	}
	list := r.all(ctx)
	granted := r.granted(ctx, access, list...)
	return slices.DeleteFunc(list, func(in Instance) bool {
		return !access.Reads(in.Audience) && (access.Audience == AudienceEveryone || !slices.Contains(granted, in.UID))
	})
}

func (r *Registry) VisibleToEveryone(ctx context.Context) []Instance {
	return slices.DeleteFunc(r.Visible(ctx), func(in Instance) bool { return in.Audience == AudienceAdmins })
}

func (r *Registry) AdminsOnly(ctx context.Context, uid string) bool {
	in, _ := r.spaces.For(ctx).instance(uid)
	return in.Audience == AudienceAdmins
}

func (r *Registry) AdminsOnlyUIDs(ctx context.Context) []string {
	var uids []string
	for _, in := range r.all(ctx) {
		if in.Audience == AudienceAdmins {
			uids = append(uids, in.UID)
		}
	}
	return uids
}

func (r *Registry) all(ctx context.Context) []Instance {
	sp := r.spaces.For(ctx)
	r.ownedMu.RLock()
	out := make([]Instance, 0, len(r.owned))
	for _, in := range r.owned {
		in.GrafanaUIDs = slices.Clone(in.GrafanaUIDs)
		out = append(out, in)
	}
	r.ownedMu.RUnlock()
	sp.instancesMu.RLock()
	for _, in := range sp.instances {
		in.GrafanaUIDs = slices.Clone(in.GrafanaUIDs)
		out = append(out, in)
	}
	sp.instancesMu.RUnlock()
	slices.SortFunc(out, func(a, b Instance) int { return strings.Compare(a.UID, b.UID) })
	return out
}

func (r *Registry) Health(ctx context.Context) []Status {
	list := r.Visible(ctx)
	sp := r.spaces.For(ctx)
	out := make([]Status, len(list))
	var wg sync.WaitGroup
	for i, in := range list {
		wg.Go(func() {
			out[i] = sp.listed(ctx, in)
		})
	}
	wg.Wait()
	return out
}

func (r *Registry) Recheck(ctx context.Context, uid string) (Status, bool) {
	in, err := r.For(ctx, uid)
	if err != nil {
		return Status{}, false
	}
	return r.spaces.For(ctx).status(ctx, in, recheckInterval), true
}

func (r *Registry) Close() error {
	var errs []error
	r.ownedMu.RLock()
	owned := slices.SortedFunc(maps.Values(r.owned), func(a, b Instance) int { return strings.Compare(a.UID, b.UID) })
	r.ownedMu.RUnlock()
	for _, in := range owned {
		if err := in.Datasource.Close(); err != nil {
			errs = append(errs, fmt.Errorf("close datasource %q: %w", in.UID, err))
		}
	}
	r.spaces.Each(func(sp *space) { errs = append(errs, sp.close()...) })
	return errors.Join(errs...)
}

func (sp *space) close() []error {
	var errs []error
	sp.instancesMu.Lock()
	stored := slices.SortedFunc(maps.Values(sp.instances), func(a, b Instance) int { return strings.Compare(a.UID, b.UID) })
	pending := slices.Collect(maps.Keys(sp.retired))
	clear(sp.retired)
	sp.instancesMu.Unlock()
	for _, in := range stored {
		if err := in.Datasource.Close(); err != nil {
			errs = append(errs, fmt.Errorf("close datasource %q: %w", in.UID, err))
		}
	}
	for _, entry := range pending {
		if entry.timer.Stop() {
			_ = entry.datasource.Close()
		}
	}
	return errs
}

func (sp *space) listed(ctx context.Context, in Instance) Status {
	if e, ok := sp.entry(in.UID); ok && !e.status.Healthy {
		if sp.reg.now().Sub(e.at) >= recheckInterval {
			sp.refreshInBackground(ctx, in)
			e.status.HealthState = HealthRechecking
		}
		return e.status
	}
	return sp.status(ctx, in, healthTTL)
}

func (sp *space) refreshInBackground(ctx context.Context, in Instance) {
	sp.group.DoChan(fmt.Sprintf("%s#%d", in.UID, in.generation), func() (any, error) {
		return sp.check(context.WithoutCancel(ctx), in), nil
	})
}

func (sp *space) entry(uid string) (cacheEntry, bool) {
	sp.mu.Lock()
	defer sp.mu.Unlock()
	e, ok := sp.cached[uid]
	return e, ok
}

func (sp *space) status(ctx context.Context, in Instance, maxAge time.Duration) Status {
	if s, ok := sp.fresh(in.UID, maxAge); ok {
		return s
	}
	ch := sp.group.DoChan(fmt.Sprintf("%s#%d", in.UID, in.generation), func() (any, error) {
		if s, ok := sp.fresh(in.UID, maxAge); ok {
			return s, nil
		}
		return sp.check(ctx, in), nil
	})
	select {
	case res := <-ch:
		return res.Val.(Status)
	case <-ctx.Done():
		s := statusFor(in)
		s.Message = verdictOn(ctx.Err()).text
		s.CheckedAt = sp.reg.now().UTC()
		return s
	}
}

func (sp *space) fresh(uid string, maxAge time.Duration) (Status, bool) {
	e, ok := sp.entry(uid)
	if !ok || sp.reg.now().Sub(e.at) >= maxAge {
		return Status{}, false
	}
	return e.status, true
}

var transientKinds = []error{ErrUnavailable, ErrTimeout, ErrLimitExceeded}

func transient(err error) bool {
	return slices.ContainsFunc(transientKinds, func(kind error) bool { return errors.Is(err, kind) })
}

func (r *Registry) Answered(ctx context.Context, uid string) {
	sp := r.spaces.For(ctx)
	in, ok := sp.instance(uid)
	if !ok {
		return
	}
	sp.mu.Lock()
	defer sp.mu.Unlock()
	e, cached := sp.cached[uid]
	if !cached || e.status.Healthy || !transient(e.probeErr) || !sp.current(in) {
		return
	}
	now := sp.reg.now()
	sp.cached[uid] = cacheEntry{status: healthyStatus(in, now), at: now, probeErr: e.probeErr}
}

func healthyStatus(in Instance, at time.Time) Status {
	s := statusFor(in)
	s.Healthy = true
	s.HealthState = HealthHealthy
	s.CheckedAt = at.UTC()
	return s
}

func checked(in Instance, err error, at time.Time) (s Status, conclusive bool) {
	if err == nil {
		return healthyStatus(in, at), true
	}
	verdict := verdictOn(err)
	s = statusFor(in)
	s.CheckedAt = at.UTC()
	s.Message = verdict.text
	s.Detail = healthDetail(err)
	if !verdict.blamesTheDatasource() {
		return s, false
	}
	s.HealthState = HealthFailing
	s.FailureKind = verdict.failure
	return s, true
}

func (s Status) withLatency(took time.Duration) Status {
	ms := max(took.Milliseconds(), 0)
	s.LatencyMs = &ms
	s.Slow = s.HealthState == HealthHealthy && took >= SlowCheck
	return s
}

func (sp *space) check(ctx context.Context, in Instance) Status {
	started := sp.reg.now()
	checkCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), healthTimeout)
	defer cancel()
	err := sp.reg.safeCheckHealth(checkCtx, in)

	finished := sp.reg.now()
	s, conclusive := checked(in, err, finished)
	if conclusive {
		s = s.withLatency(finished.Sub(started))
	}

	sp.mu.Lock()
	prev, seen := sp.cached[in.UID]
	answeredMeanwhile := err != nil && seen && prev.status.Healthy && prev.at.After(started)
	if sp.current(in) && conclusive && !answeredMeanwhile {
		sp.cached[in.UID] = cacheEntry{status: s, at: sp.reg.now(), probeErr: err}
	}
	sp.mu.Unlock()

	if answeredMeanwhile {
		return prev.status
	}
	if err != nil && conclusive && (!seen || prev.probeErr == nil) {
		sp.reg.logger.WarnContext(ctx, "datasource unhealthy", logattrs.Failure("datasource_unhealthy", err, slog.String("uid", in.UID), slog.String("type", s.Type))...)
	}
	return s
}

var healthTexts = []struct {
	kind    error
	text    string
	failure FailureKind
}{
	{ErrTimeout, "Timed out waiting for the datasource", FailureTransient},
	{context.DeadlineExceeded, "Timed out waiting for the datasource", FailureTransient},
	{ErrAuthFailed, "The datasource refused the credentials", FailureCredentials},
	{ErrHostNotAllowed, "The ClickHouse user may not connect from this server's address", FailureConfiguration},
	{ErrNoSecretKey, "This datasource's credentials need OBSERVEBASE_SECRET_KEY on the server", FailureConfiguration},
	{ErrUnreadable, "The saved credentials cannot be read with the server's secret key; set them again", FailureCredentials},
	{ErrNotLoadable, "The saved definition cannot be used; open the datasource and save it again", FailureConfiguration},
	{ErrOutboundBlocked, "The address is not allowed by the outbound allowlist", FailureConfiguration},
	{ErrPrivateAddress, "The address is private, so a Superuser must save this datasource", FailureConfiguration},
	{ErrProxy, "The server could not connect through its outbound proxy", FailureConfiguration},
	{ErrUnavailable, "The datasource is not answering", FailureTransient},
	{ErrNotReadOnly, "The ClickHouse user must be readonly = 2", FailureConfiguration},
	{ErrUnsafeGrant, "The ClickHouse user holds a grant that reaches outside systems; revoke it", FailureConfiguration},
	{ErrForbiddenQuery, "The datasource refused the health check", FailureConfiguration},
	{ErrLimitExceeded, "The health check hit a datasource limit", FailureTransient},
	{ErrIsOpenSearch, "The server is OpenSearch, configure it as type opensearch", FailureConfiguration},
	{ErrIsElasticsearch, "The server is Elasticsearch, configure it as type elasticsearch", FailureConfiguration},
	{ErrUnsupportedVersion, "The datasource version is not supported: Elasticsearch 8.x or 9.x, OpenSearch 2.x or 3.x", FailureUnsupported},
	{ErrNoIndex, "The index pattern matches no index", FailureConfiguration},
	{ErrNoTimeField, "The time field is missing or is not a date", FailureConfiguration},
	{ErrNoRoleField, "A configured field is missing from the mapping", FailureConfiguration},
	{ErrInvalidQuery, "The datasource rejected the health check", FailureConfiguration},
	{context.Canceled, "The health check was cancelled", notTheDatasource},
}

type verdict struct {
	text    string
	failure FailureKind
}

func (v verdict) blamesTheDatasource() bool { return v.failure != notTheDatasource }

func verdictOn(err error) verdict {
	for _, h := range healthTexts {
		if errors.Is(err, h.kind) {
			return verdict{text: h.text, failure: h.failure}
		}
	}
	return verdict{text: "The health check failed", failure: FailureUnknown}
}

func Reason(err error) (message, detail string, kind FailureKind) {
	v := verdictOn(err)
	return v.text, healthDetail(err), v.failure
}

const connectionFailedMessage = "connection failed"

func healthDetail(err error) string {
	var upstream *UpstreamError
	switch {
	case !errors.As(err, &upstream):
		return ""
	case upstream.Status > 0:
		return fmt.Sprintf("The datasource answered HTTP %d", upstream.Status)
	case upstream.Message == connectionFailedMessage:
		return "The server could not connect to the datasource's address"
	case errors.Is(upstream, ErrProxy), errors.Is(upstream, ErrNotServed):
		return upstream.Message
	}
	return ""
}

func (r *Registry) safeCheckHealth(ctx context.Context, in Instance) (err error) {
	defer func() {
		if p := recover(); p != nil {
			r.logger.ErrorContext(ctx, "datasource health check panicked",
				slog.String("uid", in.UID), slog.String("panic_type", fmt.Sprintf("%T", p)))
			err = errors.New("health check panicked")
		}
	}()
	return in.Datasource.CheckHealth(ctx)
}
