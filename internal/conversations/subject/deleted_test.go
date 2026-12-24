package subject_test

import (
	"strings"
	"testing"

	"github.com/jackc/pgx/v5/pgtype"

	"github.com/observebase/observebase/internal/conversations/subject"
	"github.com/observebase/observebase/internal/db/dbsqlc"
)

func TestADeletedSubjectDeletesItsSharedConversationsBeforeItGoes(t *testing.T) {
	t.Parallel()
	for _, kind := range []subject.Kind{subject.Dashboard, subject.Observation, subject.Agent} {
		r := &recorder{}
		q := dbsqlc.New(r)
		if err := subject.Deleting(t.Context(), q, kind, id(1)); err != nil {
			t.Fatal(err)
		}
		if len(r.execs) != 1 || !strings.HasPrefix(r.execs[0], "-- name: DeleteSharedConversationsOfSubject") {
			t.Errorf("%s ran %q before its delete", kind, r.execs)
		}
	}
}

func TestADeletedAnnotationDropsItsMessagesFromAConversationThatStays(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name      string
		dashboard pgtype.UUID
		kind      subject.Kind
	}{
		{"on a dashboard", id(1), subject.Dashboard},
		{"off any dashboard, Home's", pgtype.UUID{}, subject.Home},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			r := &recorder{}
			q := dbsqlc.New(r)
			d, err := subject.DeletingAnnotation(t.Context(), q, tc.dashboard)
			if err != nil {
				t.Fatal(err)
			}
			if err := d.Done(t.Context(), q); err != nil {
				t.Fatal(err)
			}
			if len(r.args) != 1 || r.args[0][0] != string(tc.kind) || r.args[0][1] != tc.dashboard {
				t.Errorf("looked up %v, want %s %v", r.args, tc.kind, tc.dashboard)
			}
			if len(r.execs) != 1 || !strings.HasPrefix(r.execs[0], "-- name: DeleteMessagesOfDeletedThreads") {
				t.Errorf("ran %q", r.execs)
			}
		})
	}
}

func TestAnAnnotationWithNoConversationHasNothingToForget(t *testing.T) {
	t.Parallel()
	r := &recorder{missing: "conversations"}
	q := dbsqlc.New(r)
	d, err := subject.DeletingAnnotation(t.Context(), q, id(1))
	if err != nil {
		t.Fatal(err)
	}
	if err := d.Done(t.Context(), q); err != nil || len(r.execs) != 0 {
		t.Errorf("done = %v, ran %q", err, r.execs)
	}
}

func TestADeletionReportsAFailedReadOrWrite(t *testing.T) {
	t.Parallel()
	if _, err := subject.DeletingAnnotation(t.Context(), dbsqlc.New(&recorder{broken: true}), id(1)); err == nil {
		t.Error("a failed read was not reported")
	}
	if err := subject.Deleting(t.Context(), dbsqlc.New(&recorder{execFails: true}), subject.Dashboard, id(1)); err == nil {
		t.Error("a failed delete was not reported")
	}
	r := &recorder{execFails: true}
	q := dbsqlc.New(r)
	d, err := subject.DeletingAnnotation(t.Context(), q, id(1))
	if err != nil {
		t.Fatal(err)
	}
	if err := d.Done(t.Context(), q); err == nil {
		t.Error("a failed write was not reported")
	}
}
