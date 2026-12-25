package samlsignin_test

import (
	"bytes"
	"crypto/x509"
	"encoding/base64"
	"encoding/xml"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/url"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/beevik/etree"
	"github.com/crewjam/saml"
	"github.com/crewjam/saml/xmlenc"
	dsig "github.com/russellhaering/goxmldsig"

	"github.com/observebase/observebase/ee/samlsignin"
	"github.com/observebase/observebase/ee/samlsignin/samltest"
	"github.com/observebase/observebase/pkg/extension"
)

var attempt = extension.SignInAttempt{State: "state-1", Nonce: "nonce-1"}

type fixture struct {
	idp      samltest.KeyPair
	provider *samlsignin.Provider
	request  saml.AuthnRequest
	logs     *bytes.Buffer
}

func settingsFrom(values map[string]string) func(string) (string, bool) {
	return func(name string) (string, bool) { v, ok := values[name]; return v, ok }
}

func start(t *testing.T, expires time.Time, values map[string]string) fixture {
	t.Helper()
	f := fixture{idp: samltest.NewKeyPair(t, expires), logs: &bytes.Buffer{}}
	all := map[string]string{samlsignin.MetadataFileSetting: samltest.MetadataFile(t, samltest.Metadata(f.idp))}
	for name, v := range values {
		all[name] = v
	}
	settings, err := samlsignin.ReadSettings(settingsFrom(all))
	if err != nil {
		t.Fatal(err)
	}
	f.provider = samlsignin.New(settings, &url.URL{Scheme: "https", Host: "observebase.test"}, slog.New(slog.NewTextHandler(f.logs, nil)))
	redirect, err := f.provider.Begin(t.Context(), attempt)
	if err != nil {
		t.Fatal(err)
	}
	f.request, _ = samltest.ReadRequest(t, redirect)
	return f
}

func newFixture(t *testing.T, values map[string]string) fixture {
	t.Helper()
	return start(t, time.Now().Add(time.Hour), values)
}

func (f fixture) finish(t *testing.T, as extension.SignInAttempt, encoded string) (extension.SignInIdentity, error) {
	t.Helper()
	answer := httptest.NewRequest(http.MethodPost, extension.SignInCallbackPath, strings.NewReader(url.Values{"SAMLResponse": {encoded}}.Encode()))
	answer.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	return f.provider.Finish(t.Context(), as, answer)
}

func (f fixture) refused(t *testing.T, name, encoded, reason string) {
	t.Helper()
	f.logs.Reset()
	identity, err := f.finish(t, attempt, encoded)
	if err == nil || !reflect.DeepEqual(identity, extension.SignInIdentity{}) {
		t.Errorf("%s was accepted as %+v", name, identity)
		return
	}
	if got := f.logs.String(); !strings.Contains(got, "reason="+reason+"\n") || strings.Contains(got, "pat") {
		t.Errorf("%s logged %q, want only the reason %s", name, got, reason)
	}
}

func TestARequestGoesToTheProviderWithTheAttemptItAnswers(t *testing.T) {
	t.Parallel()
	for name, signed := range map[string]bool{"unsigned": false, "signed": true} {
		values := map[string]string{}
		if signed {
			values[samlsignin.KeyFileSetting] = samltest.NewKeyPair(t, time.Now().Add(time.Hour)).File(t)
		}
		f := newFixture(t, values)
		redirect, err := f.provider.Begin(t.Context(), attempt)
		if err != nil {
			t.Fatal(err)
		}
		request, query := samltest.ReadRequest(t, redirect)
		if !strings.HasPrefix(redirect, samltest.SignInURL+"?") || query.Get("RelayState") != attempt.State || (query.Get("Signature") != "") != signed {
			t.Errorf("%s redirect = %s", name, redirect)
		}
		if request.AssertionConsumerServiceURL != "https://observebase.test/api/v1/auth/sso/callback" || request.Issuer.Value != "https://observebase.test/saml/metadata" || strings.Contains(request.ID, attempt.Nonce) {
			t.Errorf("%s request = %+v", name, request)
		}
		if label, offered := f.provider.Label(t.Context()); label != "single sign-on" || !offered {
			t.Errorf("label = %q, %v", label, offered)
		}
	}
}

