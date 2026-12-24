package db_test

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgtype"

	"github.com/observebase/observebase/internal/db"
	"github.com/observebase/observebase/internal/db/dbsqlc"
	"github.com/observebase/observebase/internal/db/dbtest"
)

func oauthHash(seed byte) []byte {
	out := make([]byte, 32)
	for i := range out {
		out[i] = seed
	}
	return out
}

func inAnHour() pgtype.Timestamptz {
	return pgtype.Timestamptz{Time: time.Now().Add(time.Hour), Valid: true}
}

func grantIn(ctx context.Context, q *dbsqlc.Queries, client string, user pgtype.UUID) (dbsqlc.CreateOAuthGrantRow, error) {
	return q.CreateOAuthGrant(ctx, dbsqlc.CreateOAuthGrantParams{ClientID: client, UserID: user, Resource: "https://observebase.example/mcp", ExpiresAt: inAnHour()})
}

func TestOAuthOfTwoWorkspacesStaysApart(t *testing.T) {
	t.Parallel()
	raw := dbtest.New(t)
	w := seedTwoWorkspaces(t, raw, raw.DB)
	q := raw.Queries()
	scoped := db.ScopedPool(w.d)
	client := rawScalar[string](t, raw, `INSERT INTO oauth_clients (name, redirect_uris) VALUES ('Cursor', ARRAY['https://a.example/cb']) RETURNING id`)

	grantA, err := grantIn(w.a, q, client, w.user)
	if err != nil {
		t.Fatal(err)
	}
	grantB, err := grantIn(w.b, q, client, w.user)
	if err != nil {
		t.Fatalf("the same client and user hold a live grant in each workspace: %v", err)
	}
	if _, err := grantIn(w.a, q, client, w.user); sqlState(err) != "23505" {
		t.Errorf("a second live grant for the same client and user in one workspace = %v, want a unique violation", err)
	}
	if got := rawScalar[string](t, raw, `SELECT workspace_id::text FROM oauth_grants WHERE id = $1`, grantB.ID); got != w.bID {
		t.Errorf("a grant made in workspace B landed in %s", got)
	}
	if n := w.countIn(w.a, t, `SELECT count(*) FROM oauth_grants`); n != 1 {
		t.Errorf("workspace A sees %d grants, want its own 1", n)
	}
	if tag, err := scoped.Exec(w.a, `UPDATE oauth_grants SET mode = 'propose' WHERE id = $1`, grantB.ID); err != nil || tag.RowsAffected() != 0 {
		t.Errorf("workspace A updated workspace B's grant: %v, %v", tag, err)
	}
	if tag, err := scoped.Exec(w.a, `DELETE FROM oauth_grants WHERE id = $1`, grantB.ID); err != nil || tag.RowsAffected() != 0 {
		t.Errorf("workspace A deleted workspace B's grant: %v, %v", tag, err)
	}

	if err := q.CreateOAuthToken(w.b, dbsqlc.CreateOAuthTokenParams{TokenHash: oauthHash(1), GrantID: grantB.ID, Kind: "access", ExpiresAt: inAnHour()}); err != nil {
		t.Fatal(err)
	}
	if got := rawScalar[string](t, raw, `SELECT workspace_id::text FROM oauth_tokens WHERE token_hash = $1`, oauthHash(1)); got != w.bID {
		t.Errorf("a token made in workspace B landed in %s", got)
	}
	if n := w.countIn(w.a, t, `SELECT count(*) FROM oauth_tokens`); n != 0 {
		t.Errorf("workspace A sees %d tokens of workspace B", n)
	}
	if _, err := q.GetOAuthAccess(w.a, oauthHash(1)); err == nil {
		t.Error("workspace A resolves workspace B's access token")
	}
	if _, err := q.GetOAuthAccess(w.b, oauthHash(1)); err != nil {
		t.Errorf("workspace B resolves its own access token: %v", err)
	}

	refused := func(what string, err error) {
		t.Helper()
		if sqlState(err) != foreignKeyViolation {
			t.Errorf("%s = %v, want a foreign key refusal", what, err)
		}
	}
	refused("a token of workspace A on workspace B's grant", q.CreateOAuthToken(w.a, dbsqlc.CreateOAuthTokenParams{TokenHash: oauthHash(2), GrantID: grantB.ID, Kind: "access", ExpiresAt: inAnHour()}))
	if err := q.CreateOAuthToken(w.a, dbsqlc.CreateOAuthTokenParams{TokenHash: oauthHash(3), GrantID: grantA.ID, Kind: "access", ExpiresAt: inAnHour()}); err != nil {
		t.Errorf("a token of workspace A on its own grant: %v", err)
	}

	codeHash := oauthHash(20)
	if err := q.CreateOAuthCode(w.a, dbsqlc.CreateOAuthCodeParams{CodeHash: codeHash, ClientID: client, UserID: w.user, RedirectUri: "https://a.example/cb", CodeChallenge: "c", Resource: "r", ExpiresAt: inAnHour()}); err != nil {
		t.Fatal(err)
	}
	if _, err := q.GetOAuthCode(w.b, codeHash); err == nil {
		t.Error("workspace B reads workspace A's code")
	}
	_, err = scoped.Exec(w.a, `UPDATE oauth_codes SET used_at = now(), grant_id = $1 WHERE code_hash = $2`, grantB.ID, codeHash)
	refused("a code of workspace A used for workspace B's grant", err)
	if _, err := scoped.Exec(w.a, `UPDATE oauth_codes SET used_at = now(), grant_id = $1 WHERE code_hash = $2`, grantA.ID, codeHash); err != nil {
		t.Errorf("a code of workspace A used for its own grant: %v", err)
	}

	if tag, err := scoped.Exec(w.b, `DELETE FROM oauth_grants WHERE id = $1`, grantB.ID); err != nil || tag.RowsAffected() != 1 {
		t.Fatalf("workspace B deleted %v of its grants, %v", tag, err)
	}
	if n := rawScalar[int](t, raw, `SELECT count(*)::int FROM oauth_tokens WHERE workspace_id = $1`, w.bID); n != 0 {
		t.Errorf("deleting the grant left %d of its tokens", n)
	}
	if n := rawScalar[int](t, raw, `SELECT count(*)::int FROM oauth_grants WHERE id = $1`, grantA.ID); n != 1 {
		t.Errorf("workspace B deleting its grant removed workspace A's: %d left", n)
	}
	if !enforced(t, w.d) {
		t.Error("row security reads as not enforced")
	}
}

