package audit_test

import (
	"crypto/ecdsa"
	"crypto/ed25519"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/x509"
	"encoding/pem"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/observebase/observebase/ee/audit"
)

type keyPair struct{ private, public []byte }

func newKeyPair(t *testing.T) keyPair {
	t.Helper()
	public, private, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	privateDER, err := x509.MarshalPKCS8PrivateKey(private)
	if err != nil {
		t.Fatal(err)
	}
	publicDER, err := x509.MarshalPKIXPublicKey(public)
	if err != nil {
		t.Fatal(err)
	}
	return keyPair{
		private: pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: privateDER}),
		public:  pem.EncodeToMemory(&pem.Block{Type: "PUBLIC KEY", Bytes: publicDER}),
	}
}

func parse(t *testing.T, blocks ...[]byte) *audit.Keys {
	t.Helper()
	var content []byte
	for _, b := range blocks {
		content = append(content, b...)
	}
	keys, err := audit.ParseKeys(content)
	if err != nil {
		t.Fatal(err)
	}
	return keys
}

func TestAKeyFileHoldsOneSigningKeyAndAnyPublicKeys(t *testing.T) {
	t.Parallel()
	a, b := newKeyPair(t), newKeyPair(t)
	if !parse(t, a.private, b.public).Signs() {
		t.Error("a file with a private key does not sign")
	}
	if parse(t, a.public, b.public).Signs() {
		t.Error("a file with only public keys signs")
	}
	other, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	der, err := x509.MarshalPKCS8PrivateKey(other)
	if err != nil {
		t.Fatal(err)
	}
	for name, content := range map[string]string{
		"nothing":          "",
		"no PEM":           "secret-looking text",
		"two private keys": string(a.private) + string(b.private),
		"another kind":     string(pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: der})),
		"another block":    string(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der})),
		"broken bytes":     string(pem.EncodeToMemory(&pem.Block{Type: "PUBLIC KEY", Bytes: []byte("x")})),
	} {
		if _, err := audit.ParseKeys([]byte(content)); err == nil || strings.Contains(err.Error(), "secret-looking") {
			t.Errorf("%s = %v", name, err)
		}
	}
}

func TestTheKeyFileIsReadFromItsSetting(t *testing.T) {
	t.Parallel()
	path := filepath.Join(t.TempDir(), "audit.pem")
	if err := os.WriteFile(path, newKeyPair(t).private, 0o600); err != nil {
		t.Fatal(err)
	}
	from := func(value string) (*audit.Keys, error) {
		return audit.ReadKeys(func(name string) (string, bool) { return value, name == audit.KeyFileSetting })
	}
	if keys, err := from(path); err != nil || !keys.Signs() {
		t.Errorf("from a file = %v", err)
	}
	if keys, err := from(" "); err != nil || keys != nil || keys.Signs() {
		t.Errorf("with no setting = %v, %v", keys, err)
	}
	for _, bad := range []string{path + ".missing", t.TempDir()} {
		if _, err := from(bad); err == nil {
			t.Errorf("%s was read", bad)
		}
	}
}
