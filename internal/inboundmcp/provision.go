package inboundmcp

import (
	"context"
	"fmt"

	"github.com/observebase/observebase/internal/config"
	"github.com/observebase/observebase/internal/db/dbsqlc"
)

func (s *Service) Provision(ctx context.Context, entries []config.MCPSource) error {
	return s.db.InTx(ctx, func(q *dbsqlc.Queries) error {
		if err := lockCount(ctx, q); err != nil {
			return err
		}
		rows, err := listSources(ctx, q, dbsqlc.ListMCPSourcesParams{})
		if err != nil {
			return err
		}
		wanted := make(map[string]bool, len(entries))
		for _, e := range entries {
			wanted[e.UID] = true
		}
		stored := make(map[string]sourceRow, len(rows))
		count := len(rows)
		for _, r := range rows {
			if r.Provisioned && !wanted[r.UID] {
				if _, err := q.DeleteMCPSource(ctx, r.UID); err != nil {
					return err
				}
				if err := recordDeleted(ctx, q, r); err != nil {
					return err
				}
				count--
				continue
			}
			stored[r.UID] = r
		}
		for _, e := range entries {
			created, err := s.provisionOne(ctx, q, e, stored[e.UID], count)
			if err != nil {
				return fmt.Errorf("MCP source %q: %w", e.UID, err)
			}
			if created {
				count++
			}
		}
		return nil
	})
}

func (s *Service) provisionOne(ctx context.Context, q *dbsqlc.Queries, e config.MCPSource, row sourceRow, count int) (bool, error) {
	in := Input{UID: e.UID, Name: e.Name, Description: e.Description, URL: e.URL, Audience: e.Audience, SecretHeader: e.SecretHeader, Secret: e.Secret.Reveal(), AllowPrivate: e.AllowPrivate}.normalized()
	host, err := in.check()
	if err != nil {
		return false, err
	}
	switch {
	case row.ID.Valid && !row.Provisioned:
		return false, ErrUIDTaken
	case !row.ID.Valid:
		return true, s.provisionNew(ctx, q, in, host, count)
	}
	return false, s.provisionExisting(ctx, q, in, host, row)
}

func (s *Service) provisionNew(ctx context.Context, q *dbsqlc.Queries, in Input, host string, count int) error {
	if count >= MaxSources {
		return ErrTooMany
	}
	id := newID()
	params := dbsqlc.InsertMCPSourceParams{ID: id, Uid: in.UID, Name: in.Name, Description: text(in.Description), Url: in.URL, Audience: string(in.Audience), SecretHeader: text(in.SecretHeader), Provisioned: true, AllowPrivate: in.AllowPrivate}
	if in.Secret != "" {
		var err error
		if params.Secret, err = s.seal(ctx, id, in.Secret); err != nil {
			return err
		}
	}
	row, err := insertSource(ctx, q, params)
	if err != nil {
		return err
	}
	return recordCreated(ctx, q, row, host)
}

func (s *Service) provisionExisting(ctx context.Context, q *dbsqlc.Queries, in Input, host string, row sourceRow) error {
	current, _, err := s.open(ctx, row)
	if err != nil {
		return err
	}
	credentials := current.Reveal() != in.Secret || row.SecretHeader.String != in.SecretHeader
	next := revision{host: host, credentials: credentials, params: dbsqlc.UpdateMCPSourceParams{
		Uid: row.UID, Name: in.Name, Description: text(in.Description), Url: in.URL, Audience: string(in.Audience), SecretHeader: text(in.SecretHeader), Secret: row.Secret, Provisioned: true, AllowPrivate: in.AllowPrivate,
	}}
	if credentials {
		next.params.Secret = nil
		if in.Secret != "" {
			var err error
			if next.params.Secret, err = s.seal(ctx, row.ID, in.Secret); err != nil {
				return err
			}
		}
	}
	if !credentials && sameEntry(in, row) {
		return nil
	}
	next.params.ResetCheck = in.URL != row.URL || credentials || in.AllowPrivate != row.AllowPrivate
	updated, err := updateSource(ctx, q, next.params)
	if err != nil {
		return err
	}
	if in.URL != row.URL {
		if err := q.DeleteMCPSourceTools(ctx, row.ID); err != nil {
			return err
		}
	}
	return recordUpdated(ctx, q, row, updated, next, hostOfURL(row.URL))
}

func sameEntry(in Input, row sourceRow) bool {
	return in.Name == row.Name && in.Description == row.Description.String && in.URL == row.URL &&
		string(in.Audience) == row.Audience && in.AllowPrivate == row.AllowPrivate && row.Provisioned
}
