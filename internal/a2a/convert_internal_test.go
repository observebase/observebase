package a2a

import (
	"bytes"
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"sync/atomic"
	"testing"

	wire "github.com/a2aproject/a2a-go/v2/a2a"
	"golang.org/x/oauth2"

	"github.com/observebase/observebase/internal/egress"
)

func TestAgentErrorsBecomeOursWithoutTheAgentsText(t *testing.T) {
	t.Parallel()
	hostErr := &egress.HostError{Host: "a.example", Err: egress.ErrBlockedAddress}
	cases := []struct {
		in   error
		want error
	}{
		{nil, nil},
		{context.Canceled, context.Canceled},
		{&url.Error{Op: "Post", URL: "https://a.example/rpc", Err: context.Canceled}, context.Canceled},
		{&url.Error{Op: "Post", URL: "https://a.example/rpc", Err: &net.OpError{Op: "dial", Net: "tcp", Err: errors.New("connection refused")}}, ErrUnreachable},
		{&url.Error{Op: "Post", URL: "https://a.example/rpc", Err: &statusError{status: 503}}, ErrUnreachable},
		{fmt.Errorf("decode: %w", io.ErrUnexpectedEOF), ErrUnreachable},
		{fmt.Errorf("decode: %w", ErrTooLarge), ErrTooLarge},
		{errors.Join(ErrUnreachable, &statusError{status: 502}), ErrUnreachable},
		{fmt.Errorf("send: %w", context.DeadlineExceeded), context.DeadlineExceeded},
		{wire.NewError(wire.ErrUnauthenticated, "secret detail"), ErrUnauthenticated},
		{wire.NewError(wire.ErrUnauthorized, "secret detail"), ErrUnauthenticated},
		{wire.NewError(wire.ErrTaskNotFound, "secret detail"), ErrTaskNotFound},
		{wire.NewError(wire.ErrTaskNotCancelable, "x"), ErrNotCancelable},
		{wire.NewError(wire.ErrPushNotificationNotSupported, "x"), ErrPushNotSupported},
		{wire.NewError(wire.ErrUnsupportedOperation, "x"), ErrUnsupported},
		{wire.NewError(wire.ErrMethodNotFound, "x"), ErrUnsupported},
		{wire.NewError(wire.ErrServerError, "secret detail"), ErrFailed},
		{errors.New("decode: secret detail"), ErrFailed},
		{fmt.Errorf("send: %w", hostErr), ErrUnreachable},
		{fmt.Errorf("send: %w", egress.ErrNotAllowed), egress.ErrNotAllowed},
		{ErrUnauthenticated, ErrUnauthenticated},
	}
	for _, tc := range cases {
		got := classify(tc.in)
		if !errors.Is(got, tc.want) {
			t.Errorf("%v: got %v, want %v", tc.in, got, tc.want)
		}
		if got != nil && (strings.Contains(got.Error(), "secret detail") || strings.Contains(got.Error(), "https://")) {
			t.Errorf("%v: kept the agent's text: %v", tc.in, got)
		}
	}
	if got := classify(fmt.Errorf("send: %w", hostErr)); !errors.Is(got, egress.ErrBlockedAddress) {
		t.Errorf("host error lost: %v", got)
	}
}

