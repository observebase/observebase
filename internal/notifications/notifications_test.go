package notifications

import (
	"context"
	"errors"
	"fmt"
	"io"
	"mime/quotedprintable"
	"net/http"
	"net/mail"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/observebase/observebase/internal/egress"
	"github.com/observebase/observebase/internal/logtest"
	"github.com/observebase/observebase/internal/sealed"
	"github.com/observebase/observebase/internal/workspace"
)

func (e *env) user(name string) string {
	e.t.Helper()
	id := uuid.NewString()
	e.d.Exec(e.t, `INSERT INTO users (id, oidc_issuer, oidc_subject, email, name) VALUES ($1, 'https://idp', $2, $2 || '@example.com', $2)`, id, name)
	e.d.Exec(e.t, `INSERT INTO workspace_members (workspace_id, user_id, role) VALUES ($1, $2, 'viewer')`, workspace.DefaultID, id)
	return id
}

func (e *env) group(members ...string) string {
	e.t.Helper()
	id := uuid.NewString()
	e.d.Exec(e.t, `INSERT INTO teams (id, workspace_id, name) VALUES ($1, $2, 'On call')`, id, workspace.DefaultID)
	for _, member := range members {
		e.d.Exec(e.t, `INSERT INTO team_members (workspace_id, team_id, user_id) VALUES ($1, $2, $3)`, workspace.DefaultID, id, member)
	}
	return id
}

func (e *env) notifications() []map[string]any {
	e.t.Helper()
	out := []map[string]any{}
	for _, n := range e.want(http.MethodGet, "/notifications", "", http.StatusOK, "")["notifications"].([]any) {
		out = append(out, n.(map[string]any))
	}
	return out
}

func (e *env) due() {
	e.d.Exec(e.t, `UPDATE notifications SET next_attempt_at = now() WHERE state = 'waiting'`)
}

func TestATestReachesEveryActiveMemberOfAUserGroup(t *testing.T) {
	e := newEnv(t, testKey)
	grace, linus, gone, off := e.user("grace"), e.user("linus"), e.user("gone"), e.user("off")
	e.d.Exec(t, `DELETE FROM workspace_members WHERE user_id = $1`, gone)
	e.d.Exec(t, `UPDATE users SET deactivated_at = now() WHERE id = $1`, off)
	group := e.group(grace, linus, gone, off)
	to := `{"team_id":"` + group + `"}`
	e.want(http.MethodPost, "/notifications/test", to, http.StatusNotFound, "mail_server_missing")
	e.want(http.MethodPut, "/mail-server", server(""), http.StatusOK, "")
	for _, body := range []string{`{}`, `{"user_id":"x"}`, `{"user_id":"` + grace + `","team_id":"` + group + `"}`} {
		e.want(http.MethodPost, "/notifications/test", body, http.StatusBadRequest, "invalid_request")
	}
	for _, body := range []string{`{"user_id":"` + gone + `"}`, `{"user_id":"` + uuid.NewString() + `"}`, `{"team_id":"` + uuid.NewString() + `"}`} {
		e.want(http.MethodPost, "/notifications/test", body, http.StatusUnprocessableEntity, "nobody_to_notify")
	}
	if got := e.want(http.MethodPost, "/notifications/test", to, http.StatusAccepted, ""); got["count"] != 2.0 {
		t.Errorf("queued = %v", got)
	}
	e.worker.pass(t.Context())
	e.worker.pass(t.Context())
	recipients := map[string]egress.Mail{}
	for _, m := range e.out.sent {
		recipients[m.To] = m
	}
	if len(e.out.sent) != 2 || len(recipients) != 2 {
		t.Fatalf("sent = %+v", e.out.sent)
	}
	sent := recipients["grace@example.com"]
	if sent.Host != "smtp.example.com" || sent.Port != 587 || sent.Password != password || sent.From != "alerts@example.com" || sent.Greeting != "observebase.example.com" || sent.Reach != egress.ReachPublic {
		t.Errorf("mail = %+v", sent)
	}
	read, err := mail.ReadMessage(strings.NewReader(string(sent.Message)))
	if err != nil {
		t.Fatal(err)
	}
	text, err := io.ReadAll(quotedprintable.NewReader(read.Body))
	if err != nil || !strings.Contains(string(text), "https://observebase.example.com") {
		t.Errorf("text = %q %v", text, err)
	}
	if read.Header.Get("Subject") != "Test notification from Observebase" || read.Header.Get("Auto-Submitted") != "auto-generated" || !strings.HasSuffix(read.Header.Get("Message-ID"), "@example.com>") {
		t.Errorf("headers = %v", read.Header)
	}
	for _, n := range e.notifications() {
		if n["state"] != StateSent || n["attempts"] != 1.0 || n["finished_at"] == nil || n["next_attempt_at"] != nil || n["error_code"] != nil {
			t.Errorf("notification = %v", n)
		}
	}
	e.logs.AssertAbsent(t, password, "grace@example.com")
}

