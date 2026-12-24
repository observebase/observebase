package modelproviders

import (
	"context"
	"crypto/rand"
	"encoding/base32"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/observebase/observebase/internal/audit"
	"github.com/observebase/observebase/internal/auth"
	"github.com/observebase/observebase/internal/config"
	"github.com/observebase/observebase/internal/db"
	"github.com/observebase/observebase/internal/db/dbsqlc"
	"github.com/observebase/observebase/internal/egress"
	"github.com/observebase/observebase/internal/egress/allowlist"
	"github.com/observebase/observebase/internal/egress/domains"
	"github.com/observebase/observebase/internal/llm/catalogue"
	"github.com/observebase/observebase/internal/llm/listing"
	"github.com/observebase/observebase/internal/llm/pricing"
	"github.com/observebase/observebase/internal/logattrs"
	"github.com/observebase/observebase/internal/sealed"
	"github.com/observebase/observebase/internal/workspace"
)

const (
	uniqueViolation = "23505"
	labelConstraint = "model_providers_label_key"

	actionCreate audit.Action = "model_provider.create"
	actionUpdate audit.Action = "model_provider.update"
	actionDelete audit.Action = "model_provider.delete"
	targetKind                = "model_provider"
)

type Domains interface {
	Allowed(ctx context.Context) (domains.List, error)
	SaveOnAllowedHost(ctx context.Context, by auth.Principal, host string, save func(*dbsqlc.Queries) error) (string, error)
	Release(ctx context.Context, by auth.Principal, host string) error
}

type Deps struct {
	DB             *db.DB
	Key            sealed.Sealer
	Domains        Domains
	Private        egress.PrivateTargets
	OutboundLocked bool
	Env            catalogue.Input
	EnvList        listing.Request
	EnvHost        string
	Lister         Lister
	Prices         pricing.Table
	Now            func() time.Time
	Limits         Limits
	Logger         *slog.Logger
}

type Limits interface {
	For(ctx context.Context) (config.WorkspaceSettings, error)
}

type Service struct {
	db             *db.DB
	key            sealed.Sealer
	domains        Domains
	private        egress.PrivateTargets
	outboundLocked bool
	env            catalogue.Input
	envList        listing.Request
	envHost        string
	lister         Lister
	prices         pricing.Table
	now            func() time.Time
	limits         Limits
	retryEvery     time.Duration
	logger         *slog.Logger
}

func New(d Deps) *Service {
	if d.Now == nil {
		d.Now = time.Now
	}
	return &Service{
		db: d.DB, key: d.Key, domains: d.Domains, private: d.Private, outboundLocked: d.OutboundLocked, env: d.Env, envList: d.EnvList, envHost: d.EnvHost,
		lister: d.Lister, prices: d.Prices, now: d.Now, limits: d.Limits, retryEvery: listRetryEvery, logger: d.Logger,
	}
}

type Environment struct {
	Configured bool
	Provider   string
	Host       string
	Models     []catalogue.Entry
	Typed      []string
	List       ModelList
	Listed     bool
}

func (s *Service) Environment(ctx context.Context) (Environment, error) {
	if s.env.Provider == "" {
		return Environment{Models: []catalogue.Entry{}, Typed: []string{}}, nil
	}
	list, err := s.listFor(ctx, EnvironmentKey)
	if err != nil {
		return Environment{}, err
	}
	costLimited, err := s.costLimited(ctx)
	if err != nil {
		return Environment{}, err
	}
	entries := s.envCatalogue(list, costLimited).View().Models
	return Environment{Configured: true, Provider: s.env.Provider, Host: s.envHost, Models: entries, Typed: slices.Clone(s.env.Models), List: list, Listed: s.envList.Provider != ""}, nil
}

