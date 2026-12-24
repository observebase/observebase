package tools

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"testing"
	"time"

	"github.com/observebase/observebase/internal/claims"
	"github.com/observebase/observebase/internal/revisions"
	"github.com/observebase/observebase/internal/transcript"
)

type offeringClaims struct {
	failingClaims
	offer claims.Offer
	input *transcript.RunInput
	read  *revisions.Request
}

func (o *offeringClaims) Claim(context.Context, claims.Claimer, time.Duration) (claims.Offer, error) {
	return o.offer, nil
}

func (o *offeringClaims) ClaimedRun(ctx context.Context, _ claims.Claimer, id string, attempt, epoch int) (context.Context, revisions.Request, error) {
	return ctx, revisions.Request{ID: id, Attempt: attempt, ClaimEpoch: epoch}, o.err
}

func (o *offeringClaims) Input(_ context.Context, req revisions.Request) *transcript.RunInput {
	o.read = &req
	return o.input
}

func claimRunAnswer(t *testing.T, c *offeringClaims) (map[string]json.RawMessage, Result) {
	t.Helper()
	r := New(Deps{Logger: slog.New(slog.DiscardHandler), Claims: c, RunSessions: c})
	ctx := claims.WithClaimer(t.Context(), claims.Claimer{Kind: revisions.AssignServiceAccount, ID: "sa"})
	res, err := r.CallClaim(ctx, "claim_run", json.RawMessage(`{"wait_seconds":0}`))
	if err != nil {
		t.Fatal(err)
	}
	raw, err := json.Marshal(res.Content)
	if err != nil {
		t.Fatal(err)
	}
	var body map[string]json.RawMessage
	if err := json.Unmarshal(raw, &body); err != nil {
		t.Fatal(err)
	}
	return body, res
}

func TestAClaimedRunCarriesItsInputAsNullWhenThereIsNone(t *testing.T) {
	t.Parallel()
	run := &claims.OfferedRun{ID: "r1", Attempt: 2, ClaimEpoch: 3}
	given := &transcript.RunInput{Version: transcript.Version}
	given.Run.ID = "r1"

	c := &offeringClaims{offer: claims.Offer{Run: run}, input: given}
	body, res := claimRunAnswer(t, c)
	var in transcript.RunInput
	if res.IsError || json.Unmarshal(body["run_input"], &in) != nil || in.Run.ID != "r1" || in.Version != transcript.Version {
		t.Errorf("claim = %v, run_input %s", res.Content, body["run_input"])
	}
	if c.read == nil || c.read.ID != "r1" || c.read.Attempt != 2 || c.read.ClaimEpoch != 3 {
		t.Errorf("the input was read for %+v", c.read)
	}

	none := &offeringClaims{offer: claims.Offer{Run: run}}
	if body, _ := claimRunAnswer(t, none); string(body["run_input"]) != "null" || body["run"] == nil {
		t.Errorf("a claim with no input = %v", body)
	}

	waiting := &offeringClaims{input: given}
	body, res = claimRunAnswer(t, waiting)
	if _, has := body["run_input"]; has || res.IsError || waiting.read != nil {
		t.Errorf("no run waiting = %v, read %+v", body, waiting.read)
	}
}

func TestAClaimWhoseRunCannotBeReadAgainStillReportsTheClaimedRun(t *testing.T) {
	t.Parallel()
	run := &claims.OfferedRun{ID: "r1", Attempt: 2, ClaimEpoch: 3}
	c := &offeringClaims{failingClaims: failingClaims{err: errors.New("database unavailable")}, offer: claims.Offer{Run: run}, input: &transcript.RunInput{}}
	body, res := claimRunAnswer(t, c)
	if res.IsError || body["run"] == nil || string(body["run_input"]) != "null" || c.read != nil {
		t.Errorf("claim = %v, run_input %s, read %+v", res.Content, body["run_input"], c.read)
	}
}