func TestASignedAnswerGivesTheIdentityOfTheUser(t *testing.T) {
	t.Parallel()
	f := newFixture(t, nil)
	want := extension.SignInIdentity{Issuer: samltest.EntityID, Subject: "u-1", Email: "pat@example.com", EmailVerified: true, Name: "Pat", Groups: []string{"ops", "dev"}}
	answer := samltest.Answer(f.request, "u-1", "pat@example.com", "ops", "dev", "ops")
	for name, el := range map[string]*etree.Element{
		"a signed assertion": samltest.SignedAssertion(t, f.idp, answer),
		"a signed response":  samltest.Sign(t, f.idp, dsig.RSASHA256SignatureMethod, answer.Element()),
	} {
		if got, err := f.finish(t, attempt, samltest.Encode(t, el)); err != nil || !reflect.DeepEqual(got, want) {
			t.Errorf("%s = %+v, %v, logged %s", name, got, err, f.logs)
		}
	}
}

func TestAnAnswerThatIsNotForThisSignInIsRefused(t *testing.T) {
	t.Parallel()
	f := newFixture(t, nil)
	old := time.Now().UTC().Add(-time.Hour)
	for _, tc := range []struct {
		name, reason string
		edit         func(*saml.Response)
	}{
		{"an answer to another request", "another_request", func(r *saml.Response) { r.InResponseTo = "id-other" }},
		{"an answer nobody asked for", "another_request", func(r *saml.Response) {
			r.InResponseTo, r.Assertion.Subject.SubjectConfirmations[0].SubjectConfirmationData.InResponseTo = "", ""
		}},
		{"an assertion for another request", "another_request", func(r *saml.Response) {
			r.Assertion.Subject.SubjectConfirmations[0].SubjectConfirmationData.InResponseTo = "id-other"
		}},
		{"another audience", "another_audience", func(r *saml.Response) {
			r.Assertion.Conditions.AudienceRestrictions[0].Audience.Value = "https://other.example/saml/metadata"
		}},
		{"no audience", "another_audience", func(r *saml.Response) { r.Assertion.Conditions.AudienceRestrictions = nil }},
		{"another recipient", "another_destination", func(r *saml.Response) {
			r.Assertion.Subject.SubjectConfirmations[0].SubjectConfirmationData.Recipient = "https://other.example/acs"
		}},
		{"another destination", "another_destination", func(r *saml.Response) { r.Destination = "https://other.example/acs" }},
		{"another issuer", "another_issuer", func(r *saml.Response) { r.Assertion.Issuer.Value = "https://evil.example" }},
		{"an old assertion", "expired", func(r *saml.Response) { r.Assertion.IssueInstant = old }},
		{"ended conditions", "expired", func(r *saml.Response) { r.Assertion.Conditions.NotOnOrAfter = old }},
		{"an ended confirmation", "expired", func(r *saml.Response) {
			r.Assertion.Subject.SubjectConfirmations[0].SubjectConfirmationData.NotOnOrAfter = old
		}},
		{"conditions in the future", "not_yet_valid", func(r *saml.Response) { r.Assertion.Conditions.NotBefore = time.Now().Add(time.Hour) }},
		{"no confirmation", "missing_element", func(r *saml.Response) { r.Assertion.Subject.SubjectConfirmations = nil }},
		{"no authentication", "missing_element", func(r *saml.Response) { r.Assertion.AuthnStatements = nil }},
		{"a failed sign-in", "refused_by_identity_provider", func(r *saml.Response) { r.Status.StatusCode.Value = saml.StatusResponder }},
		{"a user ID that changes every time", "no_stable_user_id", func(r *saml.Response) { r.Assertion.Subject.NameID.Format = string(saml.TransientNameIDFormat) }},
		{"no user ID", "no_stable_user_id", func(r *saml.Response) { r.Assertion.Subject.NameID = nil }},
	} {
		answer := samltest.Answer(f.request, "u-1", "pat@example.com")
		tc.edit(answer)
		f.refused(t, tc.name, samltest.Encode(t, samltest.SignedAssertion(t, f.idp, answer)), tc.reason)
	}
	good := samltest.Encode(t, samltest.SignedAssertion(t, f.idp, samltest.Answer(f.request, "u-1", "pat@example.com")))
	if identity, err := f.finish(t, extension.SignInAttempt{State: "state-2", Nonce: "nonce-2"}, good); err == nil {
		t.Errorf("an answer replayed to a later sign-in was accepted as %+v", identity)
	}
}

