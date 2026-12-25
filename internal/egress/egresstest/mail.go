package egresstest

import (
	"bufio"
	"crypto/tls"
	"encoding/base64"
	"net"
	"strings"
	"sync"
	"testing"

	"github.com/observebase/observebase/internal/egress"
)

type MailBehavior struct {
	TLSFromTheStart bool
	NoStartTLS      bool
	Auth            string
	Refuse          map[string]string
	HangUpAt        string
	BeforeHangUp    func()
}

type ReceivedMail struct {
	Greeting  string
	Encrypted bool
	SignIn    string
	From      string
	To        string
	Message   string
}

type MailServer struct {
	behavior MailBehavior
	config   *tls.Config
	mu       sync.Mutex
	received []ReceivedMail
	verbs    []string
}

func ServeMail(t testing.TB, allow egress.Allowlist, private egress.PrivateTargets, behavior MailBehavior, hosts ...string) (*egress.Client, *MailServer) {
	t.Helper()
	cert, pool := certificate(t, hosts)
	listener, err := (&net.ListenConfig{}).Listen(t.Context(), "tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = listener.Close() })
	s := &MailServer{behavior: behavior, config: &tls.Config{Certificates: []tls.Certificate{cert}, MinVersion: tls.VersionTLS12}}
	go func() {
		for {
			conn, err := listener.Accept()
			if err != nil {
				return
			}
			go s.serve(conn)
		}
	}()
	return egress.NewDialingTo(allow, egress.Options{Private: private}, listener.Addr().String(), pool), s
}

func (s *MailServer) Received() []ReceivedMail {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]ReceivedMail{}, s.received...)
}

func (s *MailServer) Verbs() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]string{}, s.verbs...)
}

func (s *MailServer) serve(conn net.Conn) {
	defer func() { _ = conn.Close() }()
	session := mailSession{server: s, conn: conn, lines: bufio.NewReader(conn)}
	if s.behavior.TLSFromTheStart {
		session.encrypt()
	}
	session.say("220 mail")
	for {
		line, ok := session.hear()
		if !ok {
			return
		}
		verb, rest, _ := strings.Cut(line, " ")
		s.mu.Lock()
		s.verbs = append(s.verbs, verb)
		s.mu.Unlock()
		if verb == s.behavior.HangUpAt {
			if s.behavior.BeforeHangUp != nil {
				s.behavior.BeforeHangUp()
			}
			return
		}
		if refusal, refused := s.behavior.Refuse[verb]; refused {
			session.say(refusal)
			continue
		}
		session.answer(verb, rest)
		if verb == "QUIT" {
			return
		}
	}
}

type mailSession struct {
	server *MailServer
	conn   net.Conn
	lines  *bufio.Reader
	got    ReceivedMail
}

func (s *mailSession) encrypt() {
	s.conn = tls.Server(s.conn, s.server.config)
	s.lines = bufio.NewReader(s.conn)
	s.got.Encrypted = true
}

func (s *mailSession) say(text string) { _, _ = s.conn.Write([]byte(text + "\r\n")) }

func (s *mailSession) hear() (string, bool) {
	line, err := s.lines.ReadString('\n')
	return strings.TrimRight(line, "\r\n"), err == nil
}

func (s *mailSession) answer(verb, rest string) {
	switch verb {
	case "EHLO":
		s.got.Greeting = rest
		s.greet()
	case "STARTTLS":
		s.say("220 go")
		s.encrypt()
	case "AUTH":
		s.signIn(rest)
	case "MAIL":
		s.got.From = rest
		s.say("250 ok")
	case "RCPT":
		s.got.To = rest
		s.say("250 ok")
	case "DATA":
		s.receive()
	case "QUIT":
		s.say("221 bye")
	default:
		s.say("502 unknown")
	}
}

func (s *mailSession) greet() {
	s.say("250-mail")
	if !s.got.Encrypted && !s.server.behavior.NoStartTLS {
		s.say("250-STARTTLS")
	}
	if s.server.behavior.Auth != "" {
		s.say("250-AUTH " + s.server.behavior.Auth)
	}
	s.say("250 SIZE")
}

func (s *mailSession) signIn(rest string) {
	method, initial, _ := strings.Cut(rest, " ")
	answers := []string{method, decoded(initial)}
	if method == "LOGIN" {
		answers = answers[:1]
		for _, prompt := range []string{"Username:", "Password:"} {
			s.say("334 " + base64.StdEncoding.EncodeToString([]byte(prompt)))
			answer, _ := s.hear()
			answers = append(answers, decoded(answer))
		}
	}
	s.got.SignIn = strings.Join(answers, " ")
	s.say("235 ok")
}

func (s *mailSession) receive() {
	s.say("354 go")
	var message strings.Builder
	for {
		text, ok := s.hear()
		if !ok || text == "." {
			break
		}
		message.WriteString(text + "\n")
	}
	if refusal, refused := s.server.behavior.Refuse["."]; refused {
		s.say(refusal)
		return
	}
	s.got.Message = message.String()
	s.server.mu.Lock()
	s.server.received = append(s.server.received, s.got)
	s.server.mu.Unlock()
	s.say("250 queued")
}

func decoded(text string) string {
	raw, _ := base64.StdEncoding.DecodeString(text)
	return strings.ReplaceAll(string(raw), "\x00", "|")
}
