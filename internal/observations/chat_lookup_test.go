package observations

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"

	"github.com/observebase/observebase/internal/db/dbtest"
	"github.com/observebase/observebase/internal/folders"
	"github.com/observebase/observebase/internal/links"
	"github.com/observebase/observebase/internal/logtest"
)

func TestAChatLookupFailureAfterAWriteLeavesChatIDNullAndIsLogged(t *testing.T) {
	t.Parallel()
	d := dbtest.New(t)
	logger, logs := logtest.New()
	base := links.NewBase(&url.URL{Scheme: "https", Host: "observebase.example.com"}, nil, false)
	handler := &Handler{service: New(d.DB, folders.NewAccess(d.DB), nil, base, logger), logger: logger}
	d.Close()

	rec := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(rec)
	c.Request = httptest.NewRequest(http.MethodPatch, "/api/v1/observations/x", nil)
	id := uuid.NewString()
	handler.respond(c, http.StatusOK, Observation{ID: id})

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200: %s", rec.Code, rec.Body)
	}
	var got map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &got); err != nil {
		t.Fatal(err)
	}
	if chat, present := got["chat_id"]; !present || chat != nil {
		t.Errorf("chat_id = %v (present %v), want null", chat, present)
	}
	if record := logs.Find(t, "read observation chat"); record["observation_id"] != id {
		t.Errorf("log = %v", record)
	}
}
