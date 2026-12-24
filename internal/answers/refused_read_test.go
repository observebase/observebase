package answers

import (
	"testing"

	"github.com/jackc/pgx/v5/pgtype"

	"github.com/observebase/observebase/internal/audit"
)

func TestARefusedReadNamesTheRunOfTheAnswerThatWasLoaded(t *testing.T) {
	t.Parallel()
	asked := pgtype.UUID{Bytes: [16]byte{1}, Valid: true}
	for _, tc := range []struct {
		name   string
		loaded Answer
		want   audit.Target
	}{
		{"no row", Answer{}, audit.Target{Kind: "run", ID: asked.String()}},
		{"a row read by its old id", Answer{ID: "run-1", RowID: "row-1", AgentRequestID: "run-1"}, audit.Target{Kind: "run", ID: "run-1"}},
		{"a row with no run of its own", Answer{ID: "row-1", RowID: "row-1"}, audit.Target{Kind: "run", ID: "row-1"}},
	} {
		if got := refusedReadTarget(tc.loaded, asked); got != tc.want {
			t.Errorf("%s: target = %+v, want %+v", tc.name, got, tc.want)
		}
	}
}
