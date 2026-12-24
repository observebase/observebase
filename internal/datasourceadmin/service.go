package datasourceadmin

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"sync"
	"time"

	"github.com/jackc/pgx/v5/pgtype"

	"github.com/observebase/observebase/internal/auth"
	"github.com/observebase/observebase/internal/config"
	"github.com/observebase/observebase/internal/datasource"
	"github.com/observebase/observebase/internal/datasource/provision"
	"github.com/observebase/observebase/internal/db"
	"github.com/observebase/observebase/internal/db/dbsqlc"
	"github.com/observebase/observebase/internal/egress"
	"github.com/observebase/observebase/internal/egress/domains"
	"github.com/observebase/observebase/internal/folders"
	"github.com/observebase/observebase/internal/logattrs"
	"github.com/observebase/observebase/internal/sealed"
	"github.com/observebase/observebase/internal/workspace"
)

const (
	pollEvery = 10 * time.Second
)

type Slots interface {
	SetTotal(ctx context.Context, datasourceUID string, total int)
}

type Domains interface {
	Allowed(ctx context.Context) (domains.List, error)
	SaveOnAllowedHost(ctx context.Context, by auth.Principal, host string, save func(*dbsqlc.Queries) error) (string, error)
	Release(ctx context.Context, by auth.Principal, host string) error
}

type Settings interface {
	For(ctx context.Context) (config.WorkspaceSettings, error)
}

type Deps struct {
	DB             *db.DB
	Registry       *datasource.Registry
	Slots          Slots
	Key            sealed.Sealer
	Domains        Domains
	OutboundLocked bool
	Access         *folders.Access
	Served         *workspace.Served
	Settings       Settings
	Proxy          *egress.Proxy
	Private        egress.PrivateTargets
	Logger         *slog.Logger
}

type version struct {
	id        pgtype.UUID
	updatedAt time.Time
	blocked   bool
	failed    bool
}

func (v version) sameRow(o version) bool {
	return v.id == o.id && v.updatedAt.Equal(o.updatedAt) && v.blocked == o.blocked
}

const (
	definitionNotJSON   = "the stored definition is not valid JSON"
	definitionInvalid   = "the stored definition is invalid"
	definitionUnopened  = "the stored definition cannot be opened"
	codeNotLoaded       = "datasource_not_loaded"
	codeNotLoadable     = "datasource_not_loadable"
	codeServerOwned     = "datasource_server_owned"
	codeNoSealingKey    = "datasource_no_secret_key"
	codeUnreadable      = "datasource_credentials_unreadable"
	codeDefinitionJSON  = "datasource_definition_not_json"
	codeDefinitionBad   = "datasource_definition_invalid"
	codeDefinitionOpens = "datasource_definition_not_opened"
)

func failureCode(err error) string {
	switch {
	case errors.Is(err, datasource.ErrServerOwned):
		return codeServerOwned
	case errors.Is(err, datasource.ErrNoSecretKey):
		return codeNoSealingKey
	case errors.Is(err, datasource.ErrUnreadable):
		return codeUnreadable
	case errors.Is(err, datasource.ErrNotLoadable):
		var upstream *datasource.UpstreamError
		if !errors.As(err, &upstream) {
			return codeNotLoadable
		}
		switch upstream.Message {
		case definitionNotJSON:
			return codeDefinitionJSON
		case definitionInvalid:
			return codeDefinitionBad
		case definitionUnopened:
			return codeDefinitionOpens
		}
		return codeNotLoadable
	}
	return codeNotLoaded
}

type Service struct {
	db       *db.DB
	served   *workspace.Served
	registry *datasource.Registry
	slots    Slots
	key      sealed.Sealer
	domains  Domains
	access   *folders.Access
	settings Settings
	private  egress.PrivateTargets
	dials    map[egress.Reach]egress.DialFunc
	logger   *slog.Logger

	outboundLocked bool

	mu      sync.Mutex
	applied *workspace.Keyed[map[string]version]
	list    func(context.Context) ([]dbsqlc.Datasource, error)
}

func New(d Deps) *Service {
	if d.Served == nil {
		panic("datasourceadmin.New needs the served workspaces")
	}
	logger := d.Logger
	if logger == nil {
		logger = slog.Default()
	}
	s := &Service{db: d.DB, served: d.Served, registry: d.Registry, slots: d.Slots, key: sealed.OrUnset(d.Key), domains: d.Domains, access: d.Access, settings: d.Settings, private: d.Private, dials: map[egress.Reach]egress.DialFunc{egress.ReachWorkspace: egress.NewDialer(d.Proxy, d.Private, logger), egress.ReachPrivate: egress.NewDialer(d.Proxy, egress.PrivateTargets{}, logger)}, outboundLocked: d.OutboundLocked, logger: logger, applied: workspace.NewKeyed(func() map[string]version { return map[string]version{} })}
	s.list = func(ctx context.Context) ([]dbsqlc.Datasource, error) { return s.db.Queries().ListDatasources(ctx) }
	return s
}

func (s *Service) Load(ctx context.Context) error { return s.reconcileServed(ctx) }

func (s *Service) Run(ctx context.Context) {
	ticker := time.NewTicker(pollEvery)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			if err := s.reconcileServed(ctx); err != nil && ctx.Err() == nil {
				s.logger.Warn("datasource sync failed", logattrs.Failure("datasource_sync_failed", err)...)
			}
		}
	}
}

func (s *Service) reconcileServed(ctx context.Context) error {
	var errs []error
	for _, w := range s.served.All() {
		if err := s.Reconcile(workspace.With(ctx, w)); err != nil {
			errs = append(errs, err)
		}
	}
	return errors.Join(errs...)
}

