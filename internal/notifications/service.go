package notifications

import (
	"context"
	"log/slog"

	"github.com/observebase/observebase/internal/db"
	"github.com/observebase/observebase/internal/egress"
	"github.com/observebase/observebase/internal/sealed"
)

type Deps struct {
	DB      *db.DB
	Domains egress.Allowlist
	Private egress.PrivateTargets
	Key     sealed.Sealer
	Logger  *slog.Logger
}

type Service struct {
	db       *db.DB
	domains  egress.Allowlist
	mayReach func(context.Context, string, egress.Saving) (bool, error)
	key      sealed.Sealer
	logger   *slog.Logger
}

func NewService(d Deps) *Service {
	return &Service{db: d.DB, domains: d.Domains, mayReach: d.Private.Grant, key: sealed.OrUnset(d.Key), logger: d.Logger}
}
