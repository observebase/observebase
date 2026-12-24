package revisions

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/observebase/observebase/internal/auth"
	"github.com/observebase/observebase/internal/objects"
)

func TestAContextNameKeepsTheWholeTitle(t *testing.T) {
	t.Parallel()
	title := strings.Repeat("é", 150)
	s := NewService(nil, nil)
	s.ObjectsWith(objects.New(contextObject{ContextDashboard, func(_ context.Context, _ auth.Principal, ref objects.Ref) (objects.Card, error) {
		return objects.Card{Ref: ref, Title: title, Text: strings.Repeat("x", 500)}, nil
	}}))
	got, err := s.checkRef(t.Context(), auth.Principal{ID: "ada"}, ContextRef{Kind: ContextDashboard, ID: "0190a5c0-0000-7000-8000-000000000001"})
	if err != nil || got.Name != title {
		t.Errorf("name = %d bytes %q, %v; want the whole %d-byte title", len(got.Name), got.Name, err, len(title))
	}
}

func TestAServiceWithoutObjectsRefusesObjectReferencesInsteadOfDroppingThem(t *testing.T) {
	t.Parallel()
	s := NewService(nil, nil)
	_, err := s.checkRef(t.Context(), auth.Principal{ID: "ada"}, ContextRef{Kind: ContextDashboard, ID: "0190a5c0-0000-7000-8000-000000000001"})
	if err == nil || errors.Is(err, errLeftOut) {
		t.Errorf("an unwired service = %v, want an error that is not a left-out reference", err)
	}
}