func TestAFailedNotificationIsTriedAgainWithTheSameMessageIDUntilItIsSent(t *testing.T) {
	e := newEnv(t, testKey)
	e.want(http.MethodPut, "/mail-server", server(""), http.StatusOK, "")
	e.want(http.MethodPost, "/notifications/test", `{"user_id":"`+e.user("grace")+`"}`, http.StatusAccepted, "")
	for i, tc := range []struct {
		err    error
		code   string
		status any
	}{
		{&egress.HostError{Host: "smtp.example.com", Err: egress.ErrUnavailable}, errorUnreachable, nil},
		{&egress.HostError{Host: "smtp.example.com", Err: egress.ErrPrivateAddress}, errorBlockedAddress, nil},
		{&egress.HostError{Host: "smtp.example.com", Err: egress.ErrNotAllowed}, errorDomainNotAllowed, nil},
		{&egress.MailError{Kind: egress.ErrMailTLS}, errorTLS, nil},
		{&egress.MailError{Kind: egress.ErrMailLogin, Status: 535}, errorLogin, 535.0},
		{&egress.MailError{Kind: egress.ErrMailSender, Status: 550}, errorSender, 550.0},
		{&egress.MailError{Kind: egress.ErrMailRecipient, Status: 450}, errorRecipient, 450.0},
		{&egress.MailError{Kind: egress.ErrMailRefused, Status: 451}, errorRefused, 451.0},
	} {
		e.out.err = tc.err
		e.worker.pass(t.Context())
		n := e.notifications()[0]
		if n["state"] != StateWaiting || n["error_code"] != tc.code || n["status_code"] != tc.status || n["attempts"] != float64(i+1) || n["next_attempt_at"] == nil {
			t.Errorf("after %v: %v", tc.err, n)
		}
		e.worker.pass(t.Context())
		if len(e.out.sent) != i+1 {
			t.Fatalf("sent %d times before the next attempt was due", len(e.out.sent))
		}
		e.due()
	}
	e.out.err = nil
	e.worker.pass(t.Context())
	if n := e.notifications()[0]; n["state"] != StateSent || n["error_code"] != nil || n["status_code"] != nil || n["attempts"] != 9.0 {
		t.Errorf("sent = %v", n)
	}
	if string(e.out.sent[0].Message) != string(e.out.sent[8].Message) {
		t.Error("a repeated attempt sends another message")
	}
}

func TestANotificationThatCanNeverArriveFailsAtOnce(t *testing.T) {
	cases := map[string]struct {
		change func(e *env, user string)
		code   string
		sent   int
	}{
		"the recipient is refused": {func(e *env, _ string) { e.out.err = &egress.MailError{Kind: egress.ErrMailRecipient, Status: 550} }, errorRecipient, 1},
		"the user left":            {func(e *env, user string) { e.d.Exec(e.t, `DELETE FROM workspace_members WHERE user_id = $1`, user) }, errorUserRemoved, 0},
		"the user was deactivated": {func(e *env, user string) {
			e.d.Exec(e.t, `UPDATE users SET deactivated_at = now() WHERE id = $1`, user)
		}, errorUserRemoved, 0},
		"the address is not one": {func(e *env, user string) { e.d.Exec(e.t, `UPDATE users SET email = 'nobody' WHERE id = $1`, user) }, errorInvalidAddress, 0},
		"a day passed": {func(e *env, _ string) {
			e.d.Exec(e.t, `UPDATE notifications SET created_at = now() - interval '25 hours'`)
		}, errorExpired, 0},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			e := newEnv(t, testKey)
			user := e.user("grace")
			e.want(http.MethodPut, "/mail-server", server(""), http.StatusOK, "")
			e.want(http.MethodPost, "/notifications/test", `{"user_id":"`+user+`"}`, http.StatusAccepted, "")
			tc.change(e, user)
			e.worker.pass(t.Context())
			n := e.notifications()[0]
			if n["state"] != StateFailed || n["error_code"] != tc.code || n["attempts"] != float64(tc.sent) || n["finished_at"] == nil || len(e.out.sent) != tc.sent {
				t.Errorf("notification = %v after %d sends", n, len(e.out.sent))
			}
		})
	}
}

func TestANotificationWaitsWhileThePasswordCannotBeRead(t *testing.T) {
	e := newEnv(t, testKey)
	e.want(http.MethodPut, "/mail-server", server(""), http.StatusOK, "")
	e.want(http.MethodPost, "/notifications/test", `{"user_id":"`+e.user("grace")+`"}`, http.StatusAccepted, "")
	logger, _ := logtest.New()
	e.workerWith(sealed.Key("fedcba9876543210fedcba9876543210"), logger).pass(t.Context())
	if n := e.notifications()[0]; n["state"] != StateWaiting || n["error_code"] != errorSecret || len(e.out.sent) != 0 {
		t.Errorf("notification = %v", n)
	}
	e.due()
	e.worker.pass(t.Context())
	if n := e.notifications()[0]; n["state"] != StateSent {
		t.Errorf("notification = %v", n)
	}
}