func TestAForgedAnswerIsRefused(t *testing.T) {
	t.Parallel()
	f := newFixture(t, nil)
	answer := func() *saml.Response { return samltest.Answer(f.request, "u-1", "pat@example.com") }
	attacker := samltest.NewKeyPair(t, time.Now().Add(time.Hour))
	good := func() *etree.Element { return samltest.SignedAssertion(t, f.idp, answer()) }
	assertionOf := func(response *etree.Element) *etree.Element { return response.FindElement("./Assertion") }
	forged := func() *etree.Element {
		r := samltest.Answer(f.request, "root", "root@example.com", "admins")
		r.Assertion.ID = "assertion-forged"
		return r.Assertion.Element()
	}
	edited := func(edit func(response *etree.Element)) string {
		el := good()
		edit(el)
		return samltest.Encode(t, el)
	}
	sha1 := answer()
	assertion := samltest.Sign(t, f.idp, dsig.RSASHA1SignatureMethod, sha1.Assertion.Element())
	sha1.Assertion = nil
	weak := sha1.Element()
	weak.AddChild(assertion)

	for _, tc := range []struct{ name, encoded, reason string }{
		{"no signature", samltest.Encode(t, answer().Element()), "invalid"},
		{"another key", samltest.Encode(t, samltest.SignedAssertion(t, attacker, answer())), "untrusted_certificate"},
		{"a SHA-1 signature", samltest.Encode(t, weak), "invalid_signature"},
		{"a changed user", edited(func(r *etree.Element) { assertionOf(r).FindElement("./Subject/NameID").SetText("root") }), "invalid_signature"},
		{"a changed attribute", edited(func(r *etree.Element) { assertionOf(r).FindElement(".//AttributeValue").SetText("root@example.com") }), "invalid_signature"},
		{"a removed signature", edited(func(r *etree.Element) {
			assertionOf(r).RemoveChild(assertionOf(r).FindElement("./Signature"))
		}), "invalid"},
		{"a forged assertion before the signed one", edited(func(r *etree.Element) { r.InsertChildAt(assertionOf(r).Index(), forged()) }), "malformed"},
		{"a forged assertion after the signed one", edited(func(r *etree.Element) { r.AddChild(forged()) }), "malformed"},
		{"a forged assertion that wraps the signed one", edited(func(r *etree.Element) {
			signed := assertionOf(r)
			r.RemoveChild(signed)
			outer := forged()
			signature := signed.FindElement("./Signature")
			signed.RemoveChild(signature)
			outer.InsertChildAt(1, signature)
			outer.AddChild(signed)
			r.AddChild(outer)
		}), "invalid_signature"},
		{"a forged assertion with the ID of the signed one", edited(func(r *etree.Element) {
			signed := assertionOf(r)
			r.RemoveChild(signed)
			outer := forged()
			outer.CreateAttr("ID", signed.SelectAttrValue("ID", ""))
			signature := signed.FindElement("./Signature").Copy()
			outer.InsertChildAt(1, signature)
			extensions := etree.NewElement("samlp:Extensions")
			extensions.AddChild(signed)
			r.InsertChildAt(1, extensions)
			r.AddChild(outer)
		}), "invalid_signature"},
		{"not base64", "%%%", "malformed"},
		{"not XML", base64.StdEncoding.EncodeToString([]byte("<a")), "malformed"},
		{"an entity declaration", base64.StdEncoding.EncodeToString([]byte(`<!DOCTYPE a [<!ENTITY x SYSTEM "file:///etc/passwd">]><a>&x;</a>`)), "malformed"},
		{"nothing", "", "malformed"},
	} {
		f.refused(t, tc.name, tc.encoded, tc.reason)
	}
}

