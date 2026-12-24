package studio

import (
	"encoding/json"
	"testing"

	"github.com/jackc/pgx/v5/pgtype"

	"github.com/observebase/observebase/internal/auth"
	"github.com/observebase/observebase/internal/db/dbsqlc"
)

func TestAWakePostRecordsItsTriggerAndTheValueThatFiredIt(t *testing.T) {
	via := runVia{triggerID: "t1", triggerKind: "rule", triggerText: "error_rate for checkout above 5", value: "6.1", summary: "error_rate for checkout above 5 (now 6.1)", hop: 1}
	post, err := postFor(pgtype.UUID{}, dbsqlc.Agent{Name: "Checkout watcher"}, via)
	if err != nil {
		t.Fatal(err)
	}
	var refs struct {
		Wake map[string]any `json:"wake"`
	}
	if err := json.Unmarshal(post.Refs, &refs); err != nil {
		t.Fatal(err)
	}
	want := map[string]any{"trigger_id": "t1", "trigger_kind": "rule", "trigger_text": "error_rate for checkout above 5", "value": "6.1", "hop": float64(1)}
	for key, value := range want {
		if refs.Wake[key] != value {
			t.Errorf("wake %s = %v, want %v", key, refs.Wake[key], value)
		}
	}
	if post.Body != via.summary {
		t.Errorf("body = %q, want the summary %q", post.Body, via.summary)
	}
}

func TestARunNowPostIsMarkedAndHasNoWake(t *testing.T) {
	post, err := postFor(pgtype.UUID{}, dbsqlc.Agent{Name: "Checkout watcher"}, runVia{by: auth.Principal{Name: "Mei"}})
	if err != nil {
		t.Fatal(err)
	}
	if post.Kind != "system" || string(post.Refs) != `{"run_now":true}` {
		t.Fatalf("post = kind %q refs %s, want a system post marked run_now", post.Kind, post.Refs)
	}
}
