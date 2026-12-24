package a2a

import (
	"context"
	"encoding/json"
	"net/url"
	"strings"

	wire "github.com/a2aproject/a2a-go/v2/a2a"

	"github.com/observebase/observebase/internal/egress"
)

const (
	CardPath     = "/.well-known/agent-card.json"
	maxCardBytes = 256 << 10
)

type Binding string

const (
	BindingJSONRPC  Binding = "JSONRPC"
	BindingHTTPJSON Binding = "HTTP+JSON"
)

type Skill struct {
	ID          string
	Name        string
	Description string
}

type Card struct {
	Name              string
	Description       string
	Binding           Binding
	Endpoint          string
	Streaming         bool
	PushNotifications bool
	Skills            []Skill
	Raw               json.RawMessage

	doc   *wire.AgentCard
	iface *wire.AgentInterface
}

func FetchCard(ctx context.Context, out *egress.Client, cardURL string, reach egress.Reach) (Card, error) {
	target, err := cardLocation(cardURL)
	if err != nil {
		return Card{}, err
	}
	body, err := out.FetchAuthorized(ctx, egress.AuthorizedRequest{
		Request: egress.Request{URL: target, Accept: []string{"application/json"}, MaxBytes: maxCardBytes},
		Reach:   reach,
	})
	if err != nil {
		return Card{}, err
	}
	return ParseCard(body, reach != egress.ReachPublic)
}

func cardLocation(raw string) (string, error) {
	u, err := url.Parse(raw)
	if err != nil {
		return "", egress.ErrInvalidURL
	}
	if u.Path == "" || u.Path == "/" {
		u.Path = CardPath
	}
	return u.String(), nil
}

func ParseCard(raw []byte, allowPrivate bool) (Card, error) {
	var doc wire.AgentCard
	if err := json.Unmarshal(raw, &doc); err != nil {
		return Card{}, ErrInvalidCard
	}
	iface := supportedInterface(doc.SupportedInterfaces, allowPrivate)
	if iface == nil {
		return Card{}, ErrNoSupportedBinding
	}
	card := Card{
		Name:              doc.Name,
		Description:       doc.Description,
		Binding:           Binding(iface.ProtocolBinding),
		Endpoint:          iface.URL,
		Streaming:         doc.Capabilities.Streaming,
		PushNotifications: doc.Capabilities.PushNotifications,
		Raw:               json.RawMessage(append([]byte(nil), raw...)),
		doc:               &doc,
		iface:             iface,
	}
	for _, s := range doc.Skills {
		card.Skills = append(card.Skills, Skill{ID: s.ID, Name: s.Name, Description: s.Description})
	}
	return card, nil
}

func (c Card) CredentialHosts(kind AuthKind) []string {
	if kind == AuthNone {
		return nil
	}
	hosts := []string{hostOf(c.Endpoint)}
	if kind == AuthOAuth2ClientCredentials && c.doc != nil {
		hosts = append(hosts, hostOf(tokenURLOf(c.doc)))
	}
	return hosts
}

func hostOf(raw string) string {
	u, err := url.Parse(raw)
	if err != nil {
		return ""
	}
	return strings.ToLower(u.Host)
}

func supportedInterface(ifaces []*wire.AgentInterface, allowPrivate bool) *wire.AgentInterface {
	for _, iface := range ifaces {
		if iface == nil {
			continue
		}
		binding := Binding(iface.ProtocolBinding)
		if binding != BindingJSONRPC && binding != BindingHTTPJSON {
			continue
		}
		if major, _, _ := strings.Cut(strings.TrimPrefix(string(iface.ProtocolVersion), "v"), "."); major != "1" {
			continue
		}
		if !permitted(iface.URL, allowPrivate) {
			continue
		}
		chosen := *iface
		chosen.ProtocolVersion = wire.Version
		return &chosen
	}
	return nil
}