func TestACommentNeverShortensTheUserID(t *testing.T) {
	t.Parallel()
	f := newFixture(t, nil)
	el := samltest.SignedAssertion(t, f.idp, samltest.Answer(f.request, "root.evil", "pat@example.com"))
	id := el.FindElement("./Assertion/Subject/NameID")
	id.SetText("root")
	id.CreateComment("")
	id.CreateText(".evil")
	got, err := f.finish(t, attempt, samltest.Encode(t, el))
	if err != nil || got.Subject != "root.evil" {
		t.Errorf("subject = %q, %v, logged %s", got.Subject, err, f.logs)
	}
}

func TestAnEndedCertificateOfTheProviderIsRefused(t *testing.T) {
	t.Parallel()
	f := start(t, time.Now().Add(-time.Hour), nil)
	f.refused(t, "an ended certificate", samltest.Encode(t, samltest.SignedAssertion(t, f.idp, samltest.Answer(f.request, "u-1", "pat@example.com"))), "certificate_not_valid_now")
}

func TestAnArtifactIsNeverFetched(t *testing.T) {
	t.Parallel()
	f := newFixture(t, nil)
	answer := httptest.NewRequest(http.MethodPost, extension.SignInCallbackPath+"?SAMLart=AAQAAA", strings.NewReader("SAMLart=AAQAAA"))
	answer.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	if identity, err := f.provider.Finish(t.Context(), attempt, answer); err == nil || !strings.Contains(f.logs.String(), "reason=malformed") {
		t.Errorf("an artifact gave %+v, logged %s", identity, f.logs)
	}
}

func TestAnEncryptedAssertionNeedsTheKeyAndASignature(t *testing.T) {
	t.Parallel()
	own := samltest.NewKeyPair(t, time.Now().Add(time.Hour))
	f := newFixture(t, map[string]string{samlsignin.KeyFileSetting: own.File(t)})
	encrypted := func(cipher xmlenc.BlockCipher, assertion *etree.Element) *etree.Element {
		doc := etree.NewDocument()
		doc.SetRoot(assertion)
		content, err := doc.WriteToBytes()
		if err != nil {
			t.Fatal(err)
		}
		encrypter := xmlenc.OAEP()
		encrypter.BlockCipher = cipher
		certificate, err := x509.ParseCertificate(own.Cert)
		if err != nil {
			t.Fatal(err)
		}
		data, err := encrypter.Encrypt(certificate, content, nil)
		if err != nil {
			t.Fatal(err)
		}
		data.CreateAttr("Type", "http://www.w3.org/2001/04/xmlenc#Element")
		response := samltest.Answer(f.request, "u-1", "pat@example.com")
		response.Assertion = nil
		el := response.Element()
		el.CreateElement("saml:EncryptedAssertion").AddChild(data)
		return el
	}
	assertion := func() *etree.Element { return samltest.Answer(f.request, "u-1", "pat@example.com").Assertion.Element() }
	signed := func() *etree.Element { return samltest.Sign(t, f.idp, dsig.RSASHA256SignatureMethod, assertion()) }
	if got, err := f.finish(t, attempt, samltest.Encode(t, encrypted(xmlenc.AES256GCM, signed()))); err != nil || got.Subject != "u-1" {
		t.Errorf("an encrypted signed assertion = %+v, %v, logged %s", got, err, f.logs)
	}
	f.refused(t, "an encrypted assertion without a signature", samltest.Encode(t, encrypted(xmlenc.AES256GCM, assertion())), "invalid")
	f.refused(t, "a CBC cipher in an unsigned response", samltest.Encode(t, encrypted(xmlenc.AES256CBC, signed())), "invalid_signature")
}