func TestOAuthClientsAreSharedByEveryWorkspace(t *testing.T) {
	t.Parallel()
	raw := dbtest.New(t)
	w := seedTwoWorkspaces(t, raw, raw.DB)
	q := raw.Queries()
	made, err := q.CreateOAuthClient(w.a, dbsqlc.CreateOAuthClientParams{Name: pgtype.Text{String: "Cursor", Valid: true}, RedirectUris: []string{"https://a.example/cb"}, MaxUnused: 10})
	if err != nil {
		t.Fatal(err)
	}
	if got, err := q.GetOAuthClient(w.b, made.ID); err != nil || got.ID != made.ID {
		t.Errorf("workspace B reads a client registered from workspace A as %v, %v", got.ID, err)
	}
	if _, err := grantIn(w.b, q, made.ID, w.user); err != nil {
		t.Errorf("workspace B grants to a client registered from workspace A: %v", err)
	}
}

func TestAPendingOAuthRequestIsReadFromEveryWorkspace(t *testing.T) {
	t.Parallel()
	raw := dbtest.New(t)
	w := seedTwoWorkspaces(t, raw, raw.DB)
	q := raw.Queries()
	client := rawScalar[string](t, raw, `INSERT INTO oauth_clients (name, redirect_uris) VALUES ('Cursor', ARRAY['https://a.example/cb']) RETURNING id`)
	request, err := q.CreateOAuthRequest(w.b, dbsqlc.CreateOAuthRequestParams{
		ClientID: client, RedirectUri: "https://a.example/cb", CodeChallenge: strings.Repeat("a", 43), Resource: "r", ExpiresAt: inAnHour(), BrowserHash: oauthHash(4), MaxOutstanding: 10,
	})
	if err != nil {
		t.Fatal(err)
	}
	if got, err := q.GetOAuthRequest(w.a, request); err != nil || got.Resource != "r" {
		t.Errorf("workspace A reads a request made from workspace B as %q, %v", got.Resource, err)
	}
}