func TestOnlyAFailureBeforeTheRequestWasWrittenIsNotSent(t *testing.T) {
	t.Parallel()
	post := func(err error) error { return &url.Error{Op: "Post", URL: "https://a.example/rpc", Err: err} }
	for _, tc := range []struct {
		name string
		in   error
		sent bool
	}{
		{"a refused dial", post(&net.OpError{Op: "dial", Net: "tcp", Err: errors.New("connection refused")}), false},
		{"an address the egress refuses", fmt.Errorf("send: %w", &egress.HostError{Host: "a.example", Err: egress.ErrBlockedAddress}), false},
		{"a certificate that cannot be verified", post(&tls.CertificateVerificationError{Err: errors.New("unknown authority")}), false},
		{"a server that is not speaking TLS", post(tls.RecordHeaderError{Msg: "not a TLS handshake"}), false},
		{"a gateway error", post(&statusError{status: 502}), true},
		{"a body cut off", fmt.Errorf("decode: %w", io.ErrUnexpectedEOF), true},
		{"a connection reset while reading", post(&net.OpError{Op: "read", Net: "tcp", Err: errors.New("connection reset by peer")}), true},
		{"a connection broken while writing", post(&net.OpError{Op: "write", Net: "tcp", Err: errors.New("broken pipe")}), true},
	} {
		got := classify(tc.in)
		if !errors.Is(got, ErrUnreachable) || errors.Is(got, ErrNotSent) == tc.sent {
			t.Errorf("%s: %v, unreachable %v, not sent %v; want unreachable and not sent %v", tc.name, got, errors.Is(got, ErrUnreachable), errors.Is(got, ErrNotSent), !tc.sent)
		}
	}
}

func TestOnlyARefusedClientIsUnauthenticatedWhenATokenFails(t *testing.T) {
	t.Parallel()
	retrieve := func(status int, code string) error {
		return fmt.Errorf("oauth2: %w", &oauth2.RetrieveError{Response: &http.Response{StatusCode: status}, ErrorCode: code})
	}
	for name, tc := range map[string]struct {
		in     error
		want   error
		status int
	}{
		"400":                      {retrieve(http.StatusBadRequest, ""), ErrUnauthenticated, 0},
		"401":                      {retrieve(http.StatusUnauthorized, ""), ErrUnauthenticated, 0},
		"403 invalid_grant":        {retrieve(http.StatusForbidden, "invalid_grant"), ErrUnauthenticated, 0},
		"200 invalid_client":       {retrieve(http.StatusOK, "invalid_client"), ErrUnauthenticated, 0},
		"403 without a code":       {retrieve(http.StatusForbidden, ""), ErrUnreachable, http.StatusForbidden},
		"429":                      {retrieve(http.StatusTooManyRequests, ""), ErrUnreachable, http.StatusTooManyRequests},
		"5xx from the tripper":     {&url.Error{Op: "Post", URL: "https://t.example/token", Err: &statusError{status: 503}}, ErrUnreachable, 503},
		"egress refusal":           {fmt.Errorf("post: %w", &egress.HostError{Host: "a", Err: egress.ErrNotAllowed}), egress.ErrNotAllowed, 0},
		"a bad token response":     {errors.New("oauth2: server response missing access_token"), ErrUnreachable, 0},
		"a canceled call":          {&url.Error{Op: "Post", URL: "https://t.example/token", Err: context.Canceled}, context.Canceled, 0},
		"a connection that failed": {&url.Error{Op: "Post", URL: "https://t.example/token", Err: &net.OpError{Op: "dial", Net: "tcp", Err: errors.New("connection refused")}}, ErrUnreachable, 0},
	} {
		got := tokenError(tc.in)
		if !errors.Is(got, tc.want) {
			t.Errorf("%s: got %v, want %v", name, got, tc.want)
		}
		var status *statusError
		if tc.status != 0 && (!errors.As(got, &status) || status.status != tc.status) {
			t.Errorf("%s: status lost in %v", name, got)
		}
		if strings.Contains(got.Error(), "https://") {
			t.Errorf("%s: the token URL leaked: %v", name, got)
		}
	}
}

