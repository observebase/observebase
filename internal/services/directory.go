package services

import (
	"context"
	"log/slog"

	"github.com/observebase/observebase/internal/datasource"
	"github.com/observebase/observebase/internal/db"
	"github.com/observebase/observebase/internal/queryproxy"
)

type Datasources interface {
	Visible(ctx context.Context) []datasource.Instance
}

type Runner interface {
	Services(ctx context.Context, req queryproxy.ServicesRequest) (queryproxy.Services, error)
	AcquireUpstreamBounded(ctx context.Context, datasourceUID string) (release func(), err error)
}

type Directory struct {
	db      *db.DB
	sources Datasources
	runner  Runner
	logger  *slog.Logger
}

func New(database *db.DB, sources Datasources, runner Runner, logger *slog.Logger) *Directory {
	return &Directory{db: database, sources: sources, runner: runner, logger: logger}
}
