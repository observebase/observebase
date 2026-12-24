package loginstates

import (
	"bytes"
	"context"
	"errors"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgtype"

	"github.com/observebase/observebase/internal/db/dbsqlc"
	"github.com/observebase/observebase/internal/db/dbtest"
)

func TestMain(m *testing.M) {
	os.Exit(dbtest.Main(m))
}

var someone = pgtype.UUID{Bytes: [16]byte{1}, Valid: true}

func hash(b byte) []byte { return bytes.Repeat([]byte{b}, 32) }

func TestADraftNeedsWhatItsKindStores(t *testing.T) {
	t.Parallel()
	challenge := strings.Repeat("a", 43)
	oauth := Draft{Kind: KindOAuth, ClientID: "c", RedirectURI: "https://a.example/cb", CodeChallenge: challenge, BrowserHash: hash(1), State: "s"}
	cli := Draft{Kind: KindCLI, UserID: someone, RedirectURI: "http://127.0.0.1:1/cb", CodeChallenge: challenge, BrowserHash: hash(1), State: "s"}
	cases := []struct {
		name  string
		draft Draft
		ok    bool
	}{
		{"an oidc state", Draft{Kind: KindOIDC, StateHash: hash(1)}, true},
		{"an oidc state with a short hash", Draft{Kind: KindOIDC, StateHash: []byte("short")}, false},
		{"a sign-in link", Draft{Kind: KindLink, StateHash: hash(1)}, true},
		{"a sign-in link with a short hash", Draft{Kind: KindLink, StateHash: []byte("short")}, false},
		{"an oauth request", oauth, true},
		{"an oauth request without state", func() Draft { d := oauth; d.State = ""; return d }(), true},
		{"an oauth request without a client", func() Draft { d := oauth; d.ClientID = ""; return d }(), false},
		{"a cli sign-in", cli, true},
		{"a cli sign-in without a user", func() Draft { d := cli; d.UserID = pgtype.UUID{}; return d }(), false},
		{"an unknown kind", Draft{Kind: "saml", StateHash: hash(1)}, false},
		{"an empty redirect", func() Draft { d := oauth; d.RedirectURI = ""; return d }(), false},
		{"a redirect over 2048", func() Draft { d := oauth; d.RedirectURI = strings.Repeat("a", 2049); return d }(), false},
		{"a redirect of 2048", func() Draft { d := oauth; d.RedirectURI = strings.Repeat("a", 2048); return d }(), true},
		{"a short challenge", func() Draft { d := oauth; d.CodeChallenge = "abc"; return d }(), false},
		{"a challenge with a bad character", func() Draft { d := oauth; d.CodeChallenge = strings.Repeat("+", 43); return d }(), false},
		{"a short browser hash", func() Draft { d := cli; d.BrowserHash = hash(1)[:31]; return d }(), false},
		{"a state over 1024", func() Draft { d := oauth; d.State = strings.Repeat("s", 1025); return d }(), false},
	}
	for _, tc := range cases {
		err := tc.draft.Check()
		if tc.ok && err != nil {
			t.Errorf("%s: %v", tc.name, err)
		}
		if !tc.ok && !errors.Is(err, ErrInvalid) {
			t.Errorf("%s: err = %v, want ErrInvalid", tc.name, err)
		}
	}
}

func TestAnExpiredStateNeverCountsAgainstAKindsLimit(t *testing.T) {
	t.Parallel()
	d := dbtest.New(t)
	d.Exec(t, `INSERT INTO login_states (kind, state_hash, data, expires_at) VALUES ('oidc', $1, '{}', now() - interval '1 minute')`, hash(1))
	d.Exec(t, `INSERT INTO oauth_clients (id, name, redirect_uris) VALUES ('c', 'Agent', ARRAY['https://a.example/cb'])`)
	d.Exec(t, `INSERT INTO login_states (kind, client_id, redirect_uri, code_challenge, browser_hash, data, expires_at) VALUES ('oauth', 'c', 'https://a.example/cb', $1, $2, '{"resource": "r"}', now() + interval '1 minute')`, strings.Repeat("a", 43), hash(2))
	q := d.Queries()
	create := func(b byte) int64 {
		n, err := q.CreateLoginState(t.Context(), dbsqlc.CreateLoginStateParams{
			StateHash: hash(b), Nonce: "n", CodeVerifier: "v", ReturnTo: "/",
			ExpiresAt:      pgtype.Timestamptz{Time: time.Now().Add(time.Minute), Valid: true},
			MaxOutstanding: 1,
		})
		if err != nil {
			t.Fatal(err)
		}
		return n
	}
	if n := create(3); n != 1 {
		t.Errorf("a new state with only an expired one and another kind stored %d rows, want 1", n)
	}
	if n := create(4); n != 0 {
		t.Errorf("a second live state stored %d rows over a limit of 1", n)
	}
}

func TestThePruneJobRemovesOnlyExpiredStatesOfEveryKind(t *testing.T) {
	t.Parallel()
	d := dbtest.New(t)
	d.Exec(t, `INSERT INTO oauth_clients (id, name, redirect_uris) VALUES ('c', 'Agent', ARRAY['https://a.example/cb'])`)
	d.Exec(t, `INSERT INTO users (oidc_issuer, oidc_subject, email, name) VALUES ('test', 'ada', 'ada@example.com', 'Ada')`)
	for _, age := range []string{"- interval '1 minute'", "+ interval '1 minute'"} {
		d.Exec(t, `INSERT INTO login_states (kind, state_hash, data, expires_at) VALUES ('oidc', sha256(gen_random_uuid()::text::bytea), '{}', now() `+age+`)`)
		d.Exec(t, `INSERT INTO login_states (kind, state_hash, expires_at) VALUES ('link', sha256(gen_random_uuid()::text::bytea), now() `+age+`)`)
		d.Exec(t, `INSERT INTO login_states (kind, client_id, redirect_uri, code_challenge, browser_hash, data, expires_at) VALUES ('oauth', 'c', 'https://a.example/cb', $1, sha256(gen_random_uuid()::text::bytea), '{"resource": "r"}', now() `+age+`)`, strings.Repeat("a", 43))
		d.Exec(t, `INSERT INTO login_states (kind, user_id, redirect_uri, code_challenge, browser_hash, data, expires_at) SELECT 'cli', id, 'http://127.0.0.1:1/cb', $1, sha256(gen_random_uuid()::text::bytea), '{"state": "s"}', now() `+age+` FROM users`, strings.Repeat("a", 43))
	}
	if err := PruneJob(d.DB)(t.Context()); err != nil {
		t.Fatal(err)
	}
	var kept string
	err := d.SQLDB(t).QueryRowContext(t.Context(), `SELECT string_agg(kind, ',' ORDER BY kind) FROM login_states WHERE expires_at > now()`).Scan(&kept)
	if err != nil || kept != "cli,link,oauth,oidc" {
		t.Errorf("live states = %q, %v", kept, err)
	}
	var total int
	if err := d.SQLDB(t).QueryRowContext(t.Context(), `SELECT count(*) FROM login_states`).Scan(&total); err != nil || total != 4 {
		t.Errorf("states left = %d, %v", total, err)
	}
	canceled, cancel := context.WithCancel(t.Context())
	cancel()
	if err := PruneJob(d.DB)(canceled); err == nil {
		t.Error("a canceled prune answered no error")
	}
}
