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
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/observebase/observebase/internal/db/dbsqlc"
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
	if _, err := (&Worker{}).message(t.Context(), dbsqlc.ClaimNotificationRow{Kind: "other"}, nil); err == nil {
		t.Error("an unknown kind has a message")
	}
}

func (e *env) service(name, user, group string) {
	e.t.Helper()
	e.d.Exec(e.t, `INSERT INTO services (workspace_id, name, owner_user_id, owner_team_id) VALUES ($1, $2, NULLIF($3, '')::uuid, NULLIF($4, '')::uuid)`, workspace.DefaultID, name, user, group)
}

func (e *env) opens(services ...string) {
	e.t.Helper()
	ids := make([]pgtype.UUID, len(services))
	for i, service := range services {
		id := uuid.New()
		ids[i] = pgtype.UUID{Bytes: id, Valid: true}
		e.d.Exec(e.t, `INSERT INTO alerts (id, workspace_id, source_kind, source_id, source_name, fingerprint, title, severity, service, labels, annotations, started_at)
			VALUES ($1::uuid, $2, 'user', $1::uuid, 'Seed', $1::text, 'High error rate', 'critical', $3, '{}', '{}', '2026-12-25T10:00:00Z')`, id.String(), workspace.DefaultID, service)
	}
	if err := e.d.InTx(e.t.Context(), func(q *dbsqlc.Queries) error { return EnqueueAlerts(e.t.Context(), q, ids) }); err != nil {
		e.t.Fatal(err)
	}
}

func (e *env) sentTo(address string) []*mail.Message {
	e.t.Helper()
	var out []*mail.Message
	for _, m := range e.out.sent {
		if m.To != address {
			continue
		}
		read, err := mail.ReadMessage(strings.NewReader(string(m.Message)))
		if err != nil {
			e.t.Fatal(err)
		}
		out = append(out, read)
	}
	return out
}

func textOf(t *testing.T, m *mail.Message) string {
	t.Helper()
	text, err := io.ReadAll(quotedprintable.NewReader(m.Body))
	if err != nil {
		t.Fatal(err)
	}
	return strings.ReplaceAll(string(text), "\r\n", "\n")
}

func TestAnAlertGoesToTheOwnersOfItsService(t *testing.T) {
	e := newEnv(t, testKey)
	grace, linus, off, auditor := e.user("grace"), e.user("linus"), e.user("off"), e.user("auditor")
	e.d.Exec(t, `UPDATE users SET deactivated_at = now() WHERE id = $1`, off)
	e.d.Exec(t, `UPDATE workspace_members SET role = 'auditor' WHERE user_id = $1`, auditor)
	e.service("Checkout", grace, "")
	e.service("cart", "", e.group(grace, linus, off, auditor))
	e.service("search", "", "")
	e.opens("checkout")
	if got := e.notifications(); len(got) != 0 {
		t.Fatalf("queued without a mail server: %v", got)
	}
	e.want(http.MethodPut, "/mail-server", server(""), http.StatusOK, "")
	e.opens("checkout", "cart", "search", "unknown", "")
	e.worker.pass(t.Context())
	if len(e.out.sent) != 0 {
		t.Fatal("an alert went out before others could join it")
	}
	e.due()
	e.worker.pass(t.Context())
	if len(e.out.sent) != 2 {
		t.Fatalf("sent = %+v", e.out.sent)
	}
	one, both := e.sentTo("linus@example.com")[0], e.sentTo("grace@example.com")[0]
	if got := one.Header.Get("Subject"); got != "Alert on cart: High error rate" {
		t.Errorf("subject = %q", got)
	}
	text := textOf(t, one)
	if !strings.HasPrefix(text, "High error rate\nService: cart\nSeverity: critical\nStarted: 2026-12-25 10:00 UTC\nhttps://observebase.example.com/alerts/") || strings.Contains(text, "checkout") {
		t.Errorf("text = %q", text)
	}
	if got := both.Header.Get("Subject"); got != "2 alerts on your services" {
		t.Errorf("subject = %q", got)
	}
	if text := textOf(t, both); !strings.Contains(text, "Service: cart") || !strings.Contains(text, "Service: checkout") || strings.Contains(text, "search") {
		t.Errorf("text = %q", text)
	}
}

func TestAnAlertDoesNotJoinAnEmailThatAShutdownCutOff(t *testing.T) {
	e := newEnv(t, testKey)
	e.service("checkout", e.user("grace"), "")
	e.want(http.MethodPut, "/mail-server", server(""), http.StatusOK, "")
	e.opens("checkout")
	e.due()
	ctx, cancel := context.WithCancel(t.Context())
	e.out.stop = cancel
	e.worker.pass(ctx)
	e.opens("checkout")
	if got := e.notifications(); len(got) != 2 {
		t.Errorf("notifications = %v", got)
	}
}

