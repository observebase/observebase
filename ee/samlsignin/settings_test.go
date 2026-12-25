package samlsignin_test

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/x509"
	"encoding/pem"
	"errors"
	"math/big"
	"strings"
	"testing"
	"time"

	"github.com/crewjam/saml"

	"github.com/observebase/observebase/ee/samlsignin"
	"github.com/observebase/observebase/ee/samlsignin/samltest"
)

func TestASettingThatCannotWorkIsRefusedByName(t *testing.T) {
	t.Parallel()
	keys := samltest.NewKeyPair(t, time.Now().Add(time.Hour))
	metadata := func(edit func(*saml.EntityDescriptor)) string {
		m := samltest.Metadata(keys)
		edit(m)
		return samltest.MetadataFile(t, m)
	}
	good := metadata(func(*saml.EntityDescriptor) {})
	other := samltest.NewKeyPair(t, time.Now().Add(time.Hour))
	mixed := samltest.KeyPair{Key: keys.Key, Cert: other.Cert}
	for _, tc := range []struct {
		name, metadata string
		setting, value string
		refused, want  string
	}{
		{"nothing", "", "", "", "", ""},
		{"metadata alone", good, "", "", "", ""},
		{"a key", good, samlsignin.KeyFileSetting, keys.File(t), "", ""},
		{"a setting without metadata", "", samlsignin.LabelSetting, "SSO", samlsignin.LabelSetting, "only when"},
		{"a missing file", "/nonexistent/idp.xml", "", "", samlsignin.MetadataFileSetting, "cannot be read"},
		{"a folder", t.TempDir(), "", "", samlsignin.MetadataFileSetting, "cannot be read"},
		{"a huge file", samltest.WriteFile(t, "idp.xml", make([]byte, 1<<20+1)), "", "", samlsignin.MetadataFileSetting, "1 MiB"},
		{"a list of providers", samltest.WriteFile(t, "idp.xml", []byte(`<EntitiesDescriptor xmlns="urn:oasis:names:tc:SAML:2.0:metadata"/>`)), "", "", samlsignin.MetadataFileSetting, "EntityDescriptor"},
		{"no entity ID", metadata(func(m *saml.EntityDescriptor) { m.EntityID = "" }), "", "", samlsignin.MetadataFileSetting, "exactly one"},
		{"no provider", metadata(func(m *saml.EntityDescriptor) { m.IDPSSODescriptors = nil }), "", "", samlsignin.MetadataFileSetting, "exactly one"},
		{"no certificate", metadata(func(m *saml.EntityDescriptor) { m.IDPSSODescriptors[0].KeyDescriptors[0].Use = "encryption" }), "", "", samlsignin.MetadataFileSetting, "signing certificate"},
		{"no redirect", metadata(func(m *saml.EntityDescriptor) {
			m.IDPSSODescriptors[0].SingleSignOnServices[0].Binding = saml.HTTPPostBinding
		}), "", "", samlsignin.MetadataFileSetting, "HTTP-Redirect"},
		{"an FTP address", metadata(func(m *saml.EntityDescriptor) {
			m.IDPSSODescriptors[0].SingleSignOnServices[0].Location = "ftp://idp.example/sso"
		}), "", "", samlsignin.MetadataFileSetting, "not valid"},
		{"a long label", good, samlsignin.LabelSetting, strings.Repeat("x", 65), samlsignin.LabelSetting, "64"},
		{"a missing key", good, samlsignin.KeyFileSetting, "/nonexistent/key.pem", samlsignin.KeyFileSetting, "cannot be read"},
		{"a key with another certificate", good, samlsignin.KeyFileSetting, mixed.File(t), samlsignin.KeyFileSetting, "belongs to it"},
		{"an elliptic key", good, samlsignin.KeyFileSetting, ellipticKey(t), samlsignin.KeyFileSetting, "RSA"},
	} {
		settings, err := samlsignin.ReadSettings(settingsFrom(map[string]string{samlsignin.MetadataFileSetting: tc.metadata, tc.setting: tc.value}))
		var refused *samlsignin.SettingError
		switch {
		case tc.refused == "":
			if err != nil || (settings != nil) != (tc.metadata != "") {
				t.Errorf("%s = %v, %v", tc.name, settings, err)
			}
		case !errors.As(err, &refused) || refused.Setting != tc.refused || !strings.Contains(err.Error(), tc.want):
			t.Errorf("%s = %v, want %s and %q", tc.name, err, tc.refused, tc.want)
		}
	}
}

func ellipticKey(t *testing.T) string {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	template := &x509.Certificate{SerialNumber: big.NewInt(1), NotAfter: time.Now().Add(time.Hour)}
	cert, err := x509.CreateCertificate(rand.Reader, template, template, key.Public(), key)
	if err != nil {
		t.Fatal(err)
	}
	der, err := x509.MarshalPKCS8PrivateKey(key)
	if err != nil {
		t.Fatal(err)
	}
	return samltest.WriteFile(t, "ec.pem", append(pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: der}), pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: cert})...))
}

func settingsFrom(values map[string]string) func(string) (string, bool) {
	return func(name string) (string, bool) { v, ok := values[name]; return v, ok }
}
