package samlsignin

import (
	"context"
	"crypto/rsa"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/xml"
	"errors"
	"log/slog"
	"net/http"
	"net/url"
	"slices"
	"strings"

	"github.com/crewjam/saml"
	dsig "github.com/russellhaering/goxmldsig"

	"github.com/observebase/observebase/pkg/extension"
)

const (
	MetadataPath = "/saml/metadata"

	groupsElsewhereAttribute = "http://schemas.microsoft.com/claims/groups.link"
)

var (
	errRefused     = errors.New("the SAML answer was refused")
	errNotLicensed = errors.New("the license does not cover SAML sign-in")
)

type Provider struct {
	settings *Settings
	sp       saml.ServiceProvider
	logger   *slog.Logger
}

func New(settings *Settings, public *url.URL, logger *slog.Logger) *Provider {
	metadata, callback := public.JoinPath(MetadataPath), public.JoinPath(extension.SignInCallbackPath)
	sp := saml.ServiceProvider{
		EntityID:                         metadata.String(),
		MetadataURL:                      *metadata,
		AcsURL:                           *callback,
		IDPMetadata:                      settings.idp,
		AuthnNameIDFormat:                saml.UnspecifiedNameIDFormat,
		MetadataOmitValidUntil:           true,
		AssertionConsumerServiceBindings: []string{saml.HTTPPostBinding},
		RejectSHA1Signatures:             true,
		RequireSignedResponseForCBC:      true,
		ValidateUnknownConditions:        func(*saml.Assertion) error { return saml.ErrUnsupported },
	}
	if settings.key != nil {
		sp.Key, sp.Certificate = settings.key.PrivateKey.(*rsa.PrivateKey), settings.key.Leaf
		sp.SignatureMethod = dsig.RSASHA256SignatureMethod
	}
	return &Provider{settings: settings, sp: sp, logger: logger}
}

func (p *Provider) Issuer() string { return p.settings.idp.EntityID }

func (p *Provider) Label(context.Context) (string, bool) {
	return p.settings.label, true
}

func requestID(attempt extension.SignInAttempt) string {
	sum := sha256.Sum256([]byte(attempt.Nonce))
	return "id-" + hex.EncodeToString(sum[:])
}

func (p *Provider) Begin(_ context.Context, attempt extension.SignInAttempt) (string, error) {
	request, err := p.sp.MakeAuthenticationRequest(p.sp.GetSSOBindingLocation(saml.HTTPRedirectBinding), saml.HTTPRedirectBinding, saml.HTTPPostBinding)
	if err != nil {
		return "", err
	}
	request.ID = requestID(attempt)
	to, err := request.Redirect(attempt.State, &p.sp)
	if err != nil {
		return "", err
	}
	return to.String(), nil
}

func (p *Provider) Finish(ctx context.Context, attempt extension.SignInAttempt, answer *http.Request) (extension.SignInIdentity, error) {
	content, err := base64.StdEncoding.DecodeString(answer.PostFormValue("SAMLResponse"))
	if err != nil {
		return p.refuse(ctx, "malformed")
	}
	assertion, err := p.sp.ParseXMLResponse(content, []string{requestID(attempt)}, p.sp.AcsURL)
	if err != nil {
		return p.refuse(ctx, reasonOf(err))
	}
	subject := p.subject(assertion)
	if subject == "" {
		return p.refuse(ctx, "no_stable_user_id")
	}
	return extension.SignInIdentity{
		Issuer:        p.settings.idp.EntityID,
		Subject:       subject,
		Email:         p.email(assertion),
		EmailVerified: true,
		Name:          first(valuesOf(assertion, p.settings.nameAttributes...)),
		Groups:        valuesOf(assertion, p.settings.groupsAttributes...),
		GroupsLeftOut: len(valuesOf(assertion, groupsElsewhereAttribute)) > 0,
	}, nil
}

func (p *Provider) refuse(ctx context.Context, reason string) (extension.SignInIdentity, error) {
	p.logger.WarnContext(ctx, "SAML answer refused", slog.String("reason", reason))
	return extension.SignInIdentity{}, errRefused
}

func reasonOf(err error) string {
	for _, known := range []struct {
		err    error
		reason string
	}{
		{saml.ErrCertificateNotValidNow, "certificate_not_valid_now"},
		{saml.ErrUntrustedCertificate, "untrusted_certificate"},
		{saml.ErrInvalidSignature, "invalid_signature"},
		{saml.ErrRequestIDMismatch, "another_request"},
		{saml.ErrAudienceMismatch, "another_audience"},
		{saml.ErrDestinationMismatch, "another_destination"},
		{saml.ErrIssuerMismatch, "another_issuer"},
		{saml.ErrExpired, "expired"},
		{saml.ErrNotYetValid, "not_yet_valid"},
		{saml.ErrDecryptionFailed, "cannot_decrypt"},
		{saml.ErrUnsupported, "unsupported"},
		{saml.ErrMissingElement, "missing_element"},
		{saml.ErrMalformedMessage, "malformed"},
	} {
		if errors.Is(err, known.err) {
			return known.reason
		}
	}
	var status saml.ErrBadStatus
	if errors.As(err, &status) {
		return "refused_by_identity_provider"
	}
	return "invalid"
}

func (p *Provider) subject(assertion *saml.Assertion) string {
	if name := p.settings.idAttribute; name != "" {
		if ids := valuesOf(assertion, name); len(ids) == 1 {
			return ids[0]
		}
		return ""
	}
	id := assertion.Subject.NameID
	if id == nil || id.Format == string(saml.TransientNameIDFormat) {
		return ""
	}
	return strings.TrimSpace(id.Value)
}

func (p *Provider) email(assertion *saml.Assertion) string {
	if email := first(valuesOf(assertion, p.settings.emailAttributes...)); email != "" {
		return email
	}
	if id := assertion.Subject.NameID; id != nil && id.Format == string(saml.EmailAddressNameIDFormat) {
		return strings.TrimSpace(id.Value)
	}
	return ""
}

func valuesOf(assertion *saml.Assertion, names ...string) []string {
	for _, name := range names {
		var values []string
		for _, statement := range assertion.AttributeStatements {
			for _, attribute := range statement.Attributes {
				if attribute.Name != name {
					continue
				}
				for _, v := range attribute.Values {
					if text := strings.TrimSpace(v.Value); text != "" && !slices.Contains(values, text) {
						values = append(values, text)
					}
				}
			}
		}
		if len(values) > 0 {
			return values
		}
	}
	return nil
}

func first(values []string) string {
	if len(values) == 0 {
		return ""
	}
	return values[0]
}

func (p *Provider) Metadata() (extension.Mount, error) {
	document, err := xml.MarshalIndent(p.sp.Metadata(), "", "  ")
	if err != nil {
		return extension.Mount{}, err
	}
	document = append([]byte(xml.Header), document...)
	return extension.Mount{Path: MetadataPath, Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet && r.Method != http.MethodHead {
			w.Header().Set("Allow", "GET, HEAD")
			w.WriteHeader(http.StatusMethodNotAllowed)
			return
		}
		w.Header().Set("Content-Type", "application/samlmetadata+xml")
		_, _ = w.Write(document)
	})}, nil
}

type NotLicensed struct{}

func (NotLicensed) Label(context.Context) (string, bool) { return "", false }

func (NotLicensed) Begin(context.Context, extension.SignInAttempt) (string, error) {
	return "", errNotLicensed
}

func (NotLicensed) Finish(context.Context, extension.SignInAttempt, *http.Request) (extension.SignInIdentity, error) {
	return extension.SignInIdentity{}, errNotLicensed
}
