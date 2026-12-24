package a2a_test

import (
	"errors"
	"net/http"
	"slices"
	"testing"

	"github.com/observebase/observebase/internal/a2a"
	"github.com/observebase/observebase/internal/egress"
	"github.com/observebase/observebase/internal/egress/egresstest"
)

func TestTheFirstSupportedInterfaceIsChosen(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name    string
		card    string
		binding a2a.Binding
		url     string
		err     error
		private bool
	}{
		{
			"gRPC first is skipped",
			`{"name":"A","supportedInterfaces":[{"url":"https://a.example/grpc","protocolBinding":"GRPC","protocolVersion":"1.0"},{"url":"https://a.example/rest","protocolBinding":"HTTP+JSON","protocolVersion":"1.0"},{"url":"https://a.example/rpc","protocolBinding":"JSONRPC","protocolVersion":"1.0"}]}`,
			a2a.BindingHTTPJSON, "https://a.example/rest", nil, false,
		},
		{
			"an older protocol version is skipped",
			`{"name":"A","supportedInterfaces":[{"url":"https://a.example/old","protocolBinding":"JSONRPC","protocolVersion":"0.3"},{"url":"https://a.example/rpc","protocolBinding":"JSONRPC","protocolVersion":"1.0.2"}]}`,
			a2a.BindingJSONRPC, "https://a.example/rpc", nil, false,
		},
		{
			"an interface without a usable URL is skipped",
			`{"name":"A","supportedInterfaces":[{"url":"ftp://a.example/x","protocolBinding":"JSONRPC","protocolVersion":"1.0"},{"url":"https:///x","protocolBinding":"JSONRPC","protocolVersion":"1.0"},{"url":"https://a.example/rpc","protocolBinding":"JSONRPC","protocolVersion":"v1"}]}`,
			a2a.BindingJSONRPC, "https://a.example/rpc", nil, false,
		},
		{"gRPC only", `{"name":"A","supportedInterfaces":[{"url":"https://a.example/grpc","protocolBinding":"GRPC","protocolVersion":"1.0"}]}`, "", "", a2a.ErrNoSupportedBinding, false},
		{
			"plain http is skipped unless private addresses are allowed",
			`{"name":"A","supportedInterfaces":[{"url":"http://a.example/rpc","protocolBinding":"JSONRPC","protocolVersion":"1.0"},{"url":"https://a.example/rest","protocolBinding":"HTTP+JSON","protocolVersion":"1.0"}]}`,
			a2a.BindingHTTPJSON, "https://a.example/rest", nil, false,
		},
		{
			"plain http is used when private addresses are allowed",
			`{"name":"A","supportedInterfaces":[{"url":"http://a.example/rpc","protocolBinding":"JSONRPC","protocolVersion":"1.0"},{"url":"https://a.example/rest","protocolBinding":"HTTP+JSON","protocolVersion":"1.0"}]}`,
			a2a.BindingJSONRPC, "http://a.example/rpc", nil, true,
		},
		{"plain http only", `{"name":"A","supportedInterfaces":[{"url":"http://a.example/rpc","protocolBinding":"JSONRPC","protocolVersion":"1.0"}]}`, "", "", a2a.ErrNoSupportedBinding, false},
		{"no interfaces", `{"name":"A","supportedInterfaces":[]}`, "", "", a2a.ErrNoSupportedBinding, false},
		{"not JSON", `<html>`, "", "", a2a.ErrInvalidCard, false},
	}
	for _, tc := range cases {
		card, err := a2a.ParseCard([]byte(tc.card), tc.private)
		if !errors.Is(err, tc.err) {
			t.Errorf("%s: got %v, want %v", tc.name, err, tc.err)
			continue
		}
		if card.Binding != tc.binding || card.Endpoint != tc.url {
			t.Errorf("%s: got %s %s", tc.name, card.Binding, card.Endpoint)
		}
		if err == nil && string(card.Raw) != tc.card {
			t.Errorf("%s: raw card %s", tc.name, card.Raw)
		}
	}
}

