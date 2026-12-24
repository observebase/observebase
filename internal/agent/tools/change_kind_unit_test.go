package tools

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5/pgtype"

	"github.com/observebase/observebase/internal/auth"
	"github.com/observebase/observebase/internal/revisions"
)

type fakeRunKinds struct {
	err   error
	asked []string
}

func (f *fakeRunKinds) ChangeKind(_ context.Context, _ auth.Principal, _ pgtype.UUID, _ int, kind string) error {
	f.asked = append(f.asked, kind)
	return f.err
}

func TestChangeKindTakesOnlyAKindTheRunOffersAndSaysWhyItWasRefused(t *testing.T) {
	t.Parallel()
	const id = "01a264bc-a787-7d32-88a7-77d7f063624a"
	broken := errors.New("postgres is gone")
	for name, tc := range map[string]struct {
		offered []string
		kind    string
		refusal error
		code    string
		failed  error
		asked   int
	}{
		"an offered kind":          {offered: []string{"investigate"}, kind: "investigate", asked: 1},
		"a kind that is not open":  {offered: []string{"investigate"}, kind: "revise", code: "invalid_request"},
		"a run that keeps its own": {kind: "investigate", code: codeNotInThisRun},
		"a run that saved":         {offered: []string{"investigate"}, kind: "investigate", refusal: revisions.ErrKindSettled, code: codeKindRefused, asked: 1},
		"no access":                {offered: []string{"revise"}, kind: "revise", refusal: revisions.ErrForbidden, code: codeKindRefused, asked: 1},
		"a failed server":          {offered: []string{"revise"}, kind: "revise", refusal: broken, failed: broken, asked: 1},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			kinds := &fakeRunKinds{err: tc.refusal}
			r := New(Deps{RunKinds: kinds})
			ctx := WithRun(t.Context(), Run{RequestID: id, ClaimEpoch: 3, KindChanges: tc.offered})
			res, err := r.changeKind(ctx, json.RawMessage(`{"kind":"`+tc.kind+`"}`))
			if !errors.Is(err, tc.failed) || len(kinds.asked) != tc.asked {
				t.Fatalf("err = %v, asked %v", err, kinds.asked)
			}
			if tc.failed != nil {
				return
			}
			if res.IsError != (tc.code != "") || tc.code != "" && !strings.Contains(fmt.Sprint(res.Content), tc.code) {
				t.Errorf("result = %+v, want code %q", res, tc.code)
			}
		})
	}
}

func TestChangeKindIsOfferedOnlyWhileTheRunMayStillChange(t *testing.T) {
	t.Parallel()
	tool := toolByName(t, registry(false), nameChangeKind)
	for _, run := range runShapes() {
		if got, want := tool.OfferedInRun(run), len(run.KindChanges) > 0; got != want {
			t.Errorf("change_kind offered = %v in %+v", got, run)
		}
	}
}
