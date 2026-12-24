package auth

import (
	"net/http"
	"net/url"
)

func SecureCookies(publicURL *url.URL) bool {
	return publicURL.Scheme == "https"
}

func CookieName(base string, secure bool) string {
	if secure {
		return "__Host-" + base
	}
	return base
}

func BrowserCookie(name, value string, maxAge int, secure bool) *http.Cookie {
	//nolint:gosec // Secure is off only when the configured public URL is plain http (local development)
	return &http.Cookie{
		Name:     name,
		Value:    value,
		Path:     "/",
		MaxAge:   maxAge,
		HttpOnly: true,
		Secure:   secure,
		SameSite: http.SameSiteLaxMode,
	}
}
