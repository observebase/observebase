package scim

import (
	"crypto/sha256"
	"fmt"
	"strings"
)

const (
	TokenSetting   = "OBSERVEBASE_EE_SCIM_TOKEN" //nolint:gosec // the name of a setting, not a credential
	SubjectSetting = "OBSERVEBASE_EE_SCIM_SUBJECT"

	minTokenBytes = 32
	maxTokenBytes = 512
)

type SettingError struct {
	Setting string
	Detail  string
}

func (e *SettingError) Error() string {
	return e.Setting + ": " + e.Detail
}

var ErrNeedsSAML = &SettingError{TokenSetting, "SCIM needs SAML sign-in, which is not set up"}

type Settings struct {
	token      [sha256.Size]byte
	byExternal bool
}

func ReadSettings(lookup func(string) (string, bool)) (*Settings, error) {
	token, subject := value(lookup, TokenSetting), value(lookup, SubjectSetting)
	if token == "" {
		if subject != "" {
			return nil, &SettingError{SubjectSetting, "it is read only when " + TokenSetting + " is set"}
		}
		return nil, nil
	}
	if len(token) < minTokenBytes || len(token) > maxTokenBytes {
		return nil, &SettingError{TokenSetting, fmt.Sprintf("it must be %d to %d characters long", minTokenBytes, maxTokenBytes)}
	}
	s := &Settings{token: sha256.Sum256([]byte(token))}
	switch subject {
	case "", "user_name":
	case "external_id":
		s.byExternal = true
	default:
		return nil, &SettingError{SubjectSetting, "it must be user_name or external_id"}
	}
	return s, nil
}

func value(lookup func(string) (string, bool), name string) string {
	v, _ := lookup(name)
	return strings.TrimSpace(v)
}
