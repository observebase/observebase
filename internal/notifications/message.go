package notifications

import (
	"bytes"
	"errors"
	"fmt"
	"mime"
	"mime/quotedprintable"
	"net/mail"
	"net/url"
	"strings"
	"time"
)

type message struct {
	subject string
	text    string
}

func render(kind Kind, base *url.URL) (message, error) {
	if kind != KindTest {
		return message{}, fmt.Errorf("no message for notification kind %q", kind)
	}
	text := "An Admin sent this message to check that Observebase can reach you by email.\nYou don't need to do anything.\n"
	if base != nil {
		text += "\n" + base.String() + "\n"
	}
	return message{subject: "Test notification from Observebase", text: text}, nil
}

func (m message) encode(from, to *mail.Address, id string, at time.Time) ([]byte, error) {
	_, domain, found := strings.Cut(from.Address, "@")
	if !found {
		return nil, errors.New("the from address has no domain")
	}
	var out bytes.Buffer
	for _, header := range [][2]string{
		{"From", from.String()},
		{"To", to.String()},
		{"Subject", mime.QEncoding.Encode("utf-8", m.subject)},
		{"Date", at.UTC().Format(time.RFC1123Z)},
		{"Message-ID", "<" + id + "@" + domain + ">"},
		{"Auto-Submitted", "auto-generated"},
		{"MIME-Version", "1.0"},
		{"Content-Type", "text/plain; charset=utf-8"},
		{"Content-Transfer-Encoding", "quoted-printable"},
	} {
		out.WriteString(header[0] + ": " + header[1] + "\r\n")
	}
	out.WriteString("\r\n")
	body := quotedprintable.NewWriter(&out)
	if _, err := body.Write([]byte(strings.ReplaceAll(m.text, "\n", "\r\n"))); err != nil {
		return nil, err
	}
	if err := body.Close(); err != nil {
		return nil, err
	}
	return out.Bytes(), nil
}
