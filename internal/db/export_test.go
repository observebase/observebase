package db

import (
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/observebase/observebase/internal/db/dbsqlc"
)

const (
	FirstFoldedVersion = firstFoldedVersion
	LastFoldedVersion  = lastFoldedVersion
)

func ScopedPool(d *DB) dbsqlc.DBTX {
	return scopedPool{d: d}
}

func BarePool(d *DB) *pgxpool.Pool {
	return d.pool
}
