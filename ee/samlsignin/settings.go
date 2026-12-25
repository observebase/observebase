package samlsignin

import (
	"crypto/rsa"
	"crypto/tls"
	"encoding/xml"
	"errors"
	"fmt"
	"io"
	"os"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/crewjam/saml"
)

const (
	MetadataFileSetting    = "OBSERVEBASE_EE_SAML_METADATA_FILE"
	KeyFileSetting         = "OBSERVEBASE_EE_SAML_KEY_FILE"
	LabelSetting           = "OBSERVEBASE_EE_SAML_LABEL"
	IDAttributeSetting     = "OBSERVEBASE_EE_SAML_ID_ATTRIBUTE"
	EmailAttributeSetting  = "OBSERVEBASE_EE_SAML_EMAIL_ATTRIBUTE"
	NameAttributeSetting   = "OBSERVEBASE_EE_SAML_NAME_ATTRIBUTE"
	GroupsAttributeSetting = "OBSERVEBASE_EE_SAML_GROUPS_ATTRIBUTE"

	defaultLabel  = "single sign-on"
	maxLabelRunes = 64
	maxFileBytes  = 1 << 20
)

var optionalSettings = []string{KeyFileSetting, LabelSetting, IDAttributeSetting, EmailAttributeSetting, NameAttributeSetting, GroupsAttributeSetting}

var (
	emailAttributes  = []string{"email", "mail", "urn:oid:0.9.2342.19200300.100.1.3", "http://schemas.xmlsoap.org/ws/2005/05/identity/claims/emailaddress"}
	nameAttributes   = []string{"name", "displayName", "urn:oid:2.16.840.1.113730.3.1.241", "http://schemas.microsoft.com/identity/claims/displayname"}
	groupsAttributes = []string{"groups", "http://schemas.microsoft.com/ws/2008/06/identity/claims/groups", "http://schemas.xmlsoap.org/claims/Group"}
)

type SettingError struct {
	Setting string
	Detail  string
}

func (e *SettingError) Error() string {
	return e.Setting + ": " + e.Detail
}

type Settings struct {
	idp   *saml.EntityDescriptor
	key   *tls.Certificate
	label string

	idAttribute      string
	emailAttributes  []string
	nameAttributes   []string
	groupsAttributes []string
}

func Configured(lookup func(string) (string, bool)) bool {
	return value(lookup, MetadataFileSetting) != ""
}

func ReadSettings(lookup func(string) (string, bool)) (*Settings, error) {
	if !Configured(lookup) {
		for _, name := range optionalSettings {
			if value(lookup, name) != "" {
				return nil, &SettingError{name, "it is read only when " + MetadataFileSetting + " is set"}
			}
		}
		return nil, nil
	}
	s := &Settings{
		label:            value(lookup, LabelSetting),
		idAttribute:      value(lookup, IDAttributeSetting),
		emailAttributes:  attributes(lookup, EmailAttributeSetting, emailAttributes),
		nameAttributes:   attributes(lookup, NameAttributeSetting, nameAttributes),
		groupsAttributes: attributes(lookup, GroupsAttributeSetting, groupsAttributes),
	}
	if s.label == "" {
		s.label = defaultLabel
	}
	if utf8.RuneCountInString(s.label) > maxLabelRunes {
		return nil, &SettingError{LabelSetting, fmt.Sprintf("it is longer than %d characters", maxLabelRunes)}
	}
	var err error
	if s.idp, err = readMetadata(value(lookup, MetadataFileSetting)); err != nil {
		return nil, &SettingError{MetadataFileSetting, err.Error()}
	}
	if path := value(lookup, KeyFileSetting); path != "" {
		if s.key, err = readKey(path); err != nil {
			return nil, &SettingError{KeyFileSetting, err.Error()}
		}
	}
	return s, nil
}

func value(lookup func(string) (string, bool), name string) string {
	v, _ := lookup(name)
	return strings.TrimSpace(v)
}

func attributes(lookup func(string) (string, bool), setting string, known []string) []string {
	if name := value(lookup, setting); name != "" {
		return []string{name}
	}
	return known
}

func readFile(path string) ([]byte, error) {
	unreadable := errors.New("the file cannot be read")
	info, err := os.Stat(path)
	if err != nil || !info.Mode().IsRegular() {
		return nil, unreadable
	}
	f, err := os.Open(path) //nolint:gosec // the operator names this path in the server's own environment
	if err != nil {
		return nil, unreadable
	}
	defer func() { _ = f.Close() }()
	content, err := io.ReadAll(io.LimitReader(f, maxFileBytes+1))
	if err != nil {
		return nil, unreadable
	}
	if len(content) > maxFileBytes {
		return nil, errors.New("the file is larger than 1 MiB")
	}
	return content, nil
}

func readMetadata(path string) (*saml.EntityDescriptor, error) {
	content, err := readFile(path)
	if err != nil {
		return nil, err
	}
	var idp saml.EntityDescriptor
	if err := xml.Unmarshal(content, &idp); err != nil {
		return nil, errors.New("the file is not valid metadata of one SAML identity provider, with EntityDescriptor as its root element")
	}
	if idp.EntityID == "" || len(idp.IDPSSODescriptors) != 1 {
		return nil, errors.New("the metadata does not describe exactly one identity provider with an entityID")
	}
	role := idp.IDPSSODescriptors[0]
	if !slices.ContainsFunc(role.KeyDescriptors, signs) {
		return nil, errors.New("the metadata holds no signing certificate")
	}
	for _, service := range role.SingleSignOnServices {
		if service.Binding == saml.HTTPRedirectBinding {
			return &idp, nil
		}
	}
	return nil, errors.New("the metadata offers no sign-in address with the HTTP-Redirect binding")
}

func signs(key saml.KeyDescriptor) bool {
	return (key.Use == "" || key.Use == "signing") && len(key.KeyInfo.X509Data.X509Certificates) > 0
}

func readKey(path string) (*tls.Certificate, error) {
	content, err := readFile(path)
	if err != nil {
		return nil, err
	}
	pair, err := tls.X509KeyPair(content, content)
	if err != nil {
		return nil, errors.New("the file does not hold a PEM private key and the certificate that belongs to it")
	}
	if _, ok := pair.PrivateKey.(*rsa.PrivateKey); !ok {
		return nil, errors.New("the private key is not an RSA key")
	}
	return &pair, nil
}
