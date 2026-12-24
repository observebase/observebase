package contract

import (
	"net/http"
	"strings"

	"github.com/observebase/observebase/internal/opaquetoken"
)

const defaultWorkspace = "00000000-0000-0000-0000-000000000001"

type user struct {
	id, name, email string
	cookie          string
}

func (s *stack) query(sql string, args ...any) []map[string]any {
	s.t.Helper()
	rows, err := s.db.SQLDB(s.t).QueryContext(s.t.Context(), sql, args...)
	if err != nil {
		s.t.Fatalf("%s: %v", sql, err)
	}
	defer func() { _ = rows.Close() }()
	cols, err := rows.Columns()
	if err != nil {
		s.t.Fatal(err)
	}
	var out []map[string]any
	for rows.Next() {
		vals := make([]any, len(cols))
		ptrs := make([]any, len(cols))
		for i := range vals {
			ptrs[i] = &vals[i]
		}
		if err := rows.Scan(ptrs...); err != nil {
			s.t.Fatal(err)
		}
		row := map[string]any{}
		for i, c := range cols {
			if b, ok := vals[i].([]byte); ok {
				row[c] = string(b)
			} else {
				row[c] = vals[i]
			}
		}
		out = append(out, row)
	}
	if err := rows.Err(); err != nil {
		s.t.Fatal(err)
	}
	return out
}

func (s *stack) one(sql string, args ...any) any {
	s.t.Helper()
	rows := s.query(sql, args...)
	if len(rows) != 1 || len(rows[0]) != 1 {
		s.t.Fatalf("%s = %v, want one value", sql, rows)
	}
	for _, v := range rows[0] {
		return v
	}
	return nil
}

func (s *stack) exec(sql string, args ...any) {
	s.t.Helper()
	s.db.Exec(s.t, sql, args...)
}

func (s *stack) member(name, role string) user {
	s.t.Helper()
	email := strings.ToLower(name) + "@" + emailDomain
	id, _ := s.one(`INSERT INTO users (oidc_issuer, oidc_subject, email, name) VALUES ('http://idp.invalid', $1, $2, $3)
		ON CONFLICT (oidc_issuer, oidc_subject) DO UPDATE SET name = EXCLUDED.name RETURNING id::text`, email, email, name).(string)
	s.exec(`INSERT INTO workspace_members (workspace_id, user_id, role) VALUES ($1, $2, $3)
		ON CONFLICT (workspace_id, user_id) DO UPDATE SET role = EXCLUDED.role`, defaultWorkspace, id, role)
	return s.signIn(email)
}

func (s *stack) superuser(name string) user {
	s.t.Helper()
	u := s.member(name, "admin")
	s.exec(`UPDATE users SET install_admin_source = 'manual' WHERE id = $1`, u.id)
	return u
}

func (s *stack) signIn(email string) user {
	s.t.Helper()
	row := s.query(`SELECT id::text AS id, name FROM users WHERE email = $1`, email)
	if len(row) != 1 {
		s.t.Fatalf("no user %s", email)
	}
	token, _, err := opaquetoken.New("obs_")
	if err != nil {
		s.t.Fatal(err)
	}
	s.exec(`INSERT INTO sessions (token_hash, user_id, expires_at) VALUES ($1, $2, now() + interval '1 day')`, opaquetoken.Hash(token), row[0]["id"])
	return user{id: row[0]["id"].(string), name: row[0]["name"].(string), email: email, cookie: token}
}

func (p user) header(s *stack) http.Header {
	h := http.Header{}
	h.Set("Cookie", "observebase_session="+p.cookie)
	h.Set("Origin", s.base)
	return h
}

func (s *stack) as(p user, method, path string, body any) reply {
	s.t.Helper()
	return s.send(method, "/api/v1"+path, body, p.header(s))
}

func (s *stack) want(p user, method, path string, body any, status int) map[string]any {
	s.t.Helper()
	r := s.as(p, method, path, body)
	if r.status != status {
		s.t.Fatalf("%s %s as %s = %s, want %d", method, path, p.name, statusText(r), status)
	}
	return r.json(s.t)
}

func (s *stack) oauthToken(p user, client string) (grantID, token string) {
	s.t.Helper()
	clientID := s.one(`INSERT INTO oauth_clients (name, redirect_uris) VALUES ($1, ARRAY['http://127.0.0.1/cb']) RETURNING id::text`, client).(string)
	grantID = s.one(`INSERT INTO oauth_grants (workspace_id, client_id, user_id, resource, expires_at, mode) VALUES ($1, $2, $3, $4, now() + interval '1 day', 'direct') RETURNING id::text`,
		defaultWorkspace, clientID, p.id, s.base+"/mcp").(string)
	return grantID, s.accessToken(grantID)
}

func (s *stack) accessToken(grantID string) string {
	s.t.Helper()
	token, _, err := opaquetoken.New("oba_")
	if err != nil {
		s.t.Fatal(err)
	}
	s.exec(`INSERT INTO oauth_tokens (workspace_id, token_hash, grant_id, kind, expires_at) VALUES ($1, $2, $3, 'access', now() + interval '1 hour')`, defaultWorkspace, opaquetoken.Hash(token), grantID)
	return token
}
