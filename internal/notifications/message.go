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

	"github.com/observebase/observebase/internal/db/dbsqlc"
	"github.com/observebase/observebase/internal/links"
)

type message struct {
	subject string
	text    string
}

func testMessage(base *url.URL) message {
	text := "An Admin sent this message to check that Observebase can reach you by email.\nYou don't need to do anything.\n"
	if base != nil {
		text += "\n" + base.String() + "\n"
	}
	return message{subject: "Test notification from Observebase", text: text}
}

func alertMessage(alerts []dbsqlc.Alert, total int, base *url.URL) message {
	subject := fmt.Sprintf("%d alerts on your services", total)
	if total == 1 {
		subject = "Alert on " + alerts[0].Service + ": " + alerts[0].Title
	}
	var text strings.Builder
	for _, a := range alerts {
		text.WriteString(a.Title + "\nService: " + a.Service + "\n")
		if a.Severity != "" {
			text.WriteString("Severity: " + a.Severity + "\n")
		}
		text.WriteString("Started: " + a.StartedAt.Time.UTC().Format("2006-01-02 15:04 UTC") + "\n")
		if a.EndedAt.Valid {
			text.WriteString("Resolved: " + a.EndedAt.Time.UTC().Format("2006-01-02 15:04 UTC") + "\n")
		}
		if base != nil {
			text.WriteString(links.Alert(base, a.ID.String()) + "\n")
		}
		text.WriteString("\n")
	}
	if more := total - len(alerts); more > 0 {
		fmt.Fprintf(&text, "%d more alerts are not in this email.\n\n", more)
	}
	text.WriteString("You get this email because you own the service, or are in the user group that owns it.\n")
	return message{subject: subject, text: text.String()}
}

func questionMessage(asked dbsqlc.GetNotifiedQuestionRow, base *url.URL) message {
	subject := asked.AgentName + " asked you a question"
	text := subject + " and waits for your answer.\n" +
		"If nobody answers by " + asked.ExpiresAt.Time.UTC().Format("2006-01-02 15:04 UTC") + ", the run ends without a result.\n"
	if base != nil {
		text += "\nRead the question and answer it: " + links.Chat(base, asked.RunID.String()) + "\n"
	}
	return message{subject: subject, text: text + "\nYou get this email because you started the run.\n"}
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