func (s *Service) List(ctx context.Context) ([]Provider, error) {
	rows, err := s.db.Queries().ListModelProviders(ctx)
	if err != nil {
		return nil, fmt.Errorf("list model providers: %w", err)
	}
	lists, err := s.lists(ctx)
	if err != nil {
		return nil, err
	}
	out := make([]Provider, len(rows))
	for i, row := range rows {
		out[i] = providerOf(row)
		out[i].List = lists[row.Uid]
	}
	return out, nil
}

func (s *Service) withList(ctx context.Context, p Provider) (Provider, error) {
	list, err := s.listFor(ctx, p.UID)
	p.List = list
	return p, err
}

func newID() pgtype.UUID {
	var id pgtype.UUID
	_, _ = rand.Read(id.Bytes[:])
	id.Bytes[6] = id.Bytes[6]&0x0f | 0x40
	id.Bytes[8] = id.Bytes[8]&0x3f | 0x80
	id.Valid = true
	return id
}

func newUID() string {
	raw := make([]byte, 5)
	_, _ = rand.Read(raw)
	return catalogue.UIDPrefix + strings.ToLower(base32.StdEncoding.WithPadding(base32.NoPadding).EncodeToString(raw))
}

func textOrNull(s string) pgtype.Text { return pgtype.Text{String: s, Valid: s != ""} }

func (s *Service) SecretKeySet() bool { return s.key.Set() }

func (s *Service) seal(ctx context.Context, id pgtype.UUID, key string) ([]byte, error) {
	sealedKey, err := s.key.Seal(ctx, sealed.PurposeModelProviderKey, id, []byte(key))
	if errors.Is(err, sealed.ErrNoKey) {
		return nil, ErrNoSecretKey
	}
	return sealedKey, err
}

func (s *Service) Create(ctx context.Context, by auth.Principal, in Input) (Provider, error) {
	clean, err := checkFields(in.Kind, in.Label, in.BaseURL, in.Models, in.DefaultEffort)
	if err != nil {
		return Provider{}, err
	}
	if problem := checkNewKey(clean.kind, in.APIKey); problem != nil {
		return Provider{}, &InvalidError{Fields: []config.FieldError{*problem}}
	}
	if err := s.mayConnect(ctx, s.dialedByApp(clean.kind, clean.host)); err != nil {
		return Provider{}, err
	}
	granted, err := s.grant(ctx, by, clean.host, egress.Saving{})
	if err != nil {
		return Provider{}, err
	}
	id := newID()
	var sealedKey []byte
	if in.APIKey != "" {
		if sealedKey, err = s.seal(ctx, id, in.APIKey); err != nil {
			return Provider{}, err
		}
	}
	var row dbsqlc.ModelProvider
	err = s.saveOnAllowedHost(ctx, by, clean.host, func(q *dbsqlc.Queries) error {
		if err := q.LockModelProviders(ctx, workspace.LockKey(ctx, "model_providers")); err != nil {
			return err
		}
		existing, err := q.ListModelProviders(ctx)
		if err != nil {
			return err
		}
		if len(existing) >= MaxProviders {
			return ErrTooMany
		}
		row, err = q.InsertModelProvider(ctx, dbsqlc.InsertModelProviderParams{
			ID: id, Uid: newUID(), Kind: clean.kind, Label: clean.label, BaseUrl: textOrNull(clean.baseURL),
			KeyCiphertext: sealedKey, Models: clean.models, DefaultEffort: textOrNull(clean.defaultEffort), PrivateGranted: granted,
		})
		if err != nil {
			return err
		}
		return audit.Record(ctx, q, audit.Event{Action: actionCreate, Target: targetOf(row), Data: createdData(row)})
	})
	if err != nil {
		return Provider{}, uniqueLabel(err)
	}
	s.logger.InfoContext(ctx, "model provider added", slog.String("actor_id", by.ID), slog.String("uid", row.Uid), slog.String("kind", row.Kind))
	s.refreshAfterSave(ctx, row)
	return s.withList(ctx, providerOf(row))
}

func (s *Service) grant(ctx context.Context, by auth.Principal, host *endpoint, saving egress.Saving) (bool, error) {
	if host == nil {
		return false, nil
	}
	saving.BySuperuser = by.Superuser()
	return s.private.Grant(ctx, host.host, saving)
}

