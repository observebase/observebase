package secretkeys

import (
	"context"
	"errors"
	"fmt"

	"github.com/observebase/observebase/internal/sealed"
)

type Unreadable struct {
	UID  string `json:"uid"`
	Kind string `json:"kind"`
}

func (u Unreadable) String() string {
	return fmt.Sprintf("%s (%s)", u.UID, u.Kind)
}

func (k *Keyring) UnreadableDatasourceSecrets(ctx context.Context) ([]Unreadable, error) {
	rows, err := k.db.Queries().ListDatasourceSecretsToCheck(ctx)
	if err != nil {
		return nil, fmt.Errorf("list the sealed datasource secrets: %w", err)
	}
	var unreadable []Unreadable
	for _, row := range rows {
		if _, err := k.Open(ctx, sealed.DatasourcePurpose(row.Kind), row.ID, row.Secrets); err != nil {
			if errors.Is(err, sealed.ErrKeyLookup) {
				return nil, err
			}
			unreadable = append(unreadable, Unreadable{UID: row.Uid, Kind: row.Kind})
		}
	}
	return unreadable, nil
}
