package secretkeys

import (
	"context"
	"fmt"

	"github.com/jackc/pgx/v5/pgtype"

	"github.com/observebase/observebase/internal/datasource"
	"github.com/observebase/observebase/internal/db/dbsqlc"
	"github.com/observebase/observebase/internal/sealed"
)

type Resealed struct {
	Datasources        int `json:"datasources"`
	MCPSources         int `json:"mcp_sources"`
	GrafanaConnections int `json:"grafana_connections"`
	Webhooks           int `json:"webhooks"`
	ModelProviders     int `json:"model_providers"`
	A2AAgents          int `json:"a2a_agents"`
	A2APushConfigs     int `json:"a2a_push_configs"`
	MailServers        int `json:"mail_servers"`
	Unreadable         int `json:"unreadable"`
}

type Rotation struct {
	Version  uint32   `json:"version"`
	Resealed Resealed `json:"resealed"`
}

type stored struct {
	id    pgtype.UUID
	value []byte
}

type column struct {
	purpose string
	count   func(*Resealed) *int
	list    func(context.Context, *dbsqlc.Queries) ([]stored, error)
	write   func(context.Context, *dbsqlc.Queries, pgtype.UUID, []byte) error
}

func datasourceColumn(kind string, count func(*Resealed) *int) column {
	return column{
		purpose: sealed.DatasourcePurpose(kind),
		count:   count,
		list: func(ctx context.Context, q *dbsqlc.Queries) ([]stored, error) {
			rows, err := q.ListSealedDatasourceSecrets(ctx, kind)
			out := make([]stored, len(rows))
			for i, r := range rows {
				out[i] = stored{r.ID, r.Secrets}
			}
			return out, err
		},
		write: func(ctx context.Context, q *dbsqlc.Queries, id pgtype.UUID, value []byte) error {
			return q.ResealDatasourceSecrets(ctx, dbsqlc.ResealDatasourceSecretsParams{ID: id, Secrets: value})
		},
	}
}

var columns = []column{
	datasourceColumn(datasource.KindQuery, func(r *Resealed) *int { return &r.Datasources }),
	datasourceColumn(datasource.KindImport, func(r *Resealed) *int { return &r.GrafanaConnections }),
	datasourceColumn(datasource.KindTools, func(r *Resealed) *int { return &r.MCPSources }),
	{
		purpose: sealed.PurposeWebhookSecret,
		count:   func(r *Resealed) *int { return &r.Webhooks },
		list: func(ctx context.Context, q *dbsqlc.Queries) ([]stored, error) {
			rows, err := q.ListSealedWebhookSecrets(ctx)
			out := make([]stored, len(rows))
			for i, r := range rows {
				out[i] = stored{r.ID, r.SecretCiphertext}
			}
			return out, err
		},
		write: func(ctx context.Context, q *dbsqlc.Queries, id pgtype.UUID, value []byte) error {
			return q.ResealWebhookSecret(ctx, dbsqlc.ResealWebhookSecretParams{ID: id, SecretCiphertext: value})
		},
	},
	{
		purpose: sealed.PurposeModelProviderKey,
		count:   func(r *Resealed) *int { return &r.ModelProviders },
		list: func(ctx context.Context, q *dbsqlc.Queries) ([]stored, error) {
			rows, err := q.ListSealedModelProviderKeys(ctx)
			out := make([]stored, len(rows))
			for i, r := range rows {
				out[i] = stored{r.ID, r.KeyCiphertext}
			}
			return out, err
		},
		write: func(ctx context.Context, q *dbsqlc.Queries, id pgtype.UUID, value []byte) error {
			return q.ResealModelProviderKey(ctx, dbsqlc.ResealModelProviderKeyParams{ID: id, KeyCiphertext: value})
		},
	},
	{
		purpose: sealed.PurposeMailPassword,
		count:   func(r *Resealed) *int { return &r.MailServers },
		list: func(ctx context.Context, q *dbsqlc.Queries) ([]stored, error) {
			rows, err := q.ListSealedMailPasswords(ctx)
			out := make([]stored, len(rows))
			for i, r := range rows {
				out[i] = stored{r.ID, r.PasswordCiphertext}
			}
			return out, err
		},
		write: func(ctx context.Context, q *dbsqlc.Queries, id pgtype.UUID, value []byte) error {
			return q.ResealMailPassword(ctx, dbsqlc.ResealMailPasswordParams{ID: id, PasswordCiphertext: value})
		},
	},
	{
		purpose: sealed.PurposeA2AAgentSecret,
		count:   func(r *Resealed) *int { return &r.A2AAgents },
		list: func(ctx context.Context, q *dbsqlc.Queries) ([]stored, error) {
			rows, err := q.ListSealedA2AAgentSecrets(ctx)
			out := make([]stored, len(rows))
			for i, r := range rows {
				out[i] = stored{r.ID, r.Secret}
			}
			return out, err
		},
		write: func(ctx context.Context, q *dbsqlc.Queries, id pgtype.UUID, value []byte) error {
			return q.ResealA2AAgentSecret(ctx, dbsqlc.ResealA2AAgentSecretParams{ID: id, Secret: value})
		},
	},
	{
		purpose: sealed.PurposeA2APushConfig,
		count:   func(r *Resealed) *int { return &r.A2APushConfigs },
		list: func(ctx context.Context, q *dbsqlc.Queries) ([]stored, error) {
			rows, err := q.ListSealedA2APushConfigs(ctx)
			out := make([]stored, len(rows))
			for i, r := range rows {
				out[i] = stored{r.ID, r.PushConfig}
			}
			return out, err
		},
		write: func(ctx context.Context, q *dbsqlc.Queries, id pgtype.UUID, value []byte) error {
			return q.ResealA2APushConfig(ctx, dbsqlc.ResealA2APushConfigParams{ID: id, PushConfig: value})
		},
	},
}