func (s *Service) privateNetworks(row dbsqlc.ModelProvider) []string {
	return s.private.LimitedTo(row.PrivateGranted || row.Provisioned)
}

const updateAttempts = 3

var errChangedMeanwhile = errors.New("the model provider changed while it was being edited; try again")

func (s *Service) Update(ctx context.Context, by auth.Principal, id pgtype.UUID, patch Patch) (Provider, error) {
	for attempt := 1; ; attempt++ {
		out, err := s.updateOnce(ctx, by, id, patch)
		if errors.Is(err, errChangedMeanwhile) && attempt < updateAttempts {
			continue
		}
		return out, err
	}
}

func mergedWith(row dbsqlc.ModelProvider, patch Patch) (checked, error) {
	return checkFields(row.Kind, pick(patch.Label, row.Label), pick(patch.BaseURL, row.BaseUrl.String), pickList(patch.Models, row.Models), pick(patch.DefaultEffort, row.DefaultEffort.String))
}

func applyUpdate(ctx context.Context, q *dbsqlc.Queries, id pgtype.UUID, current dbsqlc.ModelProvider, patch Patch, sealedKey []byte, addressUntouched, granted bool) (before, row dbsqlc.ModelProvider, err error) {
	locked, err := q.GetModelProviderForUpdate(ctx, id)
	if errors.Is(err, pgx.ErrNoRows) {
		return before, row, ErrNotFound
	}
	if err != nil {
		return before, row, err
	}
	if addressUntouched && (locked.BaseUrl.String != current.BaseUrl.String || locked.PrivateGranted != current.PrivateGranted) {
		return before, row, errChangedMeanwhile
	}
	clean, err := mergedWith(locked, patch)
	if err != nil {
		return before, row, err
	}
	if err := checkModelsStillNamed(ctx, q, locked, clean.models); err != nil {
		return before, row, err
	}
	row, err = q.UpdateModelProvider(ctx, dbsqlc.UpdateModelProviderParams{
		ID: id, Label: clean.label, BaseUrl: textOrNull(clean.baseURL), Models: clean.models,
		DefaultEffort: textOrNull(clean.defaultEffort), ReplacesKey: patch.APIKey != nil, KeyCiphertext: sealedKey, PrivateGranted: granted,
	})
	if err != nil {
		return locked, row, err
	}
	if locked.BaseUrl != row.BaseUrl || patch.APIKey != nil {
		if err := q.ClearModelList(ctx, row.Uid); err != nil {
			return locked, row, err
		}
	}
	return locked, row, audit.Record(ctx, q, audit.Event{Action: actionUpdate, Target: targetOf(row), Data: updatedData(locked, row, patch.APIKey != nil)})
}

func (s *Service) updateOnce(ctx context.Context, by auth.Principal, id pgtype.UUID, patch Patch) (Provider, error) {
	var before, row dbsqlc.ModelProvider
	current, err := s.db.Queries().GetModelProvider(ctx, id)
	if errors.Is(err, pgx.ErrNoRows) {
		return Provider{}, ErrNotFound
	}
	if err != nil {
		return Provider{}, fmt.Errorf("get model provider: %w", err)
	}
	if current.Provisioned {
		return Provider{}, ErrProvisioned
	}
	planned, err := mergedWith(current, patch)
	if err != nil {
		return Provider{}, err
	}
	sealedKey, err := s.replacementKey(ctx, id, planned.kind, patch.APIKey)
	if err != nil {
		return Provider{}, err
	}
	addressUntouched := patch.BaseURL == nil || planned.baseURL == current.BaseUrl.String
	host := planned.host
	if addressUntouched {
		host = nil
	} else if err := s.mayConnect(ctx, s.dialedByApp(planned.kind, planned.host)); err != nil {
		return Provider{}, err
	}
	granted, err := s.grant(ctx, by, planned.host, egress.Saving{SameAddress: addressUntouched, Granted: current.PrivateGranted})
	if err != nil {
		return Provider{}, err
	}
	err = s.saveOnAllowedHost(ctx, by, host, func(q *dbsqlc.Queries) error {
		var err error
		before, row, err = applyUpdate(ctx, q, id, current, patch, sealedKey, addressUntouched, granted)
		return err
	})
	if err != nil {
		return Provider{}, uniqueLabel(err)
	}
	if before.BaseUrl.String != row.BaseUrl.String {
		s.releaseHost(ctx, by, before.BaseUrl.String)
	}
	s.logger.InfoContext(ctx, "model provider updated", slog.String("actor_id", by.ID), slog.String("uid", row.Uid), slog.Bool("key_changed", patch.APIKey != nil))
	if before.BaseUrl.String != row.BaseUrl.String || patch.APIKey != nil {
		s.refreshAfterSave(ctx, row)
	}
	return s.withList(ctx, providerOf(row))
}

