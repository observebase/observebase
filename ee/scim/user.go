package scim

import (
	"cmp"
	"encoding/json"
	"slices"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"
)

const (
	userSchema = "urn:ietf:params:scim:schemas:core:2.0:User"

	maxAttributeRunes = 512
	maxEmails         = 20
)

type Name struct {
	Formatted  string `json:"formatted,omitempty"`
	GivenName  string `json:"givenName,omitempty"`
	FamilyName string `json:"familyName,omitempty"`
}

type Email struct {
	Value   string `json:"value"`
	Type    string `json:"type,omitempty"`
	Primary flag   `json:"primary,omitempty"`
}

type User struct {
	UserName    string  `json:"userName"`
	ExternalID  string  `json:"externalId,omitempty"`
	Name        Name    `json:"name,omitzero"`
	DisplayName string  `json:"displayName,omitempty"`
	Emails      []Email `json:"emails,omitempty"`
}

type flag bool

func (f *flag) UnmarshalJSON(raw []byte) error {
	on, err := strconv.ParseBool(strings.ToLower(strings.Trim(string(raw), `"`)))
	if err != nil {
		return errInvalidValue
	}
	*f = flag(on)
	return nil
}

type change struct {
	User
	Active *flag `json:"active"`
}

func (u User) display() string {
	return cmp.Or(u.DisplayName, u.Name.Formatted, strings.TrimSpace(u.Name.GivenName+" "+u.Name.FamilyName))
}

func (u User) email() string {
	for _, preferred := range []func(Email) bool{
		func(e Email) bool { return bool(e.Primary) },
		func(e Email) bool { return strings.EqualFold(e.Type, "work") },
		func(Email) bool { return true },
	} {
		for _, e := range u.Emails {
			if e.Value != "" && preferred(e) {
				return e.Value
			}
		}
	}
	if strings.Contains(u.UserName, "@") {
		return u.UserName
	}
	return ""
}

func validText(values ...string) bool {
	return !slices.ContainsFunc(values, func(v string) bool {
		return utf8.RuneCountInString(v) > maxAttributeRunes || strings.ContainsFunc(v, unicode.IsControl)
	})
}

func (u User) valid() bool {
	values := []string{u.UserName, u.ExternalID, u.DisplayName, u.Name.Formatted, u.Name.GivenName, u.Name.FamilyName}
	for _, e := range u.Emails {
		values = append(values, e.Value, e.Type)
	}
	if !validText(values...) {
		return false
	}
	return u.UserName != "" && len(u.Emails) <= maxEmails
}

func (c *change) set(path string, value json.RawMessage, kind opKind) error {
	if kind == opRemove {
		value = nil
	}
	path = attributePath(path, userSchema)
	switch path {
	case "username":
		return into(&c.UserName, value)
	case "externalid":
		return into(&c.ExternalID, value)
	case "displayname":
		return into(&c.DisplayName, value)
	case "active":
		return into(&c.Active, value)
	case "name":
		return into(&c.Name, value)
	case "name.formatted":
		return into(&c.Name.Formatted, value)
	case "name.givenname":
		return into(&c.Name.GivenName, value)
	case "name.familyname":
		return into(&c.Name.FamilyName, value)
	case "emails":
		if kind == opAdd {
			return c.addEmails(value)
		}
		return into(&c.Emails, value)
	}
	if strings.HasPrefix(path, "emails[") {
		return c.setEmail(strings.TrimPrefix(path, "emails["), value)
	}
	return nil
}

func (c *change) addEmails(value json.RawMessage) error {
	var added []Email
	if err := into(&added, value); err != nil {
		return err
	}
	if len(added) > maxEmails {
		return errInvalidValue
	}
	for _, e := range added {
		kept := []Email{}
		for _, old := range c.Emails {
			if strings.EqualFold(old.Value, e.Value) && strings.EqualFold(old.Type, e.Type) {
				continue
			}
			old.Primary = old.Primary && !e.Primary
			kept = append(kept, old)
		}
		kept = append(kept, e)
		c.Emails = kept
	}
	return nil
}

func (c *change) setEmail(path string, value json.RawMessage) error {
	condition, attribute, _ := strings.Cut(path, "]")
	if attribute != ".value" && attribute != "" {
		return nil
	}
	name, want, ok := equals(condition)
	if !ok || name != "type" && name != "primary" {
		return errInvalidPath
	}
	added := Email{Type: want}
	if name == "primary" {
		added = Email{Primary: want == "true"}
	}
	kept := []Email{}
	for _, e := range c.Emails {
		if name == "type" && strings.EqualFold(e.Type, want) || name == "primary" && strconv.FormatBool(bool(e.Primary)) == want {
			added = e
			continue
		}
		kept = append(kept, e)
	}
	if value != nil {
		field := any(&added.Value)
		if attribute == "" {
			field = &added
		}
		if err := json.Unmarshal(value, field); err != nil {
			return errInvalidValue
		}
		kept = append(kept, added)
	}
	c.Emails = kept
	return nil
}
