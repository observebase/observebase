package cli

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync"
	"testing"
	"time"
)

const watchedID = "0190a0a0-0000-7000-8000-0000000000e1"

type runServer struct {
	mu      sync.Mutex
	state   string
	broken  bool
	reads   int
	streams int
	stream  func(w http.ResponseWriter, r *http.Request, opened int)
}

func (s *runServer) set(change func()) {
	s.mu.Lock()
	defer s.mu.Unlock()
	change()
}

func (s *runServer) counts() (reads, streams int) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.reads, s.streams
}

func (s *runServer) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	if strings.HasSuffix(r.URL.Path, "/events") {
		s.mu.Lock()
		s.streams++
		opened := s.streams
		s.mu.Unlock()
		s.stream(w, r, opened)
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.reads++
	if s.broken {
		http.Error(w, `{"error":"down","code":"internal"}`, http.StatusInternalServerError)
		return
	}
	_, _ = fmt.Fprintf(w, `{"request":{"id":%q,"state":%q}}`, watchedID, s.state)
}

func send(w http.ResponseWriter, frames string) {
	w.Header().Set("Content-Type", "text/event-stream")
	_, _ = io.WriteString(w, frames)
	_ = http.NewResponseController(w).Flush()
}

func waitForRun(t *testing.T, s *runServer, timeout time.Duration, every pace) (agentRequest, error) {
	t.Helper()
	srv := httptest.NewServer(s)
	t.Cleanup(srv.Close)
	base, err := url.Parse(srv.URL)
	if err != nil {
		t.Fatal(err)
	}
	c := &client{root: base, base: base, http: srv.Client()}
	out := &output{out: io.Discard, err: io.Discard, quiet: true}
	_, req, err := poll(context.Background(), c, newRequestProgress(c, out, watchedID), watchedID, timeout, every)
	return req, err
}

const readyFrame = "retry: 3000\n\nevent: ready\ndata: {}\n\n"

func TestAWaitReadsTheRunWhenItsStreamSaysSoAndEndsWithIt(t *testing.T) {
	t.Parallel()
	s := &runServer{state: "running"}
	s.stream = func(w http.ResponseWriter, _ *http.Request, _ int) {
		send(w, readyFrame+": ping\n\nevent: run.text\ndata: {}\n\nevent: run.changed\ndata: {}\n\n")
		s.set(func() { s.state = "succeeded" })
		send(w, "event: run.ended\ndata: {}\n\n")
	}
	req, err := waitForRun(t, s, time.Minute, pace{poll: time.Hour, streaming: time.Hour, reopen: time.Hour, maxReopen: time.Hour})
	if reads, streams := s.counts(); err != nil || req.State != runSucceeded || reads != 2 || streams != 1 {
		t.Errorf("state %q after %d reads and %d streams, %v; want one read at each end", req.State, reads, streams, err)
	}
}

func TestAnEndedRunOpensNoStream(t *testing.T) {
	t.Parallel()
	s := &runServer{state: "failed", stream: func(http.ResponseWriter, *http.Request, int) {}}
	if req, err := waitForRun(t, s, time.Minute, runPace); err != nil || req.State != "failed" || s.streams != 0 {
		t.Errorf("state %q with %d streams, %v", req.State, s.streams, err)
	}
}

func TestAWaitPollsWhenTheStreamIsNotServed(t *testing.T) {
	t.Parallel()
	for name, tc := range map[string]struct {
		stream  func(http.ResponseWriter, *http.Request, int)
		reopens bool
	}{
		"an older server": {stream: func(w http.ResponseWriter, _ *http.Request, _ int) { http.NotFound(w, nil) }},
		"another page":    {stream: func(w http.ResponseWriter, _ *http.Request, _ int) { _, _ = io.WriteString(w, "<html>\n\n</html>") }, reopens: true},
		"no free stream":  {stream: func(w http.ResponseWriter, _ *http.Request, _ int) { w.WriteHeader(http.StatusTooManyRequests) }, reopens: true},
		"cut by a proxy":  {stream: func(w http.ResponseWriter, _ *http.Request, _ int) { send(w, readyFrame) }, reopens: true},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			s := &runServer{state: "running"}
			s.stream = func(w http.ResponseWriter, r *http.Request, opened int) {
				tc.stream(w, r, opened)
				if opened == 2 || !tc.reopens {
					s.set(func() { s.state = "succeeded" })
				}
			}
			req, err := waitForRun(t, s, time.Minute, pace{poll: 5 * time.Millisecond, streaming: time.Hour, reopen: 10 * time.Millisecond, maxReopen: 10 * time.Millisecond})
			if err != nil || req.State != runSucceeded {
				t.Errorf("state %q, %v", req.State, err)
			}
			if _, streams := s.counts(); !tc.reopens && streams != 1 {
				t.Errorf("asked for the stream %d times, want once", streams)
			}
		})
	}
}

func TestAWaitStillReadsTheRunNowAndThenWhileItsStreamIsQuiet(t *testing.T) {
	t.Parallel()
	s := &runServer{state: "running"}
	s.stream = func(w http.ResponseWriter, r *http.Request, _ int) {
		send(w, readyFrame)
		s.set(func() { s.state = "succeeded" })
		<-r.Context().Done()
	}
	req, err := waitForRun(t, s, time.Minute, pace{poll: time.Millisecond, streaming: 20 * time.Millisecond, reopen: time.Hour, maxReopen: time.Hour})
	if err != nil || req.State != runSucceeded {
		t.Errorf("state %q, %v", req.State, err)
	}
}

func TestAWaitWithALiveStreamGivesUpAfterThreeFailedReadsOrItsTimeout(t *testing.T) {
	t.Parallel()
	every := pace{poll: time.Millisecond, streaming: time.Hour, reopen: time.Hour, maxReopen: time.Hour}
	s := &runServer{state: "running"}
	s.stream = func(w http.ResponseWriter, r *http.Request, _ int) {
		s.set(func() { s.broken = true })
		send(w, readyFrame)
		<-r.Context().Done()
	}
	if _, err := waitForRun(t, s, time.Minute, every); err == nil || !strings.Contains(err.Error(), "the run may still be running: observebase status "+watchedID) {
		t.Errorf("err = %v", err)
	}
	quiet := &runServer{state: "running", stream: func(w http.ResponseWriter, r *http.Request, _ int) {
		send(w, readyFrame)
		<-r.Context().Done()
	}}
	if _, err := waitForRun(t, quiet, 200*time.Millisecond, every); err == nil || !strings.Contains(err.Error(), "gave up after 200ms") {
		t.Errorf("err = %v", err)
	}
}
