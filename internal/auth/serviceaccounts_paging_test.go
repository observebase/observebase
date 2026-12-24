package auth

import (
	"net/http"
	"strconv"
	"testing"
)

func itemNames(list map[string]any) []string {
	var names []string
	for _, item := range list["items"].([]any) {
		names = append(names, item.(map[string]any)["name"].(string))
	}
	return names
}

func TestServiceAccountsAndTheirKeysPageByOffsetAndByCursor(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	admin := adminSession{e, e.signIn("root@example.com")}
	var accountID string
	for i := 1; i <= 3; i++ {
		_, account := admin.do(http.MethodPost, "/api/v1/service-accounts", `{"name":"bot-`+strconv.Itoa(i)+`"}`)
		accountID = account["id"].(string)
	}
	for i := 1; i <= 3; i++ {
		_, _ = admin.do(http.MethodPost, "/api/v1/service-accounts/"+accountID+"/keys", `{"name":"key-`+strconv.Itoa(i)+`"}`)
	}

	for _, path := range []string{"/api/v1/service-accounts", "/api/v1/service-accounts/" + accountID + "/keys"} {
		code, first := admin.do(http.MethodGet, path+"?limit=2", "")
		if got := itemNames(first); code != http.StatusOK || len(got) != 2 || first["next_cursor"] == nil || first["total_count"] != 3.0 {
			t.Fatalf("%s first page = %d %v", path, code, first)
		}
		_, followed := admin.do(http.MethodGet, path+"?limit=2&cursor="+first["next_cursor"].(string), "")
		_, jumped := admin.do(http.MethodGet, path+"?limit=2&offset=2", "")
		if len(itemNames(followed)) != 1 || followed["next_cursor"] != nil || len(itemNames(jumped)) != 1 || itemNames(followed)[0] != itemNames(jumped)[0] {
			t.Errorf("%s followed %v, jumped %v", path, followed, jumped)
		}
		if first["total_count"] != followed["total_count"] || first["total_count"] != jumped["total_count"] {
			t.Errorf("%s total_count differs between pages: %v %v %v", path, first["total_count"], followed["total_count"], jumped["total_count"])
		}
		_, past := admin.do(http.MethodGet, path+"?limit=2&offset=50", "")
		if len(itemNames(past)) != 0 || past["total_count"] != first["total_count"] {
			t.Errorf("%s past the end = %v", path, past)
		}
		for _, query := range []string{"limit=0", "limit=251", "offset=-1", "cursor=%25%25", "offset=1&cursor=x"} {
			if code, body := admin.do(http.MethodGet, path+"?"+query, ""); code != http.StatusBadRequest || body["code"] != "invalid_request" {
				t.Errorf("%s?%s = %d %v", path, query, code, body)
			}
		}
	}
}