func TestTheUserIsReadFromTheNamedAttributes(t *testing.T) {
	t.Parallel()
	f := newFixture(t, map[string]string{samlsignin.IDAttributeSetting: "uid", samlsignin.GroupsAttributeSetting: "roles", samlsignin.LabelSetting: "Example SSO"})
	answer := samltest.Answer(f.request, "u-1", "", "ops")
	answer.Assertion.Subject.NameID = &saml.NameID{Format: string(saml.EmailAddressNameIDFormat), Value: "pat@example.com"}
	add := func(name string, values ...string) {
		a := saml.Attribute{Name: name}
		for _, v := range values {
			a.Values = append(a.Values, saml.AttributeValue{Value: v})
		}
		answer.Assertion.AttributeStatements[0].Attributes = append(answer.Assertion.AttributeStatements[0].Attributes, a)
	}
	add("uid", " 42 ")
	add("http://schemas.microsoft.com/claims/groups.link", "https://graph.example/groups")
	got, err := f.finish(t, attempt, samltest.Encode(t, samltest.SignedAssertion(t, f.idp, answer)))
	want := extension.SignInIdentity{Issuer: samltest.EntityID, Subject: "42", Email: "pat@example.com", EmailVerified: true, Name: "Pat", GroupsLeftOut: true}
	if err != nil || !reflect.DeepEqual(got, want) {
		t.Errorf("identity = %+v, %v, logged %s", got, err, f.logs)
	}
	if label, _ := f.provider.Label(t.Context()); label != "Example SSO" {
		t.Errorf("label = %q", label)
	}
	add("uid", "43")
	f.refused(t, "two user IDs", samltest.Encode(t, samltest.SignedAssertion(t, f.idp, answer)), "no_stable_user_id")
}

func TestTheServerPublishesItsMetadata(t *testing.T) {
	t.Parallel()
	f := newFixture(t, map[string]string{samlsignin.KeyFileSetting: samltest.NewKeyPair(t, time.Now().Add(time.Hour)).File(t)})
	mount, err := f.provider.Metadata()
	if err != nil {
		t.Fatal(err)
	}
	w := httptest.NewRecorder()
	mount.Handler.ServeHTTP(w, httptest.NewRequest(http.MethodGet, mount.Path, nil))
	var got saml.EntityDescriptor
	if err := xml.Unmarshal(w.Body.Bytes(), &got); err != nil || got.EntityID != "https://observebase.test/saml/metadata" {
		t.Fatalf("metadata = %s, %v", w.Body, err)
	}
	role := got.SPSSODescriptors[0]
	if services := role.AssertionConsumerServices; len(services) != 1 || services[0].Binding != saml.HTTPPostBinding || services[0].Location != "https://observebase.test"+extension.SignInCallbackPath || len(role.KeyDescriptors) != 2 || strings.Contains(w.Body.String(), "PRIVATE") {
		t.Errorf("role = %+v", role)
	}
	w = httptest.NewRecorder()
	mount.Handler.ServeHTTP(w, httptest.NewRequest(http.MethodPost, mount.Path, nil))
	if w.Code != http.StatusMethodNotAllowed {
		t.Errorf("a post = %d", w.Code)
	}
}

func TestSignInWithoutALicenseIsNotOffered(t *testing.T) {
	t.Parallel()
	var off samlsignin.NotLicensed
	if _, offered := off.Label(t.Context()); offered {
		t.Error("offered")
	}
	if _, err := off.Begin(t.Context(), attempt); err == nil {
		t.Error("began")
	}
	if _, err := off.Finish(t.Context(), attempt, nil); err == nil {
		t.Error("finished")
	}
}
