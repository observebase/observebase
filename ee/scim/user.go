package scim

import (
	"cmp"
	"encoding/json"
	"maps"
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

func (u User) valid() bool {
	values := []string{u.UserName, u.ExternalID, u.DisplayName, u.Name.Formatted, u.Name.GivenName, u.Name.FamilyName}
	for _, e := range u.Emails {
		values = append(values, e.Value, e.Type)
	}
	for _, v := range values {
		if utf8.RuneCountInString(v) > maxAttributeRunes || strings.ContainsFunc(v, unicode.IsControl) {
			return false
		}
	}
	return u.UserName != "" && len(u.Emails) <= maxEmails
}

type operation struct {
	Op    string          `json:"op"`
	Path  string          `json:"path"`
	Value json.RawMessage `json:"value"`
}

func (c *change) apply(op operation) error {
	remove, add := strings.EqualFold(op.Op, "remove"), strings.EqualFold(op.Op, "add")
	if !remove && !add && !strings.EqualFold(op.Op, "replace") {
		return errInvalidSyntax
	}
	if op.Path == "" {
		var values map[string]json.RawMessage
		if remove {
			return errNoTarget
		}
		if err := json.Unmarshal(op.Value, &values); err != nil {
			return errInvalidValue
		}
		for _, path := range slices.Sorted(maps.Keys(values)) {
			if err := c.set(path, values[path], add); err != nil {
				return err
			}
		}
		return nil
	}
	if remove {
		return c.set(op.Path, nil, false)
	}
	return c.set(op.Path, op.Value, add)
}

func (c *change) set(path string, value json.RawMessage, add bool) error {
	if len(path) > len(userSchema) && strings.EqualFold(path[:len(userSchema)], userSchema) {
		path = path[len(userSchema)+1:]
	}
	path = strings.ToLower(strings.TrimSpace(path))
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
		if add {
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

func into[T any](field *T, value json.RawMessage) error {
	var next T
	if value != nil {
		if err := json.Unmarshal(value, &next); err != nil {
			return errInvalidValue
		}
	}
	*field = next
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

func equals(filter string) (attribute, value string, ok bool) {
	words := strings.SplitN(strings.TrimSpace(filter), " ", 3)
	if len(words) != 3 || !strings.EqualFold(words[1], "eq") {
		return "", "", false
	}
	raw := strings.TrimSpace(words[2])
	if raw == "true" || raw == "false" {
		return strings.ToLower(words[0]), raw, true
	}
	if err := json.Unmarshal([]byte(raw), &value); err != nil {
		return "", "", false
	}
	return strings.ToLower(words[0]), value, true
}
