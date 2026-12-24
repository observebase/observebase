//go:build e2e

package e2e

import (
	"net/http"
	"testing"
)

func TestOnlyAnAdminManagesWebhooksAndOnlyToAnAllowedDomain(t *testing.T) {
	t.Parallel()
	editor, _ := newKey(t, "editor")
	editor.get(t, "/api/v1/webhooks").refused(t, http.StatusForbidden, "forbidden_role")

	key := adminKey(t)
	key.get(t, "/api/v1/webhooks").want(t, http.StatusOK)
	key.post(t, "/api/v1/webhooks", map[string]any{
		"name": "e2e", "url": "https://" + unique("hooks") + ".invalid/e2e", "event_types": []string{"dashboard.created"},
	}).refused(t, http.StatusForbidden, "outbound_domain_not_allowed")
}
