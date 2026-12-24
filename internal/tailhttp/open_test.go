package tailhttp

import (
	"context"
	"net"
	"net/http/httptest"
	"testing"

	"github.com/observebase/observebase/internal/datasource"
)

func TestATailStopsCountingAsOpenHoweverItEnds(t *testing.T) {
	t.Parallel()
	e := newEnv(t, false)
	ada := e.user("Ada", "viewer")
	requests, cutRequests := context.WithCancel(context.Background())
	srv := httptest.NewUnstartedServer(e.srv.Config.Handler)
	srv.Config.BaseContext = func(net.Listener) context.Context { return requests }
	srv.Start()
	t.Cleanup(srv.Close)
	e.srv = srv
	released := func(how string) {
		t.Helper()
		eventually(t, "the tail ended by "+how+" to be released", func() bool { return e.h.Open() == 0 })
	}

	s := e.open(ada, "script", params("query", "gone"))
	s.nextNamed("ready")
	if got := e.h.Open(); got != 1 {
		t.Fatalf("open tails = %d, want 1", got)
	}
	s.cancel()
	released("the client leaving")

	e.script.plan("fails", step{}, step{err: datasource.Errorf(datasource.ErrForbiddenQuery, "index is off limits")})
	s = e.open(ada, "script", params("query", "fails"))
	s.nextNamed("error")
	s.ended()
	released("an upstream error")

	s = e.open(ada, "script", params("query", "stopped"))
	s.nextNamed("ready")
	cutRequests()
	s.ended()
	released("the server shutting down")
}
