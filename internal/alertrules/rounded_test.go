package alertrules

import "testing"

func TestAValueIsRoundedOnItsSideOfTheThreshold(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		value, threshold float64
		want             string
	}{
		{17.1757, 2, "17.2"},
		{0.0545455, 1, "0.0545"},
		{2.0004, 2, "2.0004"},
		{1.99996, 2, "1.99996"},
		{2, 2, "2"},
		{0, 1, "0"},
		{-17.1757, 2, "-17.2"},
		{1234.4, 5, "1234"},
		{1234567.4, 1e6, "1234567"},
	} {
		if got := rounded(tc.value, tc.threshold); got != tc.want {
			t.Errorf("rounded(%v, %v) = %s, want %s", tc.value, tc.threshold, got, tc.want)
		}
	}
}
