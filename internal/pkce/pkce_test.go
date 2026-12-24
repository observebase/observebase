package pkce

import (
	"strings"
	"testing"
)

const (
	verifier  = "dBjftJeZ4CVP-mB92K27uhbUJU1p1r_wW1gFWw0eWYk"
	challenge = "roZp3U1RTug-PMbMWN4Ihczk_WW2r3icDyJEBoCA56Q"
)

func TestMatchesOnlyTheVerifierOfTheChallenge(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name, verifier, challenge string
		want                      bool
	}{
		{"its verifier", verifier, challenge, true},
		{"another verifier", verifier[:len(verifier)-1] + "l", challenge, false},
		{"too short", verifier[:42], challenge, false},
		{"too long", strings.Repeat("a", 129), challenge, false},
		{"a character a verifier never has", verifier[:42] + "+", challenge, false},
	}
	for _, c := range cases {
		if got := Matches(c.verifier, c.challenge); got != c.want {
			t.Errorf("%s: Matches = %v, want %v", c.name, got, c.want)
		}
	}
}

func TestValidChallengeTakesOnlyAnS256Value(t *testing.T) {
	t.Parallel()
	cases := map[string]bool{
		challenge:               true,
		challenge[:42]:          false,
		challenge + "A":         false,
		challenge[:42] + "=":    false,
		strings.Repeat("_", 43): true,
		strings.Repeat("~", 43): false,
	}
	for challenge, want := range cases {
		if got := ValidChallenge(challenge); got != want {
			t.Errorf("ValidChallenge(%q) = %v, want %v", challenge, got, want)
		}
	}
}