func (s *Service) Reconcile(ctx context.Context) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	rows, err := s.list(ctx)
	if err != nil {
		return err
	}
	allowed, err := s.domains.Allowed(ctx)
	if err != nil {
		return err
	}
	present := make(map[string]bool, len(rows))
	for _, row := range rows {
		present[row.Uid] = true
		s.applyLocked(ctx, row, allowed)
	}
	for uid := range s.applied.For(ctx) {
		if !present[uid] {
			s.forgetLocked(ctx, uid)
		}
	}
	return nil
}

func (s *Service) applyLocked(ctx context.Context, row dbsqlc.Datasource, allowed domains.List) {
	applied := s.applied.For(ctx)
	v := version{id: row.ID, updatedAt: row.UpdatedAt.Time, blocked: s.blocked(row, allowed)}
	if known, ok := applied[row.Uid]; ok && known.sameRow(v) {
		return
	}
	instance, total, retry := s.instanceOf(ctx, row, v.blocked)
	if err := s.registry.Put(ctx, instance); err != nil {
		_ = instance.Datasource.Close()
		v.failed = true
		applied[row.Uid] = v
		s.logger.Warn("stored datasource not loaded", logattrs.Failure(failureCode(err), err, slog.String("uid", row.Uid), slog.String("type", row.Type))...)
		return
	}
	if retry {
		return
	}
	applied[row.Uid] = v
	s.slots.SetTotal(ctx, row.Uid, total)
}

func (s *Service) forgetLocked(ctx context.Context, uid string) {
	delete(s.applied.For(ctx), uid)
	if s.registry.Remove(ctx, uid) {
		s.slots.SetTotal(ctx, uid, 0)
	}
}

func (s *Service) blocked(row dbsqlc.Datasource, allowed domains.List) bool {
	var def Definition
	if err := json.Unmarshal(row.Config, &def); err != nil {
		return false
	}
	def.Type = row.Type
	host, problem := endpointOf(def)
	return problem == nil && s.refusal(allowed, host, false) != nil
}

func (s *Service) instanceOf(ctx context.Context, row dbsqlc.Datasource, blocked bool) (datasource.Instance, int, bool) {
	instance := datasource.Instance{UID: row.Uid, Name: row.Name, Audience: datasource.Audience(row.Audience), Source: datasource.SourceApp}
	if blocked {
		instance.Datasource = datasource.NewUnavailable(row.Type, datasource.Errorf(datasource.ErrOutboundBlocked, "the address is not on the outbound allowlist"))
		return instance, 0, false
	}
	var def Definition
	ds, total, err := s.open(ctx, row, &def)
	if errors.Is(err, sealed.ErrKeyLookup) {
		s.logger.Warn("stored datasource credentials cannot be looked up; trying again at the next sync", logattrs.Failure("datasource_key_lookup_failed", err, slog.String("uid", row.Uid), slog.String("type", row.Type))...)
		instance.Datasource = datasource.NewUnavailable(row.Type, datasource.Errorf(datasource.ErrUnavailable, "the saved credentials could not be looked up; try again shortly"))
		return instance, 0, true
	}
	if err != nil {
		s.logger.Warn("stored datasource cannot be used", logattrs.Failure(failureCode(err), err, slog.String("uid", row.Uid), slog.String("type", row.Type))...)
		instance.Datasource = datasource.NewUnavailable(row.Type, err)
		return instance, 0, false
	}
	instance.GrafanaUIDs = def.GrafanaUIDs
	instance.Datasource = ds
	return instance, total, false
}

func (s *Service) open(ctx context.Context, row dbsqlc.Datasource, def *Definition) (datasource.Datasource, int, error) {
	if err := json.Unmarshal(row.Config, def); err != nil {
		return nil, 0, datasource.Errorf(datasource.ErrNotLoadable, definitionNotJSON)
	}
	secrets, err := s.secretsOf(ctx, row)
	if err != nil {
		return nil, 0, err
	}
	cfg, problems := def.Config(secrets)
	if len(problems) > 0 {
		return nil, 0, datasource.Errorf(datasource.ErrNotLoadable, definitionInvalid)
	}
	ds, err := provision.Open(cfg, s.dials[egress.ReachOf(row.PrivateGranted)])
	if err != nil {
		return nil, 0, datasource.Errorf(datasource.ErrNotLoadable, definitionUnopened)
	}
	return ds, cfg.MaxConcurrentQueries, nil
}

func (s *Service) secretsOf(ctx context.Context, row dbsqlc.Datasource) (Secrets, error) {
	var secrets Secrets
	if len(row.Secrets) == 0 {
		return secrets, nil
	}
	plain, err := s.key.Open(ctx, sealed.PurposeDatasourceSecrets, row.ID, row.Secrets)
	switch {
	case errors.Is(err, sealed.ErrNoKey):
		return secrets, datasource.Errorf(datasource.ErrNoSecretKey, "no secret key is set")
	case errors.Is(err, sealed.ErrKeyLookup):
		return secrets, err
	case err != nil:
		return secrets, datasource.Errorf(datasource.ErrUnreadable, "the sealed credentials cannot be read")
	}
	if err := json.Unmarshal(plain, &secrets); err != nil {
		return Secrets{}, datasource.Errorf(datasource.ErrUnreadable, "the sealed credentials cannot be read")
	}
	return secrets, nil
}

func sealSecrets(ctx context.Context, key sealed.Sealer, id pgtype.UUID, secrets Secrets) ([]byte, error) {
	if secrets.Empty() {
		return nil, nil
	}
	plain, err := json.Marshal(secrets) //nolint:gosec // sealed before it is stored
	if err != nil {
		return nil, err
	}
	return key.Seal(ctx, sealed.PurposeDatasourceSecrets, id, plain)
}
