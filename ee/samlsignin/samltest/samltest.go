package samltest

import (
	"crypto/rand"
	"crypto/rsa"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/base64"
	"encoding/pem"
	"encoding/xml"
	"math/big"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/crewjam/saml"
)

const (
	EntityID  = "https://idp.example/saml"
	SignInURL = "https://idp.example/sso"
)

type KeyPair struct {
	Key  *rsa.PrivateKey
	Cert []byte
}

func NewKeyPair(t testing.TB, expires time.Time) KeyPair {
	t.Helper()
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	template := &x509.Certificate{SerialNumber: big.NewInt(1), Subject: pkix.Name{CommonName: "saml test"}, NotBefore: time.Now().Add(-48 * time.Hour), NotAfter: expires}
	cert, err := x509.CreateCertificate(rand.Reader, template, template, key.Public(), key)
	if err != nil {
		t.Fatal(err)
	}
	return KeyPair{Key: key, Cert: cert}
}

func (k KeyPair) File(t testing.TB) string {
	t.Helper()
	der, err := x509.MarshalPKCS8PrivateKey(k.Key)
	if err != nil {
		t.Fatal(err)
	}
	content := append(pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: der}), pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: k.Cert})...)
	return WriteFile(t, "saml.pem", content)
}

func WriteFile(t testing.TB, name string, content []byte) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), name)
	if err := os.WriteFile(path, content, 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

func Metadata(keys KeyPair) *saml.EntityDescriptor {
	role := saml.IDPSSODescriptor{SingleSignOnServices: []saml.Endpoint{{Binding: saml.HTTPRedirectBinding, Location: SignInURL}}}
	role.ProtocolSupportEnumeration = "urn:oasis:names:tc:SAML:2.0:protocol"
	role.KeyDescriptors = []saml.KeyDescriptor{{Use: "signing", KeyInfo: saml.KeyInfo{X509Data: saml.X509Data{X509Certificates: []saml.X509Certificate{{Data: base64.StdEncoding.EncodeToString(keys.Cert)}}}}}}
	return &saml.EntityDescriptor{EntityID: EntityID, IDPSSODescriptors: []saml.IDPSSODescriptor{role}}
}

func MetadataFile(t testing.TB, metadata *saml.EntityDescriptor) string {
	t.Helper()
	content, err := xml.Marshal(metadata)
	if err != nil {
		t.Fatal(err)
	}
	return WriteFile(t, "idp.xml", content)
}
