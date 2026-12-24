package db_test

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/observebase/observebase/internal/db"
	"github.com/observebase/observebase/internal/db/dbsqlc"
	"github.com/observebase/observebase/internal/db/dbtest"
	"github.com/observebase/observebase/internal/workspace"
)

func mcpSourceIn(ctx context.Context, t *testing.T, q *dbsqlc.Queries, uid string) dbsqlc.Datasource {
	t.Helper()
	row, err := q.InsertMCPSource(ctx, dbsqlc.InsertMCPSourceParams{ID: pgUUID(t, uuid.NewString()), Uid: uid, Name: uid, Url: "https://tools.example/mcp", Audience: "admins"})
	if err != nil {
		t.Fatalf("insert MCP source %s: %v", uid, err)
	}
	return row
}

func mcpToolIn(ctx context.Context, d *db.DB, source pgtype.UUID, name string) error {
	_, err := db.ScopedPool(d).Exec(ctx, `INSERT INTO mcp_source_tools (datasource_id, name, state, description, input_schema, hash) VALUES ($1, $2, 'offered', 'd', '{}', $3)`, source, name, strings.Repeat("a", 64))
	return err
}

func webhookIn(ctx context.Context, t *testing.T, q *dbsqlc.Queries, owner pgtype.UUID, name string) dbsqlc.Webhook {
	t.Helper()
	row, err := q.InsertWebhook(ctx, dbsqlc.InsertWebhookParams{ID: pgUUID(t, uuid.NewString()), Name: name, Url: "https://hooks.example.com/a", Format: "generic", SecretCiphertext: []byte("sealed"), EventTypes: []string{"run.succeeded"}, OwnerKind: "user", OwnerID: owner, CursorXid: pgtype.Uint64{Uint64: 1, Valid: true}})
	if err != nil {
		t.Fatalf("insert webhook %s: %v", name, err)
	}
	return row
}

func deliveryIn(ctx context.Context, q *dbsqlc.Queries, webhook pgtype.UUID, id string) error {
	_, err := q.InsertWebhookDelivery(ctx, dbsqlc.InsertWebhookDeliveryParams{WebhookID: webhook, DeliveryID: id, EventType: "webhook.test", Outcome: "delivered", StatusCode: pgtype.Int4{Int32: 200, Valid: true}})
	return err
}

func TestSourcesAndTheirToolsOfTwoWorkspacesStayApart(t *testing.T) {
	t.Parallel()
	raw := dbtest.New(t)
	w := seedTwoWorkspaces(t, raw, raw.DB)
	q := raw.Queries()

	srcA := mcpSourceIn(w.a, t, q, "code")
	srcB := mcpSourceIn(w.b, t, q, "code")
	if srcA.ID == srcB.ID {
		t.Fatal("one source answers to both workspaces")
	}
	if got := rawScalar[string](t, raw, `SELECT workspace_id::text FROM datasources WHERE id = $1`, srcB.ID); got != w.bID {
		t.Errorf("a source created in workspace B landed in %s", got)
	}
	if _, err := q.InsertMCPSource(w.b, dbsqlc.InsertMCPSourceParams{ID: pgUUID(t, uuid.NewString()), Uid: "code", Name: "again", Url: "https://tools.example/mcp", Audience: "admins"}); err == nil {
		t.Error("a uid repeated inside one workspace was created again")
	}
	if got, err := q.GetMCPSource(w.a, "code"); err != nil || got.ID != srcA.ID {
		t.Errorf("workspace A reads uid code as %v, %v, want its own", got.ID, err)
	}
	if rows, err := q.ListMCPSources(w.b, dbsqlc.ListMCPSourcesParams{}); err != nil || len(rows) != 1 || rows[0].ID != srcB.ID {
		t.Errorf("workspace B lists %d sources, %v, want its own one", len(rows), err)
	}

	if err := mcpToolIn(w.b, raw.DB, srcB.ID, "echo"); err != nil {
		t.Fatal(err)
	}
	if got := rawScalar[string](t, raw, `SELECT workspace_id::text FROM mcp_source_tools WHERE datasource_id = $1`, srcB.ID); got != w.bID {
		t.Errorf("a tool of workspace B's source landed in %s", got)
	}
	if err := mcpToolIn(w.a, raw.DB, srcB.ID, "other"); sqlState(err) != foreignKeyViolation {
		t.Errorf("workspace A offering a tool on workspace B's source = %v, want a foreign key refusal", err)
	}
	if tools, err := q.ListMCPSourceTools(w.a, srcB.ID); err != nil || len(tools) != 0 {
		t.Errorf("workspace A lists %d tools of workspace B's source, %v", len(tools), err)
	}
	if n, err := q.DeleteMCPSource(w.a, "other"); err != nil || n != 0 {
		t.Errorf("workspace A deleted %d sources by a uid it does not have, %v", n, err)
	}
	if n, err := q.DeleteMCPSource(w.b, "code"); err != nil || n != 1 {
		t.Fatalf("workspace B deleted %d sources, %v", n, err)
	}
	if n := rawScalar[int](t, raw, `SELECT count(*)::int FROM mcp_source_tools WHERE datasource_id = $1`, srcB.ID); n != 0 {
		t.Errorf("deleting a source left %d tools", n)
	}
}

