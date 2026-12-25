package scim

import (
	"errors"
	"strings"
	"testing"
)

func TestSettingsAreCheckedAndNeverRepeatTheToken(t *testing.T) {
	t.Parallel()
	good := strings.Repeat("k", 32)
	for name, c := range map[string]struct {
		token, subject string
		refused        string
	}{
		"off":                       {"", "", ""},
		"a token":                   {good, "", ""},
		"the external ID":           {" " + good + " ", "external_id", ""},
		"a short token":             {"short-secret", "", TokenSetting},
		"a long token":              {strings.Repeat("k", 513), "", TokenSetting},
		"an unknown subject":        {good, "email", SubjectSetting},
		"a subject without a token": {"", "user_name", SubjectSetting},
	} {
		lookup := func(name string) (string, bool) {
			v := map[string]string{TokenSetting: c.token, SubjectSetting: c.subject}[name]
			return v, v != ""
		}
		s, err := ReadSettings(lookup)
		var refused *SettingError
		if c.refused == "" {
			if err != nil || (s != nil) != (c.token != "") {
				t.Errorf("%s = %v, %v", name, s, err)
			}
			continue
		}
		if !errors.As(err, &refused) || refused.Setting != c.refused || c.token != "" && strings.Contains(err.Error(), c.token) {
			t.Errorf("%s = %v, want a refusal of %s", name, err, c.refused)
		}
	}
}