func (s *Service) Delete(ctx context.Context, by auth.Principal, id pgtype.UUID) error {
	var removed dbsqlc.ModelProvider
	err := s.db.InTx(ctx, func(q *dbsqlc.Queries) error {
		row, err := q.GetModelProviderForUpdate(ctx, id)
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrNotFound
		}
		if err != nil {
			return err
		}
		if row.Provisioned {
			return ErrProvisioned
		}
		inUse, err := q.ModelProviderInUse(ctx, row.Uid+"/")
		if err != nil {
			return err
		}
		if inUse {
			return &InUseError{Label: row.Label}
		}
		if _, err := q.DeleteModelProvider(ctx, row.ID); err != nil {
			return err
		}
		removed = row
		return audit.Record(ctx, q, audit.Event{Action: actionDelete, Target: targetOf(row), Data: createdData(row)})
	})
	if err != nil {
		return err
	}
	s.releaseHost(ctx, by, removed.BaseUrl.String)
	s.logger.InfoContext(ctx, "model provider removed", slog.String("actor_id", by.ID), slog.String("uid", removed.Uid))
	return nil
}

func (s *Service) replacementKey(ctx context.Context, id pgtype.UUID, kind string, key *string) ([]byte, error) {
	if key == nil {
		return nil, nil
	}
	if problem := checkReplacementKey(kind, *key); problem != nil {
		return nil, &InvalidError{Fields: []config.FieldError{*problem}}
	}
	if *key == "" {
		return nil, nil
	}
	return s.seal(ctx, id, *key)
}

func checkModelsStillNamed(ctx context.Context, q *dbsqlc.Queries, row dbsqlc.ModelProvider, kept []string) error {
	for _, gone := range row.Models {
		if slices.Contains(kept, gone) {
			continue
		}
		inUse, err := q.StoredModelInUse(ctx, StoredModel(row.Uid, gone))
		if err != nil {
			return err
		}
		if inUse {
			return &InUseError{Label: row.Label, Model: gone}
		}
	}
	return nil
}

func uniqueLabel(err error) error {
	var pgErr *pgconn.PgError
	if errors.As(err, &pgErr) && pgErr.Code == uniqueViolation && pgErr.ConstraintName == labelConstraint {
		return ErrLabelTaken
	}
	return err
}

func pick(patch *string, current string) string {
	if patch == nil {
		return current
	}
	return *patch
}

func pickList(patch *[]string, current []string) []string {
	if patch == nil {
		return current
	}
	return *patch
}

func checkNewKey(kind, key string) *config.FieldError {
	if key == "" {
		if kind == KindOpenAICompatible {
			return nil
		}
		return &config.FieldError{Field: "api_key", Message: "is required for this kind of provider"}
	}
	return checkKey(key)
}

func checkReplacementKey(kind, key string) *config.FieldError {
	if key == "" && kind != KindOpenAICompatible {
		return &config.FieldError{Field: "api_key", Message: "cannot be cleared for this kind of provider; send the new key or remove the provider"}
	}
	if key == "" {
		return nil
	}
	return checkKey(key)
}

