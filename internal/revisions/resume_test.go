package revisions

import (
	"slices"
	"testing"
)

func TestARefusedProviderKeyIsNeverResumableBecauseItFailsTheSameWay(t *testing.T) {
	t.Parallel()
	investigation := runFacts{state: StateFailed, source: SourceInvestigate, requester: true, mayStart: true}
	question := runFacts{state: StateFailed, source: SourceObservebase, requester: true, mayStart: true, inChat: true, madeCalls: true}
	for _, c := range []struct {
		name  string
		facts runFacts
	}{
		{"an investigation", investigation},
		{"a chat question that read something", question},
	} {
		for _, failure := range []FailureCode{FailureRateLimited, FailureProviderError, FailureCallTimeout} {
			facts := c.facts
			facts.failure = failure
			if !slices.Contains(allowedActions(facts), ActionResume) {
				t.Errorf("%s failed with %s does not offer resume", c.name, failure)
			}
		}
		facts := c.facts
		facts.failure = FailureProviderAuth
		allowed := allowedActions(facts)
		if slices.Contains(allowed, ActionResume) || slices.Contains(allowed, ActionContinue) || slices.Contains(allowed, ActionConclude) {
			t.Errorf("%s failed with provider_auth offers %v", c.name, allowed)
		}
		if got := facts.reasonAgainst(ActionResume); got != ReasonFailureCode {
			t.Errorf("%s: the reason resume is refused = %q, want %q", c.name, got, ReasonFailureCode)
		}
		if !slices.Contains(allowed, ActionRetry) {
			t.Errorf("%s failed with provider_auth no longer offers retry for after the key is replaced: %v", c.name, allowed)
		}
	}
}
