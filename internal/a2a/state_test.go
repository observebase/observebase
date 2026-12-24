package a2a_test

import (
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/observebase/observebase/internal/a2a"
)

func TestEveryTaskStateMapsAsTheBriefSays(t *testing.T) {
	t.Parallel()
	for state, want := range map[a2a.State]a2a.RunMove{
		a2a.StateSubmitted:     a2a.MoveWorking,
		a2a.StateWorking:       a2a.MoveWorking,
		a2a.StateInputRequired: a2a.MoveInputRequired,
		a2a.StateAuthRequired:  a2a.MoveFailedAuth,
		a2a.StateCompleted:     a2a.MoveCompleted,
		a2a.StateFailed:        a2a.MoveFailed,
		a2a.StateRejected:      a2a.MoveFailed,
		a2a.StateCanceled:      a2a.MoveCanceled,
		a2a.StateUnknown:       a2a.MoveFailed,
		"":                     a2a.MoveNone,
	} {
		if got := a2a.Outcome(state); got != want {
			t.Errorf("%q: got %s, want %s", state, got, want)
		}
	}
}

func TestOnlyTheRunsBearerTokenVerifiesAPushAgainstItsHash(t *testing.T) {
	t.Parallel()
	token, hash := a2a.NewPushToken()
	other, _ := a2a.NewPushToken()
	if !strings.HasPrefix(token, "obw_") || token == other || strings.Contains(string(hash), token) {
		t.Fatalf("token %q, hash %x", token, hash)
	}
	for _, c := range []struct {
		header string
		want   bool
	}{
		{"Bearer " + token, true},
		{"bearer " + token, true},
		{"BEARER " + token, true},
		{"Bearer " + other, false},
		{"Bearer " + token + "x", false},
		{"Bearer " + token[:len(token)-1], false},
		{"Bearer " + strings.Replace(token, "obw_", "obt_", 1), false},
		{"Bearer ", false},
		{"Basic " + token, false},
		{token, false},
		{"", false},
	} {
		if got := a2a.VerifyPush(c.header, hash); got != c.want {
			t.Errorf("%q: got %v", c.header, got)
		}
	}
	if a2a.VerifyPush("Bearer "+token, nil) {
		t.Error("a push verified without a stored hash")
	}
}

func readPush(t *testing.T, body string) a2a.Delivery {
	t.Helper()
	d, err := a2a.ReadPush([]byte(body))
	if err != nil {
		t.Fatalf("%s: %v", body, err)
	}
	return d
}

func TestAPushIsReadIntoAnEvent(t *testing.T) {
	t.Parallel()
	status := readPush(t, `{"statusUpdate":{"taskId":"t1","contextId":"c1","status":{"state":"TASK_STATE_WORKING","timestamp":"2026-12-10T12:00:00.000Z","message":{"messageId":"m","role":"ROLE_AGENT","parts":[{"text":"looking"}]}}}}`).Event
	if status.TaskID != "t1" || status.ContextID != "c1" || status.State != a2a.StateWorking || status.Message != "looking" || !status.At.Equal(time.Date(2026, 12, 10, 12, 0, 0, 0, time.UTC)) {
		t.Fatalf("event %+v", status)
	}
	done := readPush(t, `{"task":{"id":"t1","contextId":"c1","status":{"state":"TASK_STATE_COMPLETED"},"artifacts":[{"artifactId":"a1","parts":[{"text":"x"}]}]}}`).Event
	art := readPush(t, `{"artifactUpdate":{"taskId":"t1","contextId":"c1","artifact":{"artifactId":"a1","parts":[{"text":"one"}]}}}`).Event
	if art.Artifact != "one" || art.ArtifactID != "a1" || art.State != "" || a2a.Outcome(art.State) != a2a.MoveNone || done.State != a2a.StateCompleted {
		t.Fatalf("artifact %+v, done %+v", art, done)
	}
	for _, body := range []string{`not json`, `{}`, `{"statusUpdate":{"contextId":"c1","status":{"state":"TASK_STATE_WORKING"}}}`} {
		if _, err := a2a.ReadPush([]byte(body)); !errors.Is(err, a2a.ErrInvalidPush) {
			t.Errorf("%s: got %v", body, err)
		}
	}
}

func TestOnlyARedeliveryOfTheSamePushSharesItsKey(t *testing.T) {
	t.Parallel()
	asked := `{"statusUpdate":{"taskId":"t1","contextId":"c1","status":{"state":"TASK_STATE_INPUT_REQUIRED","message":{"messageId":"m1","role":"ROLE_AGENT","parts":[{"text":"Which region?"}]}}}}`
	first, again := readPush(t, asked), readPush(t, asked)
	if first.Key != again.Key {
		t.Fatal("a redelivery got a new key")
	}
	distinct := map[string][2]string{
		"two questions without timestamps": {asked, `{"statusUpdate":{"taskId":"t1","contextId":"c1","status":{"state":"TASK_STATE_INPUT_REQUIRED","message":{"messageId":"m2","role":"ROLE_AGENT","parts":[{"text":"Which service?"}]}}}}`},
		"two chunks of one artifact": {
			`{"artifactUpdate":{"taskId":"t1","contextId":"c1","append":true,"artifact":{"artifactId":"a1","parts":[{"text":"one"}]}}}`,
			`{"artifactUpdate":{"taskId":"t1","contextId":"c1","append":true,"artifact":{"artifactId":"a1","parts":[{"text":"two"}]}}}`,
		},
		"one event for two tasks": {asked, strings.Replace(asked, `"t1"`, `"t2"`, 1)},
	}
	for name, pair := range distinct {
		if readPush(t, pair[0]).Key == readPush(t, pair[1]).Key {
			t.Errorf("%s share a key", name)
		}
	}
}

func TestAHandoffCarriesTheThreadCauseRunInputAndSession(t *testing.T) {
	t.Parallel()
	h := handoff()
	h.Session.ExpiresAt = time.Date(2026, 12, 10, 17, 30, 0, 0, time.FixedZone("IST", 5*3600+1800))
	h.Push = &a2a.Push{URL: "https://observebase.example/a2a/push/run-1", Token: "t"}
	m := h.Message()
	if m.ContextID != "thread-1" || m.TaskID != "" || m.Text != h.Cause || m.Push != h.Push || len(m.Data) != 2 {
		t.Fatalf("message %+v", m)
	}
	if m.Data[0].Schema != a2a.SchemaRunInput || m.Data[1].Schema != a2a.SchemaMCPSession {
		t.Fatalf("schemas %s %s", m.Data[0].Schema, m.Data[1].Schema)
	}
	if s, ok := m.Data[1].Value.(a2a.Session); !ok || s.ExpiresAt.Location() != time.UTC || !s.ExpiresAt.Equal(h.Session.ExpiresAt) {
		t.Fatalf("session %+v", m.Data[1].Value)
	}
}
