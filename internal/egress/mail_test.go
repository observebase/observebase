package egress_test

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/observebase/observebase/internal/egress"
	"github.com/observebase/observebase/internal/egress/egresstest"
)

func letter(change func(*egress.Mail)) egress.Mail {
	m := egress.Mail{
		Host: "mail.example.com", Port: 587, Security: egress.MailStartTLS, Username: "ops", Password: "hunter2", Greeting: "observebase.example.com",
		From: "alerts@example.com", To: "ada@example.com", Message: []byte("Subject: Hi\r\n\r\nHello\r\n"), Reach: egress.ReachPrivate,
	}
	if change != nil {
		change(&m)
	}
	return m
}

func TestMailIsSentEncryptedAndSignedIn(t *testing.T) {
	t.Parallel()
	cases := map[string]struct {
		behavior egresstest.MailBehavior
		change   func(*egress.Mail)
		want     egresstest.ReceivedMail
	}{
		"STARTTLS with PLAIN": {
			behavior: egresstest.MailBehavior{Auth: "LOGIN PLAIN"},
			want:     egresstest.ReceivedMail{Encrypted: true, SignIn: "PLAIN |ops|hunter2"},
		},
		"STARTTLS with LOGIN alone": {
			behavior: egresstest.MailBehavior{Auth: "LOGIN XOAUTH2"},
			want:     egresstest.ReceivedMail{Encrypted: true, SignIn: "LOGIN ops hunter2"},
		},
		"TLS from the start": {
			behavior: egresstest.MailBehavior{TLSFromTheStart: true, Auth: "PLAIN"},
			change:   func(m *egress.Mail) { m.Security = egress.MailTLS },
			want:     egresstest.ReceivedMail{Encrypted: true, SignIn: "PLAIN |ops|hunter2"},
		},
		"unencrypted without a sign-in": {
			behavior: egresstest.MailBehavior{NoStartTLS: true},
			change:   func(m *egress.Mail) { m.Security, m.Username, m.Password = egress.MailPlain, "", "" },
		},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			c, server := egresstest.ServeMail(t, allowing(t, "mail.example.com"), egress.PrivateTargets{}, tc.behavior, "mail.example.com")
			if err := c.SendMail(t.Context(), letter(tc.change)); err != nil {
				t.Fatal(err)
			}
			tc.want.Greeting, tc.want.From, tc.want.To, tc.want.Message = "observebase.example.com", "FROM:<alerts@example.com>", "TO:<ada@example.com>", "Subject: Hi\n\nHello\n"
			if got := server.Received(); len(got) != 1 || got[0] != tc.want {
				t.Errorf("received %+v, want %+v", got, tc.want)
			}
		})
	}
}

func TestThePasswordNeverGoesOutUnencrypted(t *testing.T) {
	t.Parallel()
	for name, change := range map[string]func(*egress.Mail){
		"a server without STARTTLS": nil,
		"no encryption asked for":   func(m *egress.Mail) { m.Security = egress.MailPlain },
	} {
		c, server := egresstest.ServeMail(t, allowing(t, "mail.example.com"), egress.PrivateTargets{}, egresstest.MailBehavior{NoStartTLS: true, Auth: "PLAIN LOGIN"}, "mail.example.com")
		if err := c.SendMail(t.Context(), letter(change)); !errors.Is(err, egress.ErrMailTLS) {
			t.Errorf("%s: got %v", name, err)
		}
		if slices.Contains(server.Verbs(), "AUTH") || slices.Contains(server.Verbs(), "MAIL") {
			t.Errorf("%s: the server heard %v", name, server.Verbs())
		}
	}
	for _, security := range []string{egress.MailStartTLS, egress.MailTLS} {
		c, server := egresstest.ServeMail(t, allowing(t, "mail.example.com"), egress.PrivateTargets{}, egresstest.MailBehavior{Auth: "PLAIN", TLSFromTheStart: security == egress.MailTLS}, "other.example.com")
		if err := c.SendMail(t.Context(), letter(func(m *egress.Mail) { m.Security = security })); !errors.Is(err, egress.ErrMailTLS) || slices.Contains(server.Verbs(), "AUTH") {
			t.Errorf("%s with a certificate of another host: got %v after %v", security, err, server.Verbs())
		}
	}
}

func TestAnUnknownSecurityIsRefusedBeforeTheServerIsReached(t *testing.T) {
	t.Parallel()
	for _, security := range []string{"", "STARTTLS", "ssl"} {
		for _, username := range []string{"", "ops"} {
			c, server := egresstest.ServeMail(t, allowing(t, "mail.example.com"), egress.PrivateTargets{}, egresstest.MailBehavior{Auth: "PLAIN"}, "mail.example.com")
			err := c.SendMail(t.Context(), letter(func(m *egress.Mail) { m.Security, m.Username = security, username }))
			if !errors.Is(err, egress.ErrMailTLS) || len(server.Verbs()) != 0 {
				t.Errorf("%q as %q: got %v after %v", security, username, err, server.Verbs())
			}
		}
	}
}