func TestTheTokenIsFetchedOnceWithTheCallersContext(t *testing.T) {
	t.Parallel()
	var hits atomic.Int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		hits.Add(1)
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"access_token":"tok","token_type":"Bearer","expires_in":3600}`))
	}))
	t.Cleanup(srv.Close)
	h := tokens(srv.URL, Auth{ClientID: "c", Secret: "s"}, bounded{next: http.DefaultTransport})
	canceled, cancel := context.WithCancel(t.Context())
	cancel()
	if _, _, err := h.value(canceled); !errors.Is(err, context.Canceled) || err.Error() != context.Canceled.Error() {
		t.Fatalf("canceled fetch: %v", err)
	}
	for range 2 {
		name, value, err := h.value(t.Context())
		if err != nil || name != "Authorization" || value != "Bearer tok" {
			t.Fatalf("got %s %s %v", name, value, err)
		}
	}
	if hits.Load() != 1 {
		t.Fatalf("token fetched %d times", hits.Load())
	}
}

type staticTrip struct {
	status      int
	contentType string
	body        []byte
	closed      *bool
}

func (s staticTrip) RoundTrip(*http.Request) (*http.Response, error) {
	return &http.Response{StatusCode: s.status, Header: http.Header{"Content-Type": {s.contentType}}, Body: closer{Reader: bytes.NewReader(s.body), closed: s.closed}}, nil
}

type closer struct {
	io.Reader
	closed *bool
}

func (c closer) Close() error {
	if c.closed != nil {
		*c.closed = true
	}
	return nil
}

func TestABodyPastFourMiBIsRefusedButAStreamIsNot(t *testing.T) {
	t.Parallel()
	read := func(trip staticTrip) ([]byte, error) {
		req := httptest.NewRequestWithContext(t.Context(), http.MethodPost, "https://a.example/rpc", nil)
		resp, err := bounded{next: trip}.RoundTrip(req)
		if err != nil {
			return nil, err
		}
		defer func() { _ = resp.Body.Close() }()
		return io.ReadAll(resp.Body)
	}
	exact := bytes.Repeat([]byte(" "), maxBodyBytes)
	if got, err := read(staticTrip{status: 200, contentType: "application/json", body: exact}); err != nil || len(got) != maxBodyBytes {
		t.Fatalf("at the cap: %d %v", len(got), err)
	}
	if _, err := read(staticTrip{status: 200, contentType: "application/json", body: append(exact, ' ')}); !errors.Is(err, ErrTooLarge) {
		t.Fatalf("past the cap: %v", err)
	}
	if got, err := read(staticTrip{status: 200, contentType: "text/event-stream; charset=utf-8", body: append(exact, exact...)}); err != nil || len(got) != 2*maxBodyBytes {
		t.Fatalf("stream: %d %v", len(got), err)
	}
	closed := false
	if _, err := read(staticTrip{status: 502, contentType: "text/html", body: []byte("bad gateway"), closed: &closed}); !errors.Is(classify(err), ErrUnreachable) || !closed {
		t.Fatalf("5xx: %v, closed %v", err, closed)
	}
	if got, err := read(staticTrip{status: 404, contentType: "application/json", body: []byte("{}")}); err != nil || string(got) != "{}" {
		t.Fatalf("4xx: %s %v", got, err)
	}
}

func TestAMessageReplyIsACompletedTask(t *testing.T) {
	t.Parallel()
	reply := &wire.Message{ID: "m", ContextID: "c1", Role: wire.MessageRoleAgent, Parts: wire.ContentParts{wire.NewTextPart("hello"), nil, wire.NewDataPart(map[string]any{"a": 1})}}
	task := replyTask(reply)
	if task.State != StateCompleted || task.ContextID != "c1" || task.Message != "hello" {
		t.Fatalf("task %+v", task)
	}
	if ev := eventOf(reply); ev.State != StateCompleted || ev.Message != "hello" {
		t.Fatalf("event %+v", ev)
	}
	if ev := eventOf(nil); ev.State != StateUnknown {
		t.Fatalf("nil event %+v", ev)
	}
	if got := stateOf("TASK_STATE_SOMETHING_NEW"); got != StateUnknown {
		t.Fatalf("state %s", got)
	}
	withNil := taskOf(&wire.Task{ID: "t", Artifacts: []*wire.Artifact{nil, {Parts: wire.ContentParts{wire.NewDataPart(1)}}}})
	if len(withNil.Artifacts) != 0 || withNil.Message != "" {
		t.Fatalf("task %+v", withNil)
	}
}
