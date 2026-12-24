package datasource

import (
	"net/http"

	"github.com/observebase/observebase/internal/egress"
)

const idleConnsPerHost = 1024

func NewHTTPTransport(dial egress.DialFunc) *http.Transport {
	t := http.DefaultTransport.(*http.Transport).Clone()
	t.Proxy = nil
	t.MaxIdleConns = 0
	t.MaxIdleConnsPerHost = idleConnsPerHost
	t.DialContext = egress.OrDirect(dial)
	return t
}