func (k *Keyring) Reseal(ctx context.Context) (Resealed, error) {
	var done Resealed
	if !k.Set() {
		return done, nil
	}
	for _, col := range columns {
		if err := k.resealColumn(ctx, col, &done); err != nil {
			return done, err
		}
	}
	return done, nil
}

func (k *Keyring) resealColumn(ctx context.Context, col column, done *Resealed) error {
	var moved, unreadable int
	err := k.db.InTx(ctx, func(q *dbsqlc.Queries) error {
		moved, unreadable = 0, 0
		if err := q.LockWorkspaceSecretKeys(ctx); err != nil {
			return err
		}
		active, err := k.ensureActive(ctx, q)
		if err != nil {
			return err
		}
		rows, err := col.list(ctx, q)
		if err != nil {
			return err
		}
		for _, row := range rows {
			if version, headed := sealed.VersionOf(row.value); headed && version >= active.Version() {
				continue
			}
			plain, err := k.Open(ctx, col.purpose, row.id, row.value)
			if err != nil {
				unreadable++
				continue
			}
			fresh, err := active.Seal(col.purpose, row.id, plain)
			if err != nil {
				return err
			}
			if err := col.write(ctx, q, row.id, fresh); err != nil {
				return err
			}
			moved++
		}
		return nil
	})
	if err != nil {
		return fmt.Errorf("re-seal the stored secrets: %w", err)
	}
	*col.count(done) += moved
	done.Unreadable += unreadable
	return nil
}

func (k *Keyring) Rotate(ctx context.Context) (Rotation, error) {
	if !k.Set() {
		return Rotation{}, sealed.ErrNoKey
	}
	key, err := k.switchActive(ctx)
	if err != nil {
		return Rotation{}, err
	}
	done, err := k.Reseal(context.WithoutCancel(ctx))
	return Rotation{Version: key.Version(), Resealed: done}, err
}

func (k *Keyring) switchActive(ctx context.Context) (sealed.DataKey, error) {
	var key sealed.DataKey
	err := k.db.InTx(ctx, func(q *dbsqlc.Queries) error {
		if err := q.LockWorkspaceSecretKeys(ctx); err != nil {
			return err
		}
		if err := q.RetireActiveWorkspaceSecretKey(ctx); err != nil {
			return err
		}
		var err error
		key, err = k.insertActive(ctx, q)
		return err
	})
	if err != nil {
		return sealed.DataKey{}, fmt.Errorf("rotate the workspace's secret key: %w", err)
	}
	return key, nil
}