func targetOf(row dbsqlc.ModelProvider) audit.Target {
	return audit.Target{Kind: targetKind, ID: row.ID.String(), Name: row.Label}
}

func hostOfURL(raw string) string {
	host, problem := endpointOf(raw)
	if problem != nil {
		return ""
	}
	return host.host
}

func createdData(row dbsqlc.ModelProvider) map[string]any {
	return map[string]any{"uid": row.Uid, "kind": row.Kind, "label": row.Label, "host": hostOfURL(row.BaseUrl.String), "models": slices.Clone(row.Models)}
}

func updatedData(before, after dbsqlc.ModelProvider, keyChanged bool) map[string]any {
	changes := map[string]any{}
	if before.Label != after.Label {
		changes["label"] = map[string]any{"from": before.Label, "to": after.Label}
	}
	if from, to := hostOfURL(before.BaseUrl.String), hostOfURL(after.BaseUrl.String); from != to {
		changes["host"] = map[string]any{"from": from, "to": to}
	}
	if !slices.Equal(before.Models, after.Models) {
		changes["models"] = map[string]any{"from": slices.Clone(before.Models), "to": slices.Clone(after.Models)}
	}
	if before.DefaultEffort.String != after.DefaultEffort.String {
		changes["default_effort"] = map[string]any{"from": before.DefaultEffort.String, "to": after.DefaultEffort.String}
	}
	data := createdData(after)
	data["changes"] = changes
	data["key_changed"] = keyChanged
	return data
}

func (s *Service) dialedByApp(kind string, host *endpoint) *endpoint {
	if host == nil && s.outboundLocked {
		return &endpoint{host: defaultHosts[kind]}
	}
	return host
}

func (s *Service) refusal(list domains.List, host *endpoint, mayAdd bool) error {
	if host == nil {
		return nil
	}
	if _, isDomain := host.domain(); !isDomain {
		if s.outboundLocked {
			return ErrAddressRefused
		}
		return nil
	}
	if mayAdd || list.Allows(host.host) {
		return nil
	}
	return &egress.HostError{Host: host.host, Err: egress.ErrNotAllowed}
}

func (s *Service) mayConnect(ctx context.Context, host *endpoint) error {
	if host == nil {
		return nil
	}
	list, err := s.domains.Allowed(ctx)
	if err != nil {
		return err
	}
	return s.refusal(list, host, !s.outboundLocked)
}

func (s *Service) saveOnAllowedHost(ctx context.Context, by auth.Principal, host *endpoint, save func(*dbsqlc.Queries) error) error {
	if host == nil {
		return s.db.InTx(ctx, save)
	}
	if _, isDomain := host.domain(); !isDomain {
		if s.outboundLocked {
			return ErrAddressRefused
		}
		return s.db.InTx(ctx, save)
	}
	added, err := s.domains.SaveOnAllowedHost(ctx, by, host.host, save)
	switch {
	case err == nil:
		if added != "" {
			s.logger.InfoContext(ctx, "allowed an outbound domain", slog.String("actor_id", by.ID), slog.String("domain", added))
		}
		return nil
	case errors.Is(err, allowlist.ErrLocked):
		return &egress.HostError{Host: host.host, Err: egress.ErrNotAllowed}
	case errors.Is(err, allowlist.ErrTooMany):
		return ErrAllowlistFull
	}
	return err
}

func (s *Service) releaseHost(ctx context.Context, by auth.Principal, baseURL string) {
	host := hostOfURL(baseURL)
	if host == "" {
		return
	}
	if _, isDomain := (endpoint{host: host}).domain(); !isDomain {
		return
	}
	if err := s.domains.Release(context.WithoutCancel(ctx), by, host); err != nil {
		s.logger.WarnContext(ctx, "could not release an outbound domain", logattrs.Failure("outbound_release_failed", err, slog.String("host", host))...)
	}
}
