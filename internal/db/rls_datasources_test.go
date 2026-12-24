package db_test

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/observebase/observebase/internal/db/dbsqlc"
	"github.com/observebase/observebase/internal/db/dbtest"
	"github.com/observebase/observebase/internal/workspace"
)

func datasourceIn(ctx context.Context, t *testing.T, q *dbsqlc.Queries, uid string) dbsqlc.Datasource {
	t.Helper()
	row, err := q.InsertDatasource(ctx, dbsqlc.InsertDatasourceParams{ID: pgUUID(t, uuid.NewString()), Uid: uid, Type: "loki", Name: uid, Audience: "everyone", Config: []byte(`{}`), SecretNames: []string{}})
	if err != nil {
		t.Fatalf("insert datasource %s: %v", uid, err)
	}
	return row
}

func TestDatasourcesAndOutboundDomainsOfTwoWorkspacesStayApart(t *testing.T) {
	t.Parallel()
	raw := dbtest.New(t)
	w := seedTwoWorkspaces(t, raw, raw.DB)
	q := raw.Queries()

	dsA := datasourceIn(w.a, t, q, "prom")
	dsB := datasourceIn(w.b, t, q, "prom")
	if dsA.ID == dsB.ID {
		t.Fatal("one datasource answers to both workspaces")
	}
	if got := rawScalar[string](t, raw, `SELECT workspace_id::text FROM datasources WHERE id = $1`, dsB.ID); got != w.bID {
		t.Errorf("a datasource created in workspace B landed in %s", got)
	}
	if _, err := q.InsertDatasource(w.b, dbsqlc.InsertDatasourceParams{ID: pgUUID(t, uuid.NewString()), Uid: "prom", Type: "loki", Name: "again", Audience: "everyone", Config: []byte(`{}`), SecretNames: []string{}}); err == nil {
		t.Error("a uid repeated inside one workspace was created again")
	}
	if got, err := q.GetDatasource(w.a, "prom"); err != nil || got.ID != dsA.ID {
		t.Errorf("workspace A reads uid prom as %v, %v, want its own", got.ID, err)
	}
	if rows, err := q.ListDatasources(w.b); err != nil || len(rows) != 1 || rows[0].ID != dsB.ID {
		t.Errorf("workspace B lists %d datasources, %v, want its own one", len(rows), err)
	}
	if n, err := q.CountDatasources(w.a); err != nil || n != 1 {
		t.Errorf("workspace A counts %d datasources, %v, want 1", n, err)
	}
	onlyB := datasourceIn(w.b, t, q, "only-b")
	if n, err := q.DeleteDatasource(w.a, "only-b"); err != nil || n != 0 {
		t.Errorf("workspace A deleted %d of workspace B's datasources, %v", n, err)
	}

	for _, ctx := range []context.Context{w.a, w.b} {
		if _, err := q.InsertOutboundDomain(ctx, dbsqlc.InsertOutboundDomainParams{Domain: "example.com", CreatedByName: "Ada"}); err != nil {
			t.Fatalf("both workspaces may allow one domain: %v", err)
		}
	}
	if got := rawScalar[int](t, raw, `SELECT count(*)::int FROM outbound_domains WHERE domain = 'example.com' AND workspace_id IN ($1, $2)`, w.aID, w.bID); got != 2 {
		t.Errorf("the domain is allowed in %d workspaces, want 2", got)
	}
	if n, err := q.DeleteOutboundDomain(w.a, "example.com"); err != nil || n != 1 {
		t.Errorf("workspace A deleted %d domains, %v, want its own 1", n, err)
	}
	if n, err := q.CountOutboundDomains(w.b); err != nil || n != 1 {
		t.Errorf("workspace B counts %d domains after A deleted its own, %v, want 1", n, err)
	}

	seq, err := activityOn(w.b, q, dashboardIn(w.b, t, q, folderIn(w.b, t, q, "Ops").ID, w.user, "Board").ID, w.user)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := q.InsertAccessRequest(w.b, dbsqlc.InsertAccessRequestParams{ID: pgUUID(t, uuid.NewString()), DatasourceID: onlyB.ID, RequesterKind: "user", RequesterID: w.user, RequesterName: "Ada", Granters: []pgtype.UUID{}, ActivitySeq: seq}); err != nil {
		t.Fatal(err)
	}
	if got := rawScalar[string](t, raw, `SELECT workspace_id::text FROM access_requests WHERE target_id = $1`, onlyB.ID); got != w.bID {
		t.Errorf("an access request made in workspace B landed in %s", got)
	}
	if _, err := q.LockDatasourceForAccessRequest(w.a, "only-b"); !errors.Is(err, pgx.ErrNoRows) {
		t.Errorf("workspace A locking workspace B's datasource for a request = %v, want no rows", err)
	}
	if rows, err := q.ListOpenDatasourceAccessRequests(w.a, dbsqlc.ListOpenDatasourceAccessRequestsParams{Uid: "only-b", RowLimit: 10}); err != nil || len(rows) != 0 {
		t.Errorf("workspace A lists %d of workspace B's datasource requests, %v", len(rows), err)
	}
}

func TestTheLimitLocksOfTwoWorkspacesDoNotQueueOnEachOther(t *testing.T) {
	t.Parallel()
	raw := dbtest.New(t)
	w := seedTwoWorkspaces(t, raw, raw.DB)
	for name, lock := range map[string]func(ctx context.Context, q *dbsqlc.Queries) error{
		"datasources:count": func(ctx context.Context, q *dbsqlc.Queries) error {
			return q.LockDatasourceCount(ctx, workspace.LockKey(ctx, "datasources:count"))
		},
		"outbound_domains": func(ctx context.Context, q *dbsqlc.Queries) error {
			return q.LockOutboundDomains(ctx, workspace.LockKey(ctx, "outbound_domains"))
		},
	} {
		t.Run(name, func(t *testing.T) {
			held := make(chan struct{})
			release := make(chan struct{})
			done := make(chan error, 1)
			go func() {
				done <- raw.InTx(w.a, func(q *dbsqlc.Queries) error {
					if err := lock(w.a, q); err != nil {
						return err
					}
					close(held)
					<-release
					return nil
				})
			}()
			<-held
			defer func() {
				close(release)
				if err := <-done; err != nil {
					t.Error(err)
				}
			}()
			ctx, cancel := context.WithTimeout(w.b, 5*time.Second)
			defer cancel()
			if err := raw.InTx(ctx, func(q *dbsqlc.Queries) error { return lock(ctx, q) }); err != nil {
				t.Errorf("workspace B waited on workspace A's %s lock: %v", name, err)
			}
		})
	}
}
