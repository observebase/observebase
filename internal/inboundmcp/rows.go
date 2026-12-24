package inboundmcp

import (
	"context"
	"encoding/json"
	"fmt"

	"github.com/jackc/pgx/v5/pgtype"

	"github.com/observebase/observebase/internal/db/dbsqlc"
)

type sourceRow struct {
	ID           pgtype.UUID
	UID          string
	Name         string
	Description  pgtype.Text
	URL          string
	Audience     string
	SecretHeader pgtype.Text
	Secret       []byte
	Provisioned  bool
	CheckedAt    pgtype.Timestamptz
	Failure      pgtype.Text
	CreatedBy    pgtype.UUID
	CreatedAt    pgtype.Timestamptz
	UpdatedAt    pgtype.Timestamptz
	AllowPrivate bool
	Discoveries  int32
}

type sourceConfig struct {
	URL          string `json:"url"`
	SecretHeader string `json:"secret_header"`
	AllowPrivate bool   `json:"allow_private"`
	Discoveries  int32  `json:"discoveries"`
}

func sourceRowOf(d dbsqlc.Datasource) (sourceRow, error) {
	var c sourceConfig
	if err := json.Unmarshal(d.Config, &c); err != nil {
		return sourceRow{}, fmt.Errorf("read the config of MCP source %q: %w", d.Uid, err)
	}
	row := sourceRow{
		ID: d.ID, UID: d.Uid, Name: d.Name, Description: d.Description, URL: c.URL, Audience: d.Audience,
		SecretHeader: text(c.SecretHeader), Secret: d.Secrets, Provisioned: d.Provisioned, CheckedAt: d.CheckedAt,
		CreatedBy: d.CreatedBy, CreatedAt: d.CreatedAt, UpdatedAt: d.UpdatedAt, AllowPrivate: c.AllowPrivate, Discoveries: c.Discoveries,
	}
	if d.CheckOk.Valid && !d.CheckOk.Bool {
		row.Failure = d.CheckMessage
	}
	return row, nil
}

func sourceRowsOf(list []dbsqlc.Datasource) ([]sourceRow, error) {
	out := make([]sourceRow, len(list))
	for i, d := range list {
		row, err := sourceRowOf(d)
		if err != nil {
			return nil, err
		}
		out[i] = row
	}
	return out, nil
}

func lockSource(ctx context.Context, q *dbsqlc.Queries, uid string) (sourceRow, error) {
	d, err := q.LockMCPSource(ctx, uid)
	if err != nil {
		return sourceRow{}, err
	}
	return sourceRowOf(d)
}

func getSource(ctx context.Context, q *dbsqlc.Queries, uid string) (sourceRow, error) {
	d, err := q.GetMCPSource(ctx, uid)
	if err != nil {
		return sourceRow{}, err
	}
	return sourceRowOf(d)
}

func listSources(ctx context.Context, q *dbsqlc.Queries, window dbsqlc.ListMCPSourcesParams) ([]sourceRow, error) {
	list, err := q.ListMCPSources(ctx, window)
	if err != nil {
		return nil, err
	}
	return sourceRowsOf(list)
}

func insertSource(ctx context.Context, q *dbsqlc.Queries, params dbsqlc.InsertMCPSourceParams) (sourceRow, error) {
	d, err := q.InsertMCPSource(ctx, params)
	if err != nil {
		return sourceRow{}, err
	}
	return sourceRowOf(d)
}

func updateSource(ctx context.Context, q *dbsqlc.Queries, params dbsqlc.UpdateMCPSourceParams) (sourceRow, error) {
	d, err := q.UpdateMCPSource(ctx, params)
	if err != nil {
		return sourceRow{}, err
	}
	return sourceRowOf(d)
}
