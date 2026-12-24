package studio

import (
	"errors"
	"testing"

	"github.com/observebase/observebase/internal/httpapi"
)

func TestACustomAgentNamesItsOneSharedChat(t *testing.T) {
	e := newEnv(t)
	created := e.create("Ed", basic("Checkout"))
	chat, err := e.d.DB.Queries().GetAgentConversation(t.Context(), e.id(created))
	if err != nil {
		t.Fatal(err)
	}

	got, err := e.service.Get(t.Context(), e.users["Ed"], e.id(created))
	if err != nil {
		t.Fatal(err)
	}
	if got.ChatID != chat.String() {
		t.Errorf("chat id = %q, want %q", got.ChatID, chat)
	}
	if sent := JSONOf(got).ChatID; sent == nil || *sent != chat.String() {
		t.Errorf("chat_id on the wire = %v", sent)
	}
	if bare := JSONOf(Agent{}).ChatID; bare != nil {
		t.Errorf("an agent with no chat sends chat_id %q, want null", *bare)
	}
}

func TestACustomAgentOfAnotherIsNotNamedToSomeoneWhoCannotSeeIt(t *testing.T) {
	e := newEnv(t)
	created := e.create("Ed", basic("Checkout"))

	if _, err := e.service.Get(t.Context(), e.users["Vic"], e.id(created)); !errors.Is(err, ErrNotFound) {
		t.Fatalf("an outsider reads the agent: %v", err)
	}
	listed, err := e.service.List(t.Context(), e.users["Vic"], ListFilter{}, httpapi.PageRequest{Limit: 50})
	if err != nil {
		t.Fatal(err)
	}
	for _, agent := range listed.Agents {
		if agent.ChatID != "" {
			t.Errorf("the list names the chat %q of an agent the outsider cannot open", agent.ChatID)
		}
	}
	if len(listed.Agents) != 0 {
		t.Errorf("the outsider's list holds %d agents", len(listed.Agents))
	}
}
