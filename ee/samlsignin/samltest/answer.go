package samltest

import (
	"bytes"
	"compress/flate"
	"crypto/rsa"
	"encoding/base64"
	"encoding/xml"
	"io"
	"net/url"
	"testing"
	"time"

	"github.com/beevik/etree"
	"github.com/crewjam/saml"
	dsig "github.com/russellhaering/goxmldsig"
)

func (k KeyPair) GetKeyPair() (*rsa.PrivateKey, []byte, error) { return k.Key, k.Cert, nil }

func ReadRequest(t testing.TB, redirect string) (request saml.AuthnRequest, query url.Values) {
	t.Helper()
	to, err := url.Parse(redirect)
	if err != nil {
		t.Fatal(err)
	}
	query = to.Query()
	packed, err := base64.StdEncoding.DecodeString(query.Get("SAMLRequest"))
	if err != nil {
		t.Fatal(err)
	}
	content, err := io.ReadAll(flate.NewReader(bytes.NewReader(packed)))
	if err != nil {
		t.Fatal(err)
	}
	if err := xml.Unmarshal(content, &request); err != nil {
		t.Fatal(err)
	}
	return request, query
}

func Answer(request saml.AuthnRequest, user, email string, groups ...string) *saml.Response {
	now := time.Now().UTC()
	attribute := func(name string, values ...string) saml.Attribute {
		a := saml.Attribute{Name: name}
		for _, v := range values {
			a.Values = append(a.Values, saml.AttributeValue{Type: "xs:string", Value: v})
		}
		return a
	}
	attributes := []saml.Attribute{attribute("email", email), attribute("displayName", "Pat")}
	if len(groups) > 0 {
		attributes = append(attributes, attribute("groups", groups...))
	}
	return &saml.Response{
		ID: "response-1", InResponseTo: request.ID, Version: "2.0", IssueInstant: now, Destination: request.AssertionConsumerServiceURL,
		Issuer: &saml.Issuer{Value: EntityID}, Status: saml.Status{StatusCode: saml.StatusCode{Value: saml.StatusSuccess}},
		Assertion: &saml.Assertion{
			ID: "assertion-1", Version: "2.0", IssueInstant: now, Issuer: saml.Issuer{Value: EntityID},
			Subject: &saml.Subject{
				NameID: &saml.NameID{Format: string(saml.PersistentNameIDFormat), Value: user},
				SubjectConfirmations: []saml.SubjectConfirmation{{
					Method:                  "urn:oasis:names:tc:SAML:2.0:cm:bearer",
					SubjectConfirmationData: &saml.SubjectConfirmationData{InResponseTo: request.ID, Recipient: request.AssertionConsumerServiceURL, NotOnOrAfter: now.Add(5 * time.Minute)},
				}},
			},
			Conditions: &saml.Conditions{
				NotBefore: now.Add(-time.Minute), NotOnOrAfter: now.Add(5 * time.Minute),
				AudienceRestrictions: []saml.AudienceRestriction{{Audience: saml.Audience{Value: request.Issuer.Value}}},
			},
			AuthnStatements:     []saml.AuthnStatement{{AuthnInstant: now, AuthnContext: saml.AuthnContext{AuthnContextClassRef: &saml.AuthnContextClassRef{Value: "urn:oasis:names:tc:SAML:2.0:ac:classes:Password"}}}},
			AttributeStatements: []saml.AttributeStatement{{Attributes: attributes}},
		},
	}
}

func Sign(t testing.TB, keys KeyPair, method string, el *etree.Element) *etree.Element {
	t.Helper()
	signing := dsig.NewDefaultSigningContext(keys)
	signing.Canonicalizer = dsig.MakeC14N10ExclusiveCanonicalizerWithPrefixList("")
	if err := signing.SetSignatureMethod(method); err != nil {
		t.Fatal(err)
	}
	signature, err := signing.ConstructSignature(el, true)
	if err != nil {
		t.Fatal(err)
	}
	signed := el.Copy()
	signed.InsertChildAt(1, signature)
	return signed
}

func SignedAssertion(t testing.TB, keys KeyPair, response *saml.Response) *etree.Element {
	t.Helper()
	assertion := Sign(t, keys, dsig.RSASHA256SignatureMethod, response.Assertion.Element())
	bare := *response
	bare.Assertion = nil
	el := bare.Element()
	el.AddChild(assertion)
	return el
}

func Encode(t testing.TB, el *etree.Element) string {
	t.Helper()
	doc := etree.NewDocument()
	doc.SetRoot(el.Copy())
	content, err := doc.WriteToBytes()
	if err != nil {
		t.Fatal(err)
	}
	return base64.StdEncoding.EncodeToString(content)
}