func TestTheCardIsReadFromTheWellKnownPathOrTheGivenURL(t *testing.T) {
	t.Parallel()
	card := `{"name":"A","supportedInterfaces":[{"url":"https://a.example/rpc","protocolBinding":"JSONRPC","protocolVersion":"1.0"}]}`
	var paths []string
	handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		paths = append(paths, r.URL.Path)
		switch r.URL.Path {
		case a2a.CardPath, "/agents/a.json":
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(card))
		case "/html":
			w.Header().Set("Content-Type", "text/html")
			_, _ = w.Write([]byte(card))
		case "/big":
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write(make([]byte, 256<<10+1))
		default:
			http.NotFound(w, r)
		}
	})
	out := egresstest.NewClient(t, allowing(t, "a.example"), handler, "a.example")
	for _, u := range []string{"https://a.example", "https://a.example/", "https://a.example/agents/a.json"} {
		got, err := a2a.FetchCard(t.Context(), out, u, egress.ReachPrivate)
		if err != nil || got.Name != "A" {
			t.Fatalf("%s: %+v %v", u, got, err)
		}
	}
	if want := []string{a2a.CardPath, a2a.CardPath, "/agents/a.json"}; len(paths) != 3 || paths[0] != want[0] || paths[1] != want[1] || paths[2] != want[2] {
		t.Fatalf("paths %v", paths)
	}
	for u, want := range map[string]error{
		"https://a.example/html":    egress.ErrContentType,
		"https://a.example/big":     egress.ErrTooLarge,
		"https://a.example/missing": &egress.StatusError{Status: http.StatusNotFound},
		"://":                       egress.ErrInvalidURL,
	} {
		_, err := a2a.FetchCard(t.Context(), out, u, egress.ReachPrivate)
		var status *egress.StatusError
		if errors.As(want, &status) {
			if !errors.As(err, &status) || status.Status != http.StatusNotFound {
				t.Errorf("%s: got %v", u, err)
			}
			continue
		}
		if !errors.Is(err, want) {
			t.Errorf("%s: got %v, want %v", u, err, want)
		}
	}
}

func TestACardFetchIsNeverCached(t *testing.T) {
	t.Parallel()
	hits := 0
	handler := http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		hits++
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"name":"A","supportedInterfaces":[{"url":"https://a.example/rpc","protocolBinding":"JSONRPC","protocolVersion":"1.0"}]}`))
	})
	out := egresstest.NewClient(t, allowing(t, "a.example"), handler, "a.example")
	for range 2 {
		if _, err := a2a.FetchCard(t.Context(), out, "https://a.example", egress.ReachPrivate); err != nil {
			t.Fatal(err)
		}
	}
	if hits != 2 {
		t.Fatalf("hits %d", hits)
	}
}

func TestAnAgentRedirectIsNotFollowed(t *testing.T) {
	t.Parallel()
	followed := false
	handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/rpc":
			http.Redirect(w, r, "https://a.example/elsewhere", http.StatusTemporaryRedirect)
		default:
			followed = true
			w.WriteHeader(http.StatusOK)
		}
	})
	out := egresstest.NewClient(t, allowing(t, "a.example"), handler, "a.example")
	card, err := a2a.ParseCard([]byte(`{"name":"A","supportedInterfaces":[{"url":"https://a.example/rpc","protocolBinding":"JSONRPC","protocolVersion":"1.0"}]}`), false)
	if err != nil {
		t.Fatal(err)
	}
	agent, err := a2a.Dial(t.Context(), out, card, a2a.Options{Auth: a2a.Auth{Kind: a2a.AuthBearer, Secret: "s"}})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := agent.Send(t.Context(), handoff().Message()); !errors.Is(err, a2a.ErrFailed) || followed {
		t.Fatalf("got %v, followed %v", err, followed)
	}
}

func TestACredentialGoesToTheEndpointAndTheTokenURLHosts(t *testing.T) {
	t.Parallel()
	card, err := a2a.ParseCard([]byte(`{"name":"A","supportedInterfaces":[{"url":"https://Agent.Example:8443/rpc","protocolBinding":"JSONRPC","protocolVersion":"1.0"}],"securitySchemes":{"o":{"oauth2SecurityScheme":{"flows":{"clientCredentials":{"tokenUrl":"https://login.example/token","scopes":{}}}}}}}`), false)
	if err != nil {
		t.Fatal(err)
	}
	for kind, want := range map[a2a.AuthKind][]string{
		a2a.AuthNone:                    nil,
		a2a.AuthBearer:                  {"agent.example:8443"},
		a2a.AuthAPIKey:                  {"agent.example:8443"},
		a2a.AuthOAuth2ClientCredentials: {"agent.example:8443", "login.example"},
	} {
		if got := card.CredentialHosts(kind); !slices.Equal(got, want) {
			t.Errorf("CredentialHosts(%q) = %v, want %v", kind, got, want)
		}
	}
}

func TestAnUnreadableTokenURLHasNoHost(t *testing.T) {
	t.Parallel()
	card, err := a2a.ParseCard([]byte(`{"name":"A","supportedInterfaces":[{"url":"https://agent.example/rpc","protocolBinding":"JSONRPC","protocolVersion":"1.0"}],"securitySchemes":{"k":{"apiKeySecurityScheme":{"name":"X-Key","location":"header"}},"o":{"oauth2SecurityScheme":{"flows":{"clientCredentials":{"tokenUrl":"https://%zz/token","scopes":{}}}}}}}`), false)
	if err != nil {
		t.Fatal(err)
	}
	if got := card.CredentialHosts(a2a.AuthOAuth2ClientCredentials); !slices.Equal(got, []string{"agent.example", ""}) {
		t.Errorf("CredentialHosts = %q", got)
	}
}
