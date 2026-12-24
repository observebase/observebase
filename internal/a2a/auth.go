package a2a

import (
	"context"
	"errors"
	"net/http"
	"slices"
	"sync"
	"time"

	wire "github.com/a2aproject/a2a-go/v2/a2a"
	"github.com/a2aproject/a2a-go/v2/a2aclient"
	"golang.org/x/oauth2"
	"golang.org/x/oauth2/clientcredentials"

	"github.com/observebase/observebase/internal/egress"
)

const tokenTimeout = 30 * time.Second

var refusedClientCodes = []string{"invalid_client", "invalid_grant", "unauthorized_client", "unsupported_grant_type", "invalid_scope"}

type header struct {
	a2aclient.PassthroughInterceptor
	value func(ctx context.Context) (name, value string, err error)
}

func (h header) Before(ctx context.Context, req *a2aclient.Request) (context.Context, any, error) {
	if h.value == nil {
		return ctx, nil, nil
	}
	name, value, err := h.value(ctx)
	if err != nil {
		return ctx, nil, err
	}
	req.ServiceParams.Append(name, value)
	return ctx, nil, nil
}

func credentials(doc *wire.AgentCard, opts Options, trip http.RoundTripper) (header, error) {
	auth := opts.Auth
	switch auth.Kind {
	case AuthNone:
		return header{}, nil
	case AuthBearer:
		return fixed("Authorization", "Bearer "+auth.Secret), nil
	case AuthAPIKey:
		for _, scheme := range doc.SecuritySchemes {
			if key, ok := scheme.(wire.APIKeySecurityScheme); ok && key.Name != "" &&
				(key.Location == wire.APIKeySecuritySchemeLocationHeader || key.Location == "") {
				return fixed(key.Name, auth.Secret), nil
			}
		}
	case AuthOAuth2ClientCredentials:
		tokenURL := tokenURLOf(doc)
		if tokenURL == "" {
			break
		}
		if !permitted(tokenURL, opts.Reach != egress.ReachPublic) {
			return header{}, ErrInsecureURL
		}
		return tokens(tokenURL, auth, trip), nil
	}
	return header{}, ErrNoAuthScheme
}

func tokenURLOf(doc *wire.AgentCard) string {
	for _, scheme := range doc.SecuritySchemes {
		oauth, ok := scheme.(wire.OAuth2SecurityScheme)
		if !ok {
			continue
		}
		if flow, ok := oauth.Flows.(wire.ClientCredentialsOAuthFlow); ok && flow.TokenURL != "" {
			return flow.TokenURL
		}
	}
	return ""
}

func fixed(name, value string) header {
	return header{value: func(context.Context) (string, string, error) { return name, value, nil }}
}

type tokenCache struct {
	cfg    clientcredentials.Config
	client *http.Client
	mu     sync.Mutex
	token  *oauth2.Token
}

func tokens(tokenURL string, auth Auth, trip http.RoundTripper) header {
	c := &tokenCache{
		cfg:    clientcredentials.Config{ClientID: auth.ClientID, ClientSecret: auth.Secret, TokenURL: tokenURL},
		client: &http.Client{Transport: trip, CheckRedirect: refuseRedirect, Timeout: tokenTimeout},
	}
	return header{value: func(ctx context.Context) (string, string, error) {
		tok, err := c.get(ctx)
		if err != nil {
			return "", "", err
		}
		return "Authorization", "Bearer " + tok, nil
	}}
}

func (c *tokenCache) get(ctx context.Context) (string, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.token.Valid() {
		return c.token.AccessToken, nil
	}
	tok, err := c.cfg.Token(context.WithValue(ctx, oauth2.HTTPClient, c.client))
	if err != nil {
		return "", tokenError(err)
	}
	c.token = tok
	return tok.AccessToken, nil
}

func tokenError(err error) error {
	if ctxErr := contextError(err); ctxErr != nil {
		return ctxErr
	}
	var refused *oauth2.RetrieveError
	if errors.As(err, &refused) && refusedClient(refused) {
		return ErrUnauthenticated
	}
	if failure := unreachable(err); failure != nil {
		return failure
	}
	if refused != nil && refused.Response != nil {
		return errors.Join(ErrUnreachable, &statusError{status: refused.Response.StatusCode})
	}
	return ErrUnreachable
}

func refusedClient(e *oauth2.RetrieveError) bool {
	if slices.Contains(refusedClientCodes, e.ErrorCode) {
		return true
	}
	return e.Response != nil && (e.Response.StatusCode == http.StatusBadRequest || e.Response.StatusCode == http.StatusUnauthorized)
}