func TestAnAlertDoesNotGoToAUserWhoBecameAnAuditor(t *testing.T) {
	e := newEnv(t, testKey)
	e.service("checkout", e.user("grace"), "")
	e.want(http.MethodPut, "/mail-server", server(""), http.StatusOK, "")
	e.opens("checkout")
	e.d.Exec(t, `UPDATE workspace_members SET role = 'auditor'`)
	e.due()
	e.worker.pass(t.Context())
	if n := e.notifications()[0]; n["state"] != StateFailed || n["error_code"] != errorUserRemoved || len(e.out.sent) != 0 {
		t.Errorf("notification = %v", n)
	}
}

func TestAlertsThatOpenTogetherShareOneEmailUntilItIsTried(t *testing.T) {
	e := newEnv(t, testKey)
	e.service("checkout", e.user("grace"), "")
	e.want(http.MethodPut, "/mail-server", server(""), http.StatusOK, "")
	for range maxAlerts + 5 {
		e.opens("checkout")
	}
	if got := e.notifications(); len(got) != 1 || got[0]["kind"] != "alert" {
		t.Fatalf("notifications = %v", got)
	}
	e.out.err = &egress.HostError{Host: "smtp.example.com", Err: egress.ErrUnavailable}
	e.due()
	e.worker.pass(t.Context())
	e.opens("checkout")
	if got := e.notifications(); len(got) != 2 {
		t.Fatalf("an alert joined an email that may have arrived: %v", got)
	}
	e.out.err = nil
	e.due()
	e.worker.pass(t.Context())
	sent := e.sentTo("grace@example.com")
	if len(sent) != 3 {
		t.Fatalf("sent %d emails", len(sent))
	}
	if text := textOf(t, sent[0]); strings.Count(text, "Service: checkout") != maxAlerts || !strings.Contains(text, "5 more alerts are not in this email.") {
		t.Errorf("text = %q", text)
	}
}

func TestAnAgentsQuestionReachesThePersonByEmailWithoutItsWords(t *testing.T) {
	e := newEnv(t, testKey)
	grace := e.user("grace")
	run, question := uuid.New(), uuid.New()
	e.d.Exec(t, `INSERT INTO runs (id, workspace_id, kind, intent, requested_by_kind, requested_by_id, requested_by_name, origin, state)
		VALUES ($1, $2, 'ask', 'ask', 'user', $3, 'Grace', 'user', 'input_required')`, run, workspace.DefaultID, grace)
	e.d.Exec(t, `INSERT INTO run_questions (id, workspace_id, run_id, questions, expires_at) VALUES ($1, $2, $3, '[{"question":"Which region?"}]', '2027-01-03 10:20:00Z')`, question, workspace.DefaultID, run)
	enqueue := func() {
		if err := EnqueueQuestion(t.Context(), e.d.Queries(), pgtype.UUID{Bytes: question, Valid: true}); err != nil {
			t.Fatal(err)
		}
	}
	enqueue()
	if n := e.notifications(); len(n) != 0 {
		t.Errorf("without a mail server %v wait", n)
	}
	e.want(http.MethodPut, "/mail-server", server(""), http.StatusOK, "")
	enqueue()
	e.worker.pass(t.Context())
	if len(e.out.sent) != 0 {
		t.Fatal("the email went out at once, while the person may still be in the chat")
	}
	e.due()
	e.worker.pass(t.Context())
	if len(e.out.sent) != 1 || e.out.sent[0].To != "grace@example.com" {
		t.Fatalf("sent = %+v", e.out.sent)
	}
	read, err := mail.ReadMessage(strings.NewReader(string(e.out.sent[0].Message)))
	if err != nil {
		t.Fatal(err)
	}
	text, err := io.ReadAll(quotedprintable.NewReader(read.Body))
	if err != nil {
		t.Fatal(err)
	}
	if got := read.Header.Get("Subject"); got != "Observer asked you a question" {
		t.Errorf("subject = %q", got)
	}
	for _, want := range []string{"waits for your answer", "2027-01-03 10:20 UTC", "https://observebase.example.com/c/" + run.String()} {
		if !strings.Contains(string(text), want) {
			t.Errorf("%q is not in %q", want, text)
		}
	}
	if strings.Contains(string(text), "region") {
		t.Errorf("the email holds the question: %q", text)
	}
	if n := e.notifications(); len(n) != 1 || n[0]["kind"] != "question" || n[0]["state"] != StateSent {
		t.Errorf("notifications = %v", n)
	}
}