func TestGrafanaConnectionsAndTheirSyncsOfTwoWorkspacesStayApart(t *testing.T) {
	t.Parallel()
	raw := dbtest.New(t)
	w := seedTwoWorkspaces(t, raw, raw.DB)
	q := raw.Queries()
	connect := func(ctx context.Context) dbsqlc.Datasource {
		row, err := q.InsertGrafanaConnection(ctx, dbsqlc.InsertGrafanaConnectionParams{ID: pgUUID(t, uuid.NewString()), Name: "Grafana", Url: "https://grafana.example.com", TokenCiphertext: []byte("sealed"), CreatedBy: w.user})
		if err != nil {
			t.Fatalf("insert connection: %v", err)
		}
		return row
	}
	sync := func(ctx context.Context, connection pgtype.UUID) (dbsqlc.GrafanaSync, error) {
		return q.InsertGrafanaSync(ctx, dbsqlc.InsertGrafanaSyncParams{DatasourceID: connection, ToState: "running", Request: []byte(`{}`), StartedByKind: "user", StartedByID: w.user, InstanceID: "test", LeaseSeconds: 30})
	}
	connA, connB := connect(w.a), connect(w.b)
	if connA.ID == connB.ID {
		t.Fatal("one connection answers to both workspaces")
	}
	if rows, err := q.ListGrafanaConnections(w.a, dbsqlc.ListGrafanaConnectionsParams{}); err != nil || len(rows) != 1 || rows[0].ID != connA.ID {
		t.Errorf("workspace A lists %d connections, %v, want its own one", len(rows), err)
	}

	if _, err := sync(w.a, connB.ID); sqlState(err) != foreignKeyViolation {
		t.Errorf("workspace A syncing workspace B's connection = %v, want a foreign key refusal", err)
	}
	syncB, err := sync(w.b, connB.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got := rawScalar[string](t, raw, `SELECT workspace_id::text FROM grafana_syncs WHERE id = $1`, syncB.ID); got != w.bID {
		t.Errorf("a sync started in workspace B landed in %s", got)
	}
	item := dbsqlc.AppendGrafanaSyncItemsParams{ID: syncB.ID, Items: []byte(`[{"uid":"dash","title":"Dash","outcome":"imported","unverified_panels":0,"placeholder_panels":0}]`)}
	if n, err := q.AppendGrafanaSyncItems(w.b, item); err != nil || n != 1 {
		t.Fatalf("workspace B records %d items, %v", n, err)
	}
	item.Items = []byte(`[{"uid":"other","title":"Other","outcome":"imported","unverified_panels":0,"placeholder_panels":0}]`)
	if n, err := q.AppendGrafanaSyncItems(w.a, item); err != nil || n != 0 {
		t.Errorf("workspace A recording an item on workspace B's sync changed %d rows, %v, want none", n, err)
	}
	if uids, err := q.ListGrafanaSyncItemUIDs(w.a, syncB.ID); err != nil || len(uids) != 0 {
		t.Errorf("workspace A lists %d items of workspace B's sync, %v", len(uids), err)
	}
	if got := rawScalar[string](t, raw, `SELECT done::text || ' ' || jsonb_array_length(items)::text FROM grafana_syncs WHERE id = $1`, syncB.ID); got != "1 1" {
		t.Errorf("workspace B's sync holds done and items %q, want only its own item", got)
	}
	raw.Exec(t, `DELETE FROM datasources WHERE id = $1`, connB.ID)
	if n := rawScalar[int](t, raw, `SELECT count(*)::int FROM grafana_syncs WHERE workspace_id = $1`, w.bID); n != 0 {
		t.Errorf("deleting a connection left %d syncs", n)
	}
}

func TestWebhooksAndTheirDeliveriesOfTwoWorkspacesStayApart(t *testing.T) {
	t.Parallel()
	raw := dbtest.New(t)
	w := seedTwoWorkspaces(t, raw, raw.DB)
	q := raw.Queries()

	hookA := webhookIn(w.a, t, q, w.user, "Ops")
	hookB := webhookIn(w.b, t, q, w.user, "Ops")
	if got := rawScalar[string](t, raw, `SELECT workspace_id::text FROM webhooks WHERE id = $1`, hookB.ID); got != w.bID {
		t.Errorf("a webhook created in workspace B landed in %s", got)
	}
	if rows, err := q.ListWebhooks(w.a, dbsqlc.ListWebhooksParams{}); err != nil || len(rows) != 1 || rows[0].ID != hookA.ID {
		t.Errorf("workspace A lists %d webhooks, %v, want its own one", len(rows), err)
	}
	if err := deliveryIn(w.b, q, hookB.ID, "d1"); err != nil {
		t.Fatal(err)
	}
	if got := rawScalar[string](t, raw, `SELECT workspace_id::text FROM webhook_deliveries WHERE webhook_id = $1`, hookB.ID); got != w.bID {
		t.Errorf("a delivery of workspace B's webhook landed in %s", got)
	}
	if err := deliveryIn(w.a, q, hookB.ID, "d2"); sqlState(err) != foreignKeyViolation {
		t.Errorf("workspace A delivering for workspace B's webhook = %v, want a foreign key refusal", err)
	}
	raw.Exec(t, `DELETE FROM webhooks WHERE id = $1`, hookB.ID)
	if n := rawScalar[int](t, raw, `SELECT count(*)::int FROM webhook_deliveries WHERE workspace_id = $1`, w.bID); n != 0 {
		t.Errorf("deleting a webhook left %d deliveries", n)
	}
}

func TestTheSourceAndWebhookLocksOfTwoWorkspacesDoNotQueueOnEachOther(t *testing.T) {
	t.Parallel()
	raw := dbtest.New(t)
	w := seedTwoWorkspaces(t, raw, raw.DB)
	for name, lock := range map[string]func(ctx context.Context, q *dbsqlc.Queries) error{
		"webhooks": func(ctx context.Context, q *dbsqlc.Queries) error {
			return q.LockWebhooks(ctx, workspace.LockKey(ctx, "webhooks"))
		},
		"mcp_sources:count": func(ctx context.Context, q *dbsqlc.Queries) error {
			return q.LockMCPSourceCount(ctx, workspace.LockKey(ctx, "mcp_sources:count"))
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
