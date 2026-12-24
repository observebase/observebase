package conversations

import (
	"encoding/json"
	"testing"

	"github.com/observebase/observebase/internal/db/dbsqlc"
)

func TestAWakeMessageCarriesItsTriggerAndTheValueThatFiredIt(t *testing.T) {
	refs := []byte(`{"wake":{"trigger_id":"t1","trigger_kind":"rule","trigger_text":"error_rate for checkout above 5","value":"6.1","hop":1}}`)
	got := chatMessageOf(dbsqlc.ListChatMessagesRow{Kind: "wake", Body: "error_rate of checkout is 6.1", Refs: refs})
	if got.Wake == nil {
		t.Fatal("a wake message read back without its wake")
	}
	want := ChatMessageWake{TriggerID: "t1", TriggerKind: "rule", TriggerText: "error_rate for checkout above 5", Value: "6.1"}
	if *got.Wake != want {
		t.Fatalf("wake = %+v, want %+v", *got.Wake, want)
	}
}

func TestOnlyAWakeMessageHasAWake(t *testing.T) {
	refs := []byte(`{"wake":{"trigger_id":"t1","trigger_kind":"rule"}}`)
	for _, row := range []dbsqlc.ListChatMessagesRow{
		{Kind: "message", Refs: refs},
		{Kind: "system", Refs: refs},
		{Kind: "wake", Refs: []byte(`{}`)},
		{Kind: "wake", Refs: []byte(`not json`)},
	} {
		if got := chatMessageOf(row); got.Wake != nil {
			t.Errorf("%s message with refs %s has a wake %+v", row.Kind, row.Refs, got.Wake)
		}
	}
}

func TestAChatMessageWritesItsWakeOrNull(t *testing.T) {
	page := ChatMessagesPage{Messages: []ChatMessage{
		{ID: "a", Kind: "wake", Wake: &ChatMessageWake{TriggerID: "t1", TriggerKind: "schedule", TriggerText: "every 10 minutes", Value: "10:00 UTC"}},
		{ID: "b", Kind: "message"},
	}}
	raw, err := json.Marshal(NewChatMessagesJSON(page))
	if err != nil {
		t.Fatal(err)
	}
	var out struct {
		Messages []struct {
			Wake *ChatMessageWake `json:"wake"`
		} `json:"messages"`
	}
	if err := json.Unmarshal(raw, &out); err != nil {
		t.Fatal(err)
	}
	if out.Messages[0].Wake == nil || out.Messages[0].Wake.Value != "10:00 UTC" {
		t.Fatalf("first message wake = %+v", out.Messages[0].Wake)
	}
	if out.Messages[1].Wake != nil {
		t.Fatalf("second message wake = %+v, want null", out.Messages[1].Wake)
	}
}

func TestOnlyASystemMessageMarkedRunNowReadsAsOne(t *testing.T) {
	marked := []byte(`{"run_now":true}`)
	for _, c := range []struct {
		kind string
		refs []byte
		want bool
	}{
		{"system", marked, true},
		{"system", []byte(`{}`), false},
		{"system", []byte(`{"run_now":false}`), false},
		{"message", marked, false},
		{"wake", marked, false},
	} {
		if got := chatMessageOf(dbsqlc.ListChatMessagesRow{Kind: c.kind, Refs: c.refs}).RunNow; got != c.want {
			t.Errorf("%s message with refs %s: run now = %v, want %v", c.kind, c.refs, got, c.want)
		}
	}
}
