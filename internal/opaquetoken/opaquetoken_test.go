package opaquetoken

import (
	"bytes"
	"crypto/sha256"
	"strings"
	"testing"
)

func TestANewTokenCarriesItsPrefixAndIsStoredOnlyAsItsSHA256(t *testing.T) {
	t.Parallel()
	plain, hash, err := New("obt_")
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(plain, "obt_") || len(plain) != len("obt_")+43 {
		t.Fatalf("token %q has the wrong shape", plain)
	}
	sum := sha256.Sum256([]byte(plain))
	if !bytes.Equal(hash, sum[:]) || !bytes.Equal(Hash(plain), sum[:]) {
		t.Fatalf("hash is not the SHA-256 of the plaintext")
	}
	other, _, err := New("obt_")
	if err != nil || other == plain {
		t.Fatalf("two tokens are equal or failed: %v", err)
	}
	if !Shaped(plain, "obt_") {
		t.Errorf("Shaped refused a fresh token")
	}
}

func TestShapedRefusesAWrongPrefixOrLength(t *testing.T) {
	t.Parallel()
	plain, _, err := New("obk_")
	if err != nil {
		t.Fatal(err)
	}
	for _, tok := range []string{plain[:len(plain)-1], plain + "x", "xxx_" + plain[len("obk_"):], ""} {
		if Shaped(tok, "obk_") {
			t.Errorf("Shaped(%q) = true", tok)
		}
	}
}
