package webhooks

import (
	"net/http"
	"testing"
)

func webhookNames(r reply) []string {
	var names []string
	for _, w := range r.body["webhooks"].([]any) {
		names = append(names, w.(map[string]any)["name"].(string))
	}
	return names
}

func TestWebhooksPageByOffsetAndByCursorWithTheTotalOfAllWebhooks(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	for _, name := range []string{"one", "two", "three"} {
		e.create(name, "", "webhook.updated")
	}
	first := e.do(e.router, http.MethodGet, "?limit=2", "")
	cursor, _ := first.body["next_cursor"].(string)
	if got := webhookNames(first); first.status != http.StatusOK || len(got) != 2 || got[0] != "one" || cursor == "" || first.body["total_count"] != 3.0 {
		t.Fatalf("first page = %d %s", first.status, first.raw)
	}
	followed := e.do(e.router, http.MethodGet, "?limit=2&cursor="+cursor, "")
	jumped := e.do(e.router, http.MethodGet, "?limit=2&offset=2", "")
	if got := webhookNames(followed); len(got) != 1 || got[0] != "three" || followed.raw != jumped.raw || followed.body["next_cursor"] != nil {
		t.Errorf("followed %s, jumped %s", followed.raw, jumped.raw)
	}
	if past := e.do(e.router, http.MethodGet, "?limit=2&offset=50", ""); len(webhookNames(past)) != 0 || past.body["total_count"] != 3.0 {
		t.Errorf("past the end = %s", past.raw)
	}
	for _, query := range []string{"limit=0", "limit=251", "offset=-1", "cursor=%25%25", "offset=1&cursor=" + cursor} {
		if r := e.do(e.router, http.MethodGet, "?"+query, ""); r.status != http.StatusBadRequest || r.body["code"] != "invalid_request" {
			t.Errorf("%s = %d %s", query, r.status, r.raw)
		}
	}
}
