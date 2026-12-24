package users

import (
	"context"

	"github.com/observebase/observebase/internal/db"
)

type Usage struct{ db *db.DB }

func NewUsage(database *db.DB) Usage {
	return Usage{db: database}
}

func (u Usage) ActiveAccounts(ctx context.Context) (int, error) {
	n, err := u.db.Queries().CountActiveAccounts(ctx)
	return int(n), err
}