func TestAMailServerCannotAnswerWithoutEnd(t *testing.T) {
	t.Parallel()
	endless := "250 " + strings.Repeat("a", 2<<20)
	c, server := egresstest.ServeMail(t, allowing(t, "mail.example.com"), egress.PrivateTargets{}, egresstest.MailBehavior{Auth: "PLAIN", Refuse: map[string]string{"MAIL": endless}}, "mail.example.com")
	if err := c.SendMail(t.Context(), letter(nil)); !errors.Is(err, egress.ErrUnavailable) || len(server.Received()) != 0 {
		t.Errorf("got %v and the server received %d messages", err, len(server.Received()))
	}
}

func TestEachMailRefusalSaysWhatWasRefusedAndNeverRepeatsTheServer(t *testing.T) {
	t.Parallel()
	cases := []struct {
		verb, reply string
		kind        error
		status      int
		permanent   bool
	}{
		{"EHLO", "554 go away", egress.ErrMailRefused, 502, true},
		{"AUTH", "535 bad hunter2", egress.ErrMailLogin, 535, false},
		{"MAIL", "550 no such sender", egress.ErrMailSender, 550, false},
		{"RCPT", "550 no such user", egress.ErrMailRecipient, 550, true},
		{"RCPT", "450 try later", egress.ErrMailRecipient, 450, false},
		{"DATA", "554 no", egress.ErrMailRefused, 554, true},
		{".", "552 too big", egress.ErrMailRefused, 552, true},
		{".", "451 try later", egress.ErrMailRefused, 451, false},
	}
	for _, tc := range cases {
		c, _ := egresstest.ServeMail(t, allowing(t, "mail.example.com"), egress.PrivateTargets{}, egresstest.MailBehavior{Auth: "PLAIN", Refuse: map[string]string{tc.verb: tc.reply}}, "mail.example.com")
		err := c.SendMail(t.Context(), letter(nil))
		var refused *egress.MailError
		if !errors.As(err, &refused) || !errors.Is(err, tc.kind) || refused.Status != tc.status || refused.Permanent() != tc.permanent {
			t.Errorf("%s %s: got %#v", tc.verb, tc.reply, err)
			continue
		}
		if strings.Contains(err.Error(), tc.reply[4:]) {
			t.Errorf("%s: the error repeats the server: %v", tc.verb, err)
		}
	}
}

func TestMailReachesOnlyAnAllowedHostAtAnAllowedAddress(t *testing.T) {
	t.Parallel()
	c, server := egresstest.ServeMail(t, allowing(t, "mail.example.com"), egress.PrivateTargets{Limited: true}, egresstest.MailBehavior{Auth: "PLAIN"}, "mail.example.com")
	cases := map[string]struct {
		change func(*egress.Mail)
		want   error
	}{
		"a host off the allowlist":            {func(m *egress.Mail) { m.Host = "mail.example.net" }, egress.ErrNotAllowed},
		"an IP address":                       {func(m *egress.Mail) { m.Host = "127.0.0.1" }, egress.ErrInvalidURL},
		"localhost":                           {func(m *egress.Mail) { m.Host = "localhost" }, egress.ErrInvalidURL},
		"a private address, not allowed":      {func(m *egress.Mail) { m.Reach = egress.ReachPublic }, egress.ErrBlockedAddress},
		"a private address without the grant": {func(m *egress.Mail) { m.Reach = egress.ReachWorkspace }, egress.ErrPrivateAddress},
	}
	for name, tc := range cases {
		if err := c.SendMail(t.Context(), letter(tc.change)); !errors.Is(err, tc.want) {
			t.Errorf("%s: got %v, want %v", name, err, tc.want)
		}
	}
	if heard := server.Verbs(); len(heard) != 0 {
		t.Errorf("a refused send reached the server: %v", heard)
	}
	canceled, cancel := context.WithCancel(t.Context())
	cancel()
	if err := c.SendMail(canceled, letter(nil)); !errors.Is(err, context.Canceled) {
		t.Errorf("a canceled send = %v", err)
	}
}

func TestAMailServerThatHangsUpCanBeTriedAgain(t *testing.T) {
	t.Parallel()
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	for name, tc := range map[string]struct {
		behavior egresstest.MailBehavior
		want     error
	}{
		"in the middle of a send":  {egresstest.MailBehavior{Auth: "PLAIN", HangUpAt: "MAIL"}, egress.ErrUnavailable},
		"after the caller stopped": {egresstest.MailBehavior{Auth: "PLAIN", HangUpAt: "MAIL", BeforeHangUp: cancel}, context.Canceled},
	} {
		c, _ := egresstest.ServeMail(t, allowing(t, "mail.example.com"), egress.PrivateTargets{}, tc.behavior, "mail.example.com")
		sending := t.Context()
		if tc.behavior.BeforeHangUp != nil {
			sending = ctx
		}
		if err := c.SendMail(sending, letter(nil)); !errors.Is(err, tc.want) {
			t.Errorf("%s: got %v, want %v", name, err, tc.want)
		}
	}
}
