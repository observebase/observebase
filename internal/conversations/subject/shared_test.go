package subject_test

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	"github.com/observebase/observebase/internal/conversations/subject"
	"github.com/observebase/observebase/internal/db/dbsqlc"
)

type scripted struct {
	outcomes []string
	verbs    []string
}

func (s *scripted) Exec(context.Context, string, ...any) (pgconn.CommandTag, error) {
	return pgconn.CommandTag{}, errors.New("no execs expected")
}

func (s *scripted) Query(context.Context, string, ...any) (pgx.Rows, error) {
	return nil, errors.New("no queries expected")
}

func (s *scripted) QueryRow(_ context.Context, sql string, _ ...any) pgx.Row {
	next := s.outcomes[len(s.verbs)]
	s.verbs = append(s.verbs, strings.Fields(sql)[2])
	return row{missing: next == "miss", broken: next == "broken"}
}

func TestASharedConversationIsFoundOpenedOrReadAfterALostRace(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name     string
		outcomes []string
		verbs    []string
	}{
		{"one that exists", []string{"hit"}, []string{"GetSharedConversation"}},
		{"one that is missing", []string{"miss", "hit"}, []string{"GetSharedConversation", "InsertSharedConversation"}},
		{"one another transaction opened first", []string{"miss", "miss", "hit"}, []string{"GetSharedConversation", "InsertSharedConversation", "GetSharedConversation"}},
	} {
		r := &scripted{outcomes: tc.outcomes}
		got, err := subject.OpenShared(t.Context(), dbsqlc.New(r), subject.Dashboard, id(2))
		if err != nil || got != id(9) || !slices.Equal(r.verbs, tc.verbs) {
			t.Errorf("%s = %v, %v after %v, want %v", tc.name, got, err, r.verbs, tc.verbs)
		}
	}
}

func TestASharedConversationThatFailsToOpenKeepsItsCause(t *testing.T) {
	t.Parallel()
	for _, outcomes := range [][]string{{"broken"}, {"miss", "broken"}, {"miss", "miss", "broken"}} {
		_, err := subject.OpenShared(t.Context(), dbsqlc.New(&scripted{outcomes: outcomes}), subject.Dashboard, id(2))
		if err == nil || !strings.Contains(err.Error(), "connection reset") {
			t.Errorf("%v = %v", outcomes, err)
		}
	}
}
