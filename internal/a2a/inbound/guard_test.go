package inbound

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/google/uuid"

	"github.com/observebase/observebase/internal/auth"
	"github.com/observebase/observebase/internal/workspace"
)

type fakeCallers struct {
	callers map[string]Caller
	takes   map[string]bool
	err     error
	asked   []string
}

func (f *fakeCallers) Authenticate(_ context.Context, header string) (Caller, bool, error) {
	if f.err != nil {
		return Caller{}, false, f.err
	}
	c, ok := f.callers[header]
	return c, ok, nil
}

func (f *fakeCallers) TakesTasks(_ context.Context, id string) (bool, error) {
	f.asked = append(f.asked, id)
	return f.takes[id], nil
}

type seen struct {
	principal auth.Principal
	workspace workspace.Workspace
	called    bool
}

func guarded(t *testing.T, callers *fakeCallers) (http.Handler, *seen) {
	t.Helper()
	got := &seen{}
	next := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		got.called = true
		got.principal, _ = auth.FromContext(r.Context())
		got.workspace, _ = workspace.From(r.Context())
		w.WriteHeader(http.StatusNoContent)
	})
	return Guard(next, callers, slog.New(slog.DiscardHandler)), got
}

func send(ctx context.Context, h http.Handler, header string) *httptest.ResponseRecorder {
	r := httptest.NewRequestWithContext(ctx, http.MethodPost, "/a2a", nil)
	if header != "" {
		r.Header.Set("Authorization", header)
	}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, r)
	return rec
}

func TestOnlyAKeyWithTheSwitchOrAnOAuthCallerReachesTheTasks(t *testing.T) {
	payments := workspace.Workspace{ID: uuid.MustParse("0b2b8e4c-7d43-4c6e-9d1f-3c1f2a6c1a01")}
	key := auth.Principal{Kind: auth.KindServiceAccount, ID: "sa-1", Name: "Incident bot", Role: auth.RoleEditor}
	off := auth.Principal{Kind: auth.KindServiceAccount, ID: "sa-2", Name: "Reports", Role: auth.RoleEditor}
	user := auth.Principal{Kind: auth.KindUser, ID: "u-1", Name: "Ed", Role: auth.RoleEditor}
	callers := &fakeCallers{
		callers: map[string]Caller{
			"Bearer on":    {Principal: key},
			"Bearer off":   {Principal: off},
			"Bearer oauth": {Principal: user, Workspace: &payments, OAuth: true},
			"Bearer user":  {Principal: user},
		},
		takes: map[string]bool{"sa-1": true},
	}
	h, got := guarded(t, callers)
	cases := []struct {
		header string
		status int
		code   string
	}{
		{"", http.StatusUnauthorized, codeUnauthenticated},
		{"Bearer nobody", http.StatusUnauthorized, codeUnauthenticated},
		{"Bearer user", http.StatusUnauthorized, codeUnauthenticated},
		{"Bearer off", http.StatusForbidden, codeNotAllowed},
		{"Bearer on", http.StatusNoContent, ""},
		{"Bearer oauth", http.StatusNoContent, ""},
	}
	for _, tc := range cases {
		*got = seen{}
		rec := send(t.Context(), h, tc.header)
		if rec.Code != tc.status {
			t.Errorf("%q = %d %s, want %d", tc.header, rec.Code, rec.Body, tc.status)
		}
		if tc.code != "" && !containsCode(rec, tc.code) {
			t.Errorf("%q answered %s, want code %s", tc.header, rec.Body, tc.code)
		}
		if got.called != (tc.status == http.StatusNoContent) {
			t.Errorf("%q reached the tasks = %v", tc.header, got.called)
		}
	}
	if len(callers.asked) != 2 || callers.asked[0] != "sa-2" || callers.asked[1] != "sa-1" {
		t.Errorf("the switch was read for %v, want only the two keys", callers.asked)
	}
	send(t.Context(), h, "Bearer oauth")
	if got.principal.ID != user.ID || got.workspace != payments {
		t.Errorf("an OAuth caller reached the tasks as %+v in %+v", got.principal, got.workspace)
	}
	if rec := send(t.Context(), h, ""); rec.Header().Get("WWW-Authenticate") == "" {
		t.Error("a missing credential gets no WWW-Authenticate challenge")
	}
}

func TestACallerOfAnotherWorkspaceThanThePathIsRefused(t *testing.T) {
	payments := workspace.Workspace{ID: uuid.MustParse("0b2b8e4c-7d43-4c6e-9d1f-3c1f2a6c1a01")}
	search := workspace.Workspace{ID: uuid.MustParse("0b2b8e4c-7d43-4c6e-9d1f-3c1f2a6c1a02")}
	user := auth.Principal{Kind: auth.KindUser, ID: "u-1", Name: "Ed", Role: auth.RoleEditor}
	h, got := guarded(t, &fakeCallers{callers: map[string]Caller{"Bearer oauth": {Principal: user, Workspace: &payments, OAuth: true}}})
	named := workspace.WithNamed(t.Context(), workspace.Name{Slug: "search", Workspace: search})
	if rec := send(named, h, "Bearer oauth"); rec.Code != http.StatusUnauthorized || got.called {
		t.Errorf("a caller of payments on search's path = %d, reached %v", rec.Code, got.called)
	}
}

func TestAFailedLookupIsAnInternalError(t *testing.T) {
	h, got := guarded(t, &fakeCallers{err: errors.New("database down")})
	if rec := send(t.Context(), h, "Bearer on"); rec.Code != http.StatusInternalServerError || got.called {
		t.Errorf("a failed lookup = %d, reached %v", rec.Code, got.called)
	}
}

func containsCode(rec *httptest.ResponseRecorder, code string) bool {
	return rec.Header().Get("Content-Type") == "application/json" && strings.Contains(rec.Body.String(), `"code":"`+code+`"`)
}

func TestWhileTheAgentIsOffEveryRequestIsNotFound(t *testing.T) {
	on := false
	called := false
	h := WhileOn(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		called = true
		w.WriteHeader(http.StatusNoContent)
	}), func(context.Context) bool { return on })
	rec := send(t.Context(), h, "")
	if rec.Code != http.StatusNotFound || !strings.Contains(rec.Body.String(), `"code":"agent_off"`) || called {
		t.Fatalf("off: %d %s called %v", rec.Code, rec.Body, called)
	}
	on = true
	if rec := send(t.Context(), h, ""); rec.Code != http.StatusNoContent || !called {
		t.Fatalf("on: %d called %v", rec.Code, called)
	}
}
