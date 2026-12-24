package secretkeys

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"sync"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/observebase/observebase/internal/db"
	"github.com/observebase/observebase/internal/db/dbsqlc"
	"github.com/observebase/observebase/internal/sealed"
	"github.com/observebase/observebase/internal/workspace"
)

type cacheKey struct {
	workspace uuid.UUID
	version   uint32
}

const stateActive = "active"

type Keyring struct {
	db      *db.DB
	install sealed.Key
	logger  *slog.Logger

	mu     sync.Mutex
	keys   map[cacheKey]sealed.DataKey
	active map[uuid.UUID]sealed.DataKey
}

func New(database *db.DB, install sealed.Key, logger *slog.Logger) *Keyring {
	return &Keyring{db: database, install: install, logger: logger, keys: map[cacheKey]sealed.DataKey{}, active: map[uuid.UUID]sealed.DataKey{}}
}

func (k *Keyring) Set() bool {
	return k.install.Set()
}

func (k *Keyring) Ensure(ctx context.Context) error {
	if !k.Set() {
		return nil
	}
	err := k.db.InTx(ctx, func(q *dbsqlc.Queries) error {
		if err := q.LockWorkspaceSecretKeys(ctx); err != nil {
			return err
		}
		_, err := k.ensureActive(ctx, q)
		return err
	})
	if err != nil {
		return fmt.Errorf("make sure the workspace has a secret key: %w", err)
	}
	return nil
}

func (k *Keyring) Seal(ctx context.Context, purpose string, id pgtype.UUID, plain []byte) ([]byte, error) {
	if !k.Set() {
		return nil, sealed.ErrNoKey
	}
	k.mu.Lock()
	key, ready := k.active[workspaceOf(ctx)]
	k.mu.Unlock()
	if !ready {
		return nil, fmt.Errorf("%w: it has not been made for this workspace", sealed.ErrKeyLookup)
	}
	return key.Seal(purpose, id, plain)
}

func (k *Keyring) Open(ctx context.Context, purpose string, id pgtype.UUID, data []byte) ([]byte, error) {
	if !k.Set() {
		return nil, sealed.ErrNoKey
	}
	version, headed := sealed.VersionOf(data)
	if !headed {
		return nil, sealed.ErrUnreadable
	}
	key, found, err := k.byVersion(ctx, version)
	if err != nil {
		return nil, err
	}
	if !found {
		return nil, sealed.ErrUnreadable
	}
	return key.Open(purpose, id, data)
}

func (k *Keyring) Destroy(ctx context.Context) error {
	err := k.db.InTx(ctx, func(q *dbsqlc.Queries) error {
		if err := q.LockWorkspaceSecretKeys(ctx); err != nil {
			return err
		}
		return q.DeleteWorkspaceSecretKeys(ctx)
	})
	if err != nil {
		return fmt.Errorf("destroy the workspace's secret keys: %w", err)
	}
	k.forget(ctx)
	return nil
}

func (k *Keyring) ensureActive(ctx context.Context, q *dbsqlc.Queries) (sealed.DataKey, error) {
	rows, err := q.ListWorkspaceSecretKeys(ctx)
	if err != nil {
		return sealed.DataKey{}, err
	}
	var current sealed.DataKey
	var haveCurrent, unreadableActive bool
	for _, row := range rows {
		key, err := k.unwrap(row.WorkspaceID, row.Version, row.SealedKey)
		switch {
		case err != nil && row.State == stateActive:
			unreadableActive = true
		case err != nil:
		default:
			k.remember(ctx, key)
			if row.State == stateActive {
				current, haveCurrent = key, true
			}
		}
	}
	if haveCurrent {
		k.setActive(ctx, current)
		return current, nil
	}
	if unreadableActive {
		k.logger.WarnContext(ctx, "the workspace's active secret key cannot be opened with OBSERVEBASE_SECRET_KEY; a new one is made and secrets sealed with the old one stay unreadable until that key is set back", slog.String("failure", "secret_key_changed"))
		if err := q.RetireActiveWorkspaceSecretKey(ctx); err != nil {
			return sealed.DataKey{}, err
		}
	}
	return k.insertActive(ctx, q)
}

func (k *Keyring) insertActive(ctx context.Context, q *dbsqlc.Queries) (sealed.DataKey, error) {
	workspaceID, err := q.CurrentSecretKeyWorkspace(ctx)
	if err != nil {
		return sealed.DataKey{}, err
	}
	version, err := q.NextWorkspaceSecretKeyVersion(ctx)
	if err != nil {
		return sealed.DataKey{}, err
	}
	key, err := sealed.NewDataKey(uint32(version)) //nolint:gosec // the version counts keys of one workspace
	if err != nil {
		return sealed.DataKey{}, err
	}
	wrapped, err := k.install.WrapDataKey(workspaceID.Bytes, key)
	if err != nil {
		return sealed.DataKey{}, err
	}
	if err := q.InsertActiveWorkspaceSecretKey(ctx, dbsqlc.InsertActiveWorkspaceSecretKeyParams{Version: version, SealedKey: wrapped}); err != nil {
		return sealed.DataKey{}, err
	}
	k.remember(ctx, key)
	k.setActive(ctx, key)
	return key, nil
}

func (k *Keyring) remember(ctx context.Context, key sealed.DataKey) {
	k.mu.Lock()
	k.keys[cacheKey{workspace: workspaceOf(ctx), version: key.Version()}] = key
	k.mu.Unlock()
}

func (k *Keyring) setActive(ctx context.Context, key sealed.DataKey) {
	k.mu.Lock()
	k.active[workspaceOf(ctx)] = key
	k.mu.Unlock()
}

func (k *Keyring) byVersion(ctx context.Context, version uint32) (sealed.DataKey, bool, error) {
	at := cacheKey{workspace: workspaceOf(ctx), version: version}
	k.mu.Lock()
	key, cached := k.keys[at]
	k.mu.Unlock()
	if cached {
		return key, true, nil
	}
	row, err := k.db.Queries().GetWorkspaceSecretKey(ctx, int32(version)) //nolint:gosec // VersionOf bounds it to 31 bits
	if errors.Is(err, pgx.ErrNoRows) {
		return sealed.DataKey{}, false, nil
	}
	if err != nil {
		return sealed.DataKey{}, false, fmt.Errorf("%w: %w", sealed.ErrKeyLookup, err)
	}
	key, err = k.unwrap(row.WorkspaceID, row.Version, row.SealedKey)
	if err != nil {
		return sealed.DataKey{}, false, nil
	}
	k.remember(ctx, key)
	return key, true, nil
}

func (k *Keyring) unwrap(workspaceID pgtype.UUID, version int32, wrapped []byte) (sealed.DataKey, error) {
	key, err := k.install.UnwrapDataKey(workspaceID.Bytes, uint32(version), wrapped) //nolint:gosec // the column is checked positive
	if err != nil {
		return sealed.DataKey{}, fmt.Errorf("open the workspace's secret key with OBSERVEBASE_SECRET_KEY: %w", err)
	}
	return key, nil
}

func (k *Keyring) forget(ctx context.Context) {
	w := workspaceOf(ctx)
	k.mu.Lock()
	defer k.mu.Unlock()
	delete(k.active, w)
	for at := range k.keys {
		if at.workspace == w {
			delete(k.keys, at)
		}
	}
}

func workspaceOf(ctx context.Context) uuid.UUID {
	w, _ := workspace.From(ctx)
	return w.ID
}
