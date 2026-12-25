package licensing

import (
	"slices"
	"testing"
	"time"
)

func TestTheNewestIssuedLicenseThatRunsIsInUse(t *testing.T) {
	t.Parallel()
	now := began
	days := func(n int) time.Time { return now.AddDate(0, 0, n) }
	held := func(id string, issuedAt, startsAt, endsAt int) Held {
		return Held{License: License{ID: id, IssuedAt: days(issuedAt), StartsAt: days(startsAt), EndsAt: days(endsAt), Features: []Feature{Workspaces}}}
	}
	refused := held("refused", -5, -5, 100)
	refused.refused = true
	long, short := held("long", -100, -100, 300), held("short", -10, -10, 50)
	over, renewal := held("over", -400, -400, -30), held("renewal", -1, 20, 385)
	trial := held("trial", -1, -1, 20)
	trial.Trial = true
	for _, tc := range []struct {
		name          string
		held          []Held
		current, next string
		state         State
		notices       []string
	}{
		{"none", nil, "", "", Unlicensed, nil},
		{"one", []Held{long}, "long", "", Active, nil},
		{"the newer of two that run", []Held{short, long}, "short", "", Active, nil},
		{"one that runs before a newer one that ended", []Held{long, held("newer", -9, -9, -1)}, "long", "", Active, nil},
		{"one that runs before a refused one", []Held{refused, long}, "long", "", Active, nil},
		{"an ended one", []Held{over}, "over", "", Ended, []string{codeEnded}},
		{"a refused one", []Held{refused}, "refused", "", Refused, []string{codeRefused}},
		{"a renewal waits for its start", []Held{renewal, long}, "long", "renewal", Active, nil},
		{"only one that has not started", []Held{renewal}, "", "renewal", Unlicensed, []string{codeNotStarted}},
		{"a paid one before a newer trial", []Held{long, trial}, "long", "", Active, nil},
		{"a trial that runs before an ended one", []Held{over, trial}, "trial", "", Active, nil},
		{"two issued at once", []Held{held("a", -1, -1, 50), held("b", -1, -1, 50)}, "b", "", Active, nil},
	} {
		for _, order := range [][]Held{tc.held, reversed(tc.held)} {
			got := judge(order, now, Accounts{})
			var notices []string
			for _, n := range got.Notices {
				notices = append(notices, n.Code)
			}
			if idOf(got.Current) != tc.current || idOf(got.Next) != tc.next || got.State != tc.state || !slices.Equal(notices, tc.notices) {
				t.Errorf("%s: %s then %s, %s, %v", tc.name, idOf(got.Current), idOf(got.Next), got.State, notices)
			}
			if multi := got.Edition().MultiWorkspace; multi != (tc.current != "") {
				t.Errorf("%s: several workspaces = %v", tc.name, multi)
			}
		}
	}
	other := long
	other.Features = []Feature{"other"}
	if judge([]Held{other}, now, Accounts{}).Edition().MultiWorkspace {
		t.Error("a license without the feature allows several workspaces")
	}
	last := judge([]Held{held("x", -5, -5, 0)}, now.Add(-time.Second), Accounts{})
	if last.State != Active || judge([]Held{held("x", -5, -5, 0)}, now, Accounts{}).State != Ended {
		t.Error("a license runs up to its end and not at it")
	}
}

func reversed(held []Held) []Held {
	out := slices.Clone(held)
	slices.Reverse(out)
	return out
}

func idOf(h *Held) string {
	if h == nil {
		return ""
	}
	return h.ID
}

func TestTheReadableStatusHasDatesLimitsAndProblemsAndNeverTheCustomer(t *testing.T) {
	t.Parallel()
	in := func(id string, startsIn, endsIn int) *Held {
		return &Held{Source: FromFile, License: License{ID: id, Customer: "Acme Corp", Accounts: 50, StartsAt: began.AddDate(0, 0, startsIn), EndsAt: began.AddDate(0, 0, endsIn)}}
	}
	current, next := in("lic_1", 0, 10), in("lic_2", 10, 20)
	got := Status{State: Active, Current: current, Next: next, Notices: []Problem{{Code: codeOlder, What: "Acme Corp"}}}.Lines()
	want := []string{
		"state: active",
		"in use: lic_1, loaded from file", "in use, runs: " + day(current.StartsAt) + " to " + day(current.EndsAt), "in use, accounts: 50",
		"starts next: lic_2, loaded from file", "starts next, runs: " + day(next.StartsAt) + " to " + day(next.EndsAt), "starts next, accounts: 50",
		"problem: older",
	}
	if !slices.Equal(got, want) {
		t.Errorf("lines = %q, want %q", got, want)
	}
	if got := (Status{State: Unlicensed}).Lines(); !slices.Equal(got, []string{"state: unlicensed"}) {
		t.Errorf("without a license = %q", got)
	}
}
