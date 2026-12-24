package mcpauth

import (
	"crypto/subtle"
	"net/http"
	"net/url"

	"github.com/observebase/observebase/internal/auth"
	"github.com/observebase/observebase/internal/opaquetoken"
)

const (
	browserCookieBase = "observebase_connect"
)

const otherBrowserMessage = "This connection was started in another browser. Approve only a connection you started yourself: start connecting again from your own agent."

type browserBinding struct {
	name   string
	secure bool
}

func newBrowserBinding(publicURL *url.URL) browserBinding {
	secure := auth.SecureCookies(publicURL)
	return browserBinding{name: auth.CookieName(browserCookieBase, secure), secure: secure}
}

func (b browserBinding) presented(r *http.Request) string {
	cookie, err := r.Cookie(b.name)
	if err != nil || !opaquetoken.Shaped(cookie.Value, opaquetoken.OAuthBrowserPrefix) {
		return ""
	}
	return cookie.Value
}

func (b browserBinding) issue(r *http.Request) (string, []byte, error) {
	if value := b.presented(r); value != "" {
		return value, opaquetoken.Hash(value), nil
	}
	return opaquetoken.New(opaquetoken.OAuthBrowserPrefix)
}

func (b browserBinding) cookie(value string) *http.Cookie {
	return auth.BrowserCookie(b.name, value, int(requestTTL.Seconds()), b.secure)
}

func (b browserBinding) hash(r *http.Request) []byte {
	value := b.presented(r)
	if value == "" {
		return nil
	}
	return opaquetoken.Hash(value)
}

func sameBrowser(stored, presented []byte) bool {
	return len(stored) > 0 && len(presented) > 0 && subtle.ConstantTimeCompare(stored, presented) == 1
}
