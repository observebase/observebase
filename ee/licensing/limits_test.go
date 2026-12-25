package licensing

import (
	"errors"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/observebase/observebase/ee/workspaces"
)

const aDay = 24 * time.Hour

func TestARefusedWorkspaceNamesTheProblemThatHoldsSettings(t *testing.T) {
	t.Parallel()
	now := began.AddDate(1, 0, 0)
	since := func(days time.Duration) *time.Time {
		at := now.Add(-days * aDay)
		return &at
	}
	license := func(endsIn time.Duration) Held {
		return Held{License: License{ID: "a", IssuedAt: began, StartsAt: began, EndsAt: now.Add(endsIn * aDay), Accounts: 10, Features: []Feature{Workspaces}}}
	}
	withdrawn := license(100)
	withdrawn.refused, withdrawn.RefusedSince = true, since(15)
	for _, tc := range []struct {
		name string
		held Held
		over *time.Time
		want string
	}{
		{"ends in 10 days, over for 15", license(10), since(15), "11 accounts are in use"},
		{"ended 5 days ago, over for 15", license(-5), since(15), "11 accounts are in use"},
		{"ended 20 days ago, over for 15", license(-20), since(15), "The license ended on"},
		{"withdrawn 15 days ago, over for 2", withdrawn, since(2), "Observebase withdrew this license."},
	} {
		var refused *workspaces.NotAdmittedError
		err := judge([]Held{tc.held}, now, Accounts{InUse: 11, OverSince: tc.over}).admitWorkspace()
		if !errors.As(err, &refused) || !strings.HasPrefix(refused.Message, tc.want) {
			t.Errorf("%s = %v, want %q", tc.name, err, tc.want)
		}
	}
}

func TestApprovalRulesChangeOnlyUnderALicenseThatCoversThem(t *testing.T) {
	t.Parallel()
	held := func(endsIn time.Duration, features ...Feature) []Held {
		return []Held{{License: License{ID: "a", IssuedAt: began, StartsAt: began, EndsAt: began.Add(endsIn * aDay), Accounts: 10, Features: features}}}
	}
	for _, tc := range []struct {
		name, want string
		held       []Held
	}{
		{"no license", "not_licensed", nil},
		{"a license without them", "not_licensed", held(365, Workspaces)},
		{"a license that covers them", "", held(365, ActionApprovals)},
		{"a license that ended 90 days ago", "license_read_only", held(10, ActionApprovals)},
	} {
		var refused *workspaces.NotAdmittedError
		err := judge(tc.held, began.Add(100*aDay), Accounts{}).mayChangeActionApprovals()
		if got := errors.As(err, &refused); got != (tc.want != "") || got && refused.Code != tc.want {
			t.Errorf("%s = %v, want %q", tc.name, err, tc.want)
		}
	}
}

func codes(s Status) []string {
	out := []string{}
	for _, n := range s.Notices {
		out = append(out, n.Code)
	}
	return out
}

