package licensing_test

import (
	"context"
	"errors"
	"fmt"
	"testing"
	"time"

	"github.com/observebase/observebase/ee/licensing"
	"github.com/observebase/observebase/ee/licensing/licensetest"
)

func order(days int, features ...licensing.Feature) licensing.Order {
	return licensing.Order{Customer: "Acme", Features: features, Accounts: 25, StartsAt: issued, EndsAt: issued.AddDate(0, 0, days)}
}

func TestAnIssuedLicenseIsOneTheServerAccepts(t *testing.T) {
	t.Parallel()
	issuer := licensetest.NewIssuer(t)
	l, file, err := issuer.Trust.Issue(t.Context(), licensetest.KeyID, issuer, order(365, licensing.Workspaces), issued.Add(300*time.Millisecond))
	if err != nil {
		t.Fatal(err)
	}
	if opened, err := issuer.Trust.Open(file); err != nil || fmt.Sprint(opened) != fmt.Sprint(l) || l.Accounts != 25 || !l.IssuedAt.Equal(issued) || l.Trial {
		t.Errorf("issued %+v, opened %+v, %v", l, opened, err)
	}
}

func TestATrialKeySignsOnlyShortTrialsAndNoLicenseThatThisVersionCannotServe(t *testing.T) {
	t.Parallel()
	paid := licensetest.NewIssuer(t)
	trial := paid.ForTrials()
	for _, tc := range []struct {
		name   string
		issuer licensetest.Issuer
		order  licensing.Order
		want   string
	}{
		{"a trial of 30 days", trial, order(30, licensing.Workspaces), ""},
		{"a trial of 31 days", trial, order(31, licensing.Workspaces), "trial_limits"},
		{"a paid license without accounts", paid, licensing.Order{Customer: "Acme"}, "invalid_terms"},
	} {
		l, _, err := tc.issuer.Trust.Issue(t.Context(), licensetest.KeyID, tc.issuer, tc.order, issued)
		if reasonOf(t, err) != tc.want || err == nil && !l.Trial {
			t.Errorf("%s = %+v, %v", tc.name, l, err)
		}
	}
	if _, _, err := paid.Trust.Issue(t.Context(), licensetest.KeyID, paid, order(365, "other"), issued); err == nil {
		t.Error("a license was issued for a feature that does not exist")
	}
	if _, _, err := paid.Trust.Issue(t.Context(), "other", paid, order(365, licensing.Workspaces), issued); reasonOf(t, err) != "unknown_key" {
		t.Errorf("a key that is not shipped = %v", err)
	}

	long := licensetest.Terms(issued, year)
	if _, err := trial.Trust.Open(trial.File(t, long)); reasonOf(t, err) != "trial_limits" {
		t.Errorf("the server opened a year signed with a trial key: %v", err)
	}
	other := licensetest.Terms(issued, 24*time.Hour)
	other.Features = append(other.Features, "other")
	if _, err := trial.Trust.Open(trial.File(t, other)); reasonOf(t, err) != "trial_limits" {
		t.Errorf("the server opened a trial of a feature that has none: %v", err)
	}
}

type signerFunc func(ctx context.Context, message []byte) ([]byte, error)

func (sign signerFunc) Sign(ctx context.Context, message []byte) ([]byte, error) {
	return sign(ctx, message)
}

func TestNoFileIsIssuedWhenTheSignatureFailsOrDoesNotVerify(t *testing.T) {
	t.Parallel()
	issuer := licensetest.NewIssuer(t)
	for name, signer := range map[string]signerFunc{
		"a locked key": func(context.Context, []byte) ([]byte, error) { return nil, errors.New("the key is locked") },
		"no signature": func(context.Context, []byte) ([]byte, error) { return nil, nil },
		"another text": func(ctx context.Context, message []byte) ([]byte, error) {
			return issuer.Sign(ctx, append(message, '.'))
		},
		"another signer": licensetest.NewIssuer(t).Sign,
	} {
		if _, file, err := issuer.Trust.Issue(t.Context(), licensetest.KeyID, signer, order(365, licensing.Workspaces), issued); err == nil || file != nil {
			t.Errorf("%s: issued %d bytes, %v", name, len(file), err)
		}
	}
}
