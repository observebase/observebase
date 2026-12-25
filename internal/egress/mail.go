package egress

import (
	"bytes"
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"io"
	"net"
	"net/smtp"
	"net/textproto"
	"strconv"
	"strings"
	"time"

	"github.com/observebase/observebase/internal/egress/domains"
)

const (
	MailStartTLS = "starttls"
	MailTLS      = "tls"
	MailPlain    = "none"

	mailTimeout    = 30 * time.Second
	maxMailReplies = 1 << 20
)

var (
	ErrMailTLS       = errors.New("the mail server did not start an encrypted connection")
	ErrMailLogin     = errors.New("the mail server refused the sign-in")
	ErrMailSender    = errors.New("the mail server refused the sender address")
	ErrMailRecipient = errors.New("the mail server refused the recipient")
	ErrMailRefused   = errors.New("the mail server refused the message")
)

type Mail struct {
	Host     string
	Port     int
	Security string
	Username string
	Password string
	Greeting string
	From     string
	To       string
	Message  []byte
	Reach    Reach
}

type MailError struct {
	Kind   error
	Status int
}

func (e *MailError) Error() string { return e.Kind.Error() }

func (e *MailError) Unwrap() error { return e.Kind }

func (e *MailError) Permanent() bool {
	return e.Status >= 500 && (errors.Is(e.Kind, ErrMailRecipient) || errors.Is(e.Kind, ErrMailRefused))
}

func (c *Client) SendMail(ctx context.Context, m Mail) error {
	host, err := domains.NormalizeHost(m.Host)
	if err != nil {
		return invalid(m.Host)
	}
	list, err := c.allow.Allowed(ctx)
	if err != nil {
		return fmt.Errorf("read outbound allowlist: %w", err)
	}
	if !list.Allows(host) {
		return &HostError{Host: host, Err: ErrNotAllowed}
	}
	encrypted := m.Security == MailTLS || m.Security == MailStartTLS
	if !encrypted && (m.Security != MailPlain || m.Username != "") {
		return &MailError{Kind: ErrMailTLS}
	}
	t := &trail{list: list, hosts: []string{host}}

	select {
	case c.mails <- struct{}{}:
		defer func() { <-c.mails }()
	case <-ctx.Done():
		return ctx.Err()
	}
	parent := ctx
	ctx, cancel := context.WithTimeout(ctx, mailTimeout)
	defer cancel()

	transport := c.fetches[m.Reach]
	conn, err := transport.DialContext(ctx, "tcp", net.JoinHostPort(host, strconv.Itoa(m.Port)))
	if err != nil {
		if parent.Err() != nil {
			return parent.Err()
		}
		return t.fail(err)
	}
	stop := context.AfterFunc(ctx, func() { _ = conn.Close() })
	defer stop()
	defer func() { _ = conn.Close() }()

	config := transport.TLSClientConfig.Clone()
	config.ServerName = host
	config.NextProtos = nil
	err = m.deliver(ctx, &cappedConn{Conn: conn, replies: io.LimitReader(conn, maxMailReplies)}, host, config)
	var refused *MailError
	switch {
	case err == nil:
		return nil
	case parent.Err() != nil:
		return parent.Err()
	case errors.As(err, &refused):
		return refused
	}
	return t.fail(err)
}

type cappedConn struct {
	net.Conn
	replies io.Reader
}

func (c *cappedConn) Read(p []byte) (int, error) { return c.replies.Read(p) }

func (m Mail) deliver(ctx context.Context, conn net.Conn, host string, config *tls.Config) error {
	if m.Security == MailTLS {
		secure := tls.Client(conn, config)
		if err := secure.HandshakeContext(ctx); err != nil {
			return &MailError{Kind: ErrMailTLS}
		}
		conn = secure
	}
	client, err := smtp.NewClient(conn, host)
	if err != nil {
		return refusal(ErrMailRefused, err)
	}
	if err := m.open(client, host, config); err != nil {
		return err
	}
	return m.hand(client)
}

func (m Mail) open(client *smtp.Client, host string, config *tls.Config) error {
	if m.Greeting != "" {
		if err := client.Hello(m.Greeting); err != nil {
			return refusal(ErrMailRefused, err)
		}
	}
	if m.Security == MailStartTLS {
		if ok, _ := client.Extension("STARTTLS"); !ok {
			return &MailError{Kind: ErrMailTLS}
		}
		if err := client.StartTLS(config); err != nil {
			return &MailError{Kind: ErrMailTLS}
		}
	}
	if m.Username != "" {
		if err := client.Auth(m.auth(client, host)); err != nil {
			return &MailError{Kind: ErrMailLogin, Status: replyCode(err)}
		}
	}
	return nil
}

func (m Mail) hand(client *smtp.Client) error {
	if err := client.Mail(m.From); err != nil {
		return refusal(ErrMailSender, err)
	}
	if err := client.Rcpt(m.To); err != nil {
		return refusal(ErrMailRecipient, err)
	}
	body, err := client.Data()
	if err != nil {
		return refusal(ErrMailRefused, err)
	}
	if _, err := bytes.NewReader(m.Message).WriteTo(body); err != nil {
		return err
	}
	if err := body.Close(); err != nil {
		return refusal(ErrMailRefused, err)
	}
	_ = client.Quit()
	return nil
}

func (m Mail) auth(client *smtp.Client, host string) smtp.Auth {
	_, offered := client.Extension("AUTH")
	methods := strings.Fields(strings.ToUpper(offered))
	plain := false
	login := false
	for _, method := range methods {
		plain = plain || method == "PLAIN"
		login = login || method == "LOGIN"
	}
	if login && !plain {
		return &loginAuth{username: m.Username, password: m.Password}
	}
	return smtp.PlainAuth("", m.Username, m.Password, host)
}

type loginAuth struct {
	username, password string
	answered           int
}

func (a *loginAuth) Start(server *smtp.ServerInfo) (string, []byte, error) {
	if !server.TLS {
		return "", nil, ErrMailTLS
	}
	return "LOGIN", nil, nil
}

func (a *loginAuth) Next(_ []byte, more bool) ([]byte, error) {
	if !more {
		return nil, nil
	}
	a.answered++
	switch a.answered {
	case 1:
		return []byte(a.username), nil
	case 2:
		return []byte(a.password), nil
	}
	return nil, ErrMailLogin
}

func refusal(kind, err error) error {
	if code := replyCode(err); code != 0 {
		return &MailError{Kind: kind, Status: code}
	}
	return err
}

func replyCode(err error) int {
	var reply *textproto.Error
	if errors.As(err, &reply) {
		return reply.Code
	}
	return 0
}