func TestALicenseWarnsThenGivesGraceThenHoldsSettings(t *testing.T) {
	t.Parallel()
	ends := began.AddDate(1, 0, 0)
	paid := Held{License: License{ID: "paid", IssuedAt: began, StartsAt: began, EndsAt: ends, Accounts: 10, Features: []Feature{Workspaces}}}
	trial := paid
	trial.Trial = true
	withdrawnAt := began.Add(100 * aDay)
	gone := paid
	gone.refused, gone.RefusedSince = true, &withdrawnAt
	renewal := paid
	renewal.ID, renewal.IssuedAt, renewal.StartsAt, renewal.EndsAt = "renewal", ends.Add(-40*aDay), ends, ends.AddDate(1, 0, 0)
	over := func(since time.Time) Accounts { return Accounts{InUse: 11, OverSince: &since} }
	within := Accounts{InUse: 10}

	for _, tc := range []struct {
		name     string
		held     []Held
		now      time.Time
		accounts Accounts
		want     []string
		readOnly bool
		from     time.Time
	}{
		{"31 days before the end", []Held{paid}, ends.Add(-31 * aDay), within, nil, false, time.Time{}},
		{"30 days before the end", []Held{paid}, ends.Add(-30 * aDay), within, []string{codeEnding}, false, time.Time{}},
		{"30 days before the end with a renewal", []Held{paid, renewal}, ends.Add(-30 * aDay), within, nil, false, time.Time{}},
		{"a trial 8 days before its end", []Held{trial}, ends.Add(-8 * aDay), within, nil, false, time.Time{}},
		{"a trial 7 days before its end", []Held{trial}, ends.Add(-7 * aDay), within, []string{codeEnding}, false, time.Time{}},
		{"the end", []Held{paid}, ends, within, []string{codeEnded}, false, ends.Add(grace)},
		{"the last second of the grace", []Held{paid}, ends.Add(grace - time.Second), within, []string{codeEnded}, false, ends.Add(grace)},
		{"14 days after the end", []Held{paid}, ends.Add(grace), within, []string{codeEnded}, true, ends.Add(grace)},
		{"a renewal takes over", []Held{paid, renewal}, ends.Add(grace), within, nil, false, time.Time{}},

		{"withdrawn for 13 days", []Held{gone}, withdrawnAt.Add(13 * aDay), within, []string{codeRefused}, false, withdrawnAt.Add(grace)},
		{"withdrawn for 14 days", []Held{gone}, withdrawnAt.Add(grace), within, []string{codeRefused}, true, withdrawnAt.Add(grace)},
		{"withdrawn, then the clock was set back", []Held{gone}, withdrawnAt.Add(-aDay), within, []string{codeRefused}, false, withdrawnAt.Add(-aDay + grace)},

		{"one account over, on day one", []Held{paid}, began.Add(aDay), Accounts{InUse: 11}, []string{codeOverLimit}, false, began.Add(aDay + grace)},
		{"over for 13 days", []Held{paid}, began.Add(14 * aDay), over(began.Add(aDay)), []string{codeOverLimit}, false, began.Add(aDay + grace)},
		{"over for 14 days", []Held{paid}, began.Add(15 * aDay), over(began.Add(aDay)), []string{codeOverLimit}, true, began.Add(aDay + grace)},
		{"back at the limit after 20 days", []Held{paid}, began.Add(21 * aDay), Accounts{InUse: 10, OverSince: &began}, nil, false, time.Time{}},
		{"over since a time a wrong clock wrote", []Held{paid}, began.Add(aDay), over(began.AddDate(5, 0, 0)), []string{codeOverLimit}, false, began.Add(aDay + grace)},
		{"over and ended, the earlier grace counts", []Held{paid}, ends, over(ends.Add(-10 * aDay)), []string{codeEnded, codeOverLimit}, false, ends.Add(4 * aDay)},
	} {
		got := judge(tc.held, tc.now, tc.accounts)
		var from time.Time
		if got.ReadOnlyFrom != nil {
			from = *got.ReadOnlyFrom
		}
		if !slices.Equal(codes(got), tc.want) || got.ReadOnly != tc.readOnly || !from.Equal(tc.from) {
			t.Errorf("%s: %v, read-only %v from %s; want %v, %v from %s", tc.name, codes(got), got.ReadOnly, from, tc.want, tc.readOnly, tc.from)
		}
		var refused *workspaces.NotAdmittedError
		if err := got.admitWorkspace(); errors.As(err, &refused) != tc.readOnly {
			t.Errorf("%s: a new workspace = %v", tc.name, err)
		} else if tc.readOnly && (refused.Code != "license_read_only" || refused.Message == "") {
			t.Errorf("%s: refused with %+v", tc.name, refused)
		}
		if !got.Edition().MultiWorkspace {
			t.Errorf("%s: existing workspaces are not served", tc.name)
		}
	}
	if err := judge(nil, began, Accounts{}).admitWorkspace(); err == nil {
		t.Error("a server without a license takes a new workspace")
	}
	if got := judge(nil, began, Accounts{InUse: 7}); got.Accounts.InUse != 7 || got.ReadOnly {
		t.Errorf("without a license = %+v", got)
	}
}