func TestANotificationWaitsForANewMailServer(t *testing.T) {
	e := newEnv(t, testKey)
	e.want(http.MethodPut, "/mail-server", server(""), http.StatusOK, "")
	e.want(http.MethodPost, "/notifications/test", `{"user_id":"`+e.user("grace")+`"}`, http.StatusAccepted, "")
	e.want(http.MethodDelete, "/mail-server", "", http.StatusNoContent, "")
	e.worker.pass(t.Context())
	if n := e.notifications()[0]; n["state"] != StateWaiting || n["error_code"] != errorNoMailServer || len(e.out.sent) != 0 {
		t.Errorf("notification = %v", n)
	}
	e.want(http.MethodPut, "/mail-server", server(""), http.StatusOK, "")
	e.due()
	e.worker.pass(t.Context())
	if n := e.notifications()[0]; n["state"] != StateSent {
		t.Errorf("notification = %v", n)
	}
}

func TestASendCutOffByAShutdownIsNotCountedAndGoesOutLater(t *testing.T) {
	e := newEnv(t, testKey)
	e.want(http.MethodPut, "/mail-server", server(""), http.StatusOK, "")
	e.want(http.MethodPost, "/notifications/test", `{"user_id":"`+e.user("grace")+`"}`, http.StatusAccepted, "")
	ctx, cancel := context.WithCancel(t.Context())
	e.out.stop = cancel
	e.worker.pass(ctx)
	if n := e.notifications()[0]; n["state"] != StateWaiting || n["attempts"] != 0.0 {
		t.Errorf("notification = %v", n)
	}
	e.out.stop = nil
	e.worker.pass(t.Context())
	if n := e.notifications()[0]; n["state"] != StateSent {
		t.Errorf("notification = %v", n)
	}
}

func TestASendThatHangsEndsBeforeItsLeaseAndIsTriedAgain(t *testing.T) {
	e := newEnv(t, testKey)
	e.want(http.MethodPut, "/mail-server", server(""), http.StatusOK, "")
	e.want(http.MethodPost, "/notifications/test", `{"user_id":"`+e.user("grace")+`"}`, http.StatusAccepted, "")
	ctx, cancel := context.WithTimeout(t.Context(), time.Second)
	defer cancel()
	e.out.hang = true
	e.worker.pass(ctx)
	if n := e.notifications()[0]; n["state"] != StateWaiting || n["error_code"] != errorUnreachable || n["attempts"] != 1.0 {
		t.Errorf("notification = %v", n)
	}
	e.out.hang = false
	e.due()
	e.worker.pass(t.Context())
	if n := e.notifications()[0]; n["state"] != StateSent {
		t.Errorf("notification = %v", n)
	}
	if e.out.left <= 0 || e.out.left+finishTimeout >= leaseTTL {
		t.Errorf("a send may take %v of a lease of %v", e.out.left, leaseTTL)
	}
}

func TestTheWorkerServesEveryWorkspaceAndStops(t *testing.T) {
	e := newEnv(t, testKey)
	e.want(http.MethodPut, "/mail-server", server(""), http.StatusOK, "")
	e.want(http.MethodPost, "/notifications/test", `{"user_id":"`+e.user("grace")+`"}`, http.StatusAccepted, "")
	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan struct{})
	go func() { defer close(done); e.worker.Run(ctx) }()
	for e.notifications()[0]["state"] != StateSent {
		time.Sleep(10 * time.Millisecond)
	}
	cancel()
	<-done
}

func TestRetriesSlowDownToAQuarterOfAnHour(t *testing.T) {
	t.Parallel()
	got := []time.Duration{}
	for _, attempts := range []int32{0, 1, 2, 5, 6, 90} {
		got = append(got, retryDelay(attempts))
	}
	if fmt.Sprint(got) != "[15s 30s 1m0s 8m0s 15m0s 15m0s]" {
		t.Errorf("delays = %v", got)
	}
}

func TestOnlyOldFinishedNotificationsArePruned(t *testing.T) {
	e := newEnv(t, testKey)
	user := e.user("grace")
	for _, finished := range []string{`now() - interval '8 days'`, `now()`} {
		e.d.Exec(t, `INSERT INTO notifications (workspace_id, user_id, channel, kind, state, finished_at) VALUES ($1, $2, 'email', 'test', 'sent', `+finished+`)`, workspace.DefaultID, user)
	}
	e.d.Exec(t, `INSERT INTO notifications (workspace_id, user_id, channel, kind, created_at) VALUES ($1, $2, 'email', 'test', now() - interval '9 days')`, workspace.DefaultID, user)
	if err := PruneJob(e.d.DB)(t.Context()); err != nil {
		t.Fatal(err)
	}
	if left := e.notifications(); len(left) != 2 {
		t.Errorf("left = %v", left)
	}
	canceled, cancel := context.WithCancel(t.Context())
	cancel()
	if err := PruneJob(e.d.DB)(canceled); !errors.Is(err, context.Canceled) {
		t.Errorf("a canceled prune = %v", err)
	}
}

func TestEnqueueNeedsOneRecipient(t *testing.T) {
	t.Parallel()
	if _, err := Enqueue(t.Context(), nil, To{}, KindTest); err == nil {
		t.Error("nobody was accepted")
	}
	if _, err := render("other", nil); err == nil {
		t.Error("an unknown kind has a message")
	}
}
