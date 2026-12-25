package scim

import (
	"encoding/json"
	"errors"
	"strings"
	"testing"
)

func TestOperationsChangeTheAttributesThatProvidersSend(t *testing.T) {
	t.Parallel()
	const start = `{"userName":"kim","externalId":"x-1","name":{"givenName":"Kim","familyName":"Lee"},"emails":[{"value":"kim@example.com","type":"work","primary":true},{"value":"k@home.example","type":"home"}]}`
	for name, c := range map[string]struct {
		op   string
		want string
	}{
		"active as text":           {`{"op":"Replace","path":"active","value":"False"}`, `"active":false`},
		"active without a path":    {`{"op":"replace","value":{"active":false}}`, `"active":false`},
		"a name part":              {`{"op":"replace","path":"name.familyName","value":"Park"}`, `"familyName":"Park"`},
		"a full path":              {`{"op":"add","path":"` + userSchema + `:displayName","value":"Kim P"}`, `"displayName":"Kim P"`},
		"the whole name":           {`{"op":"replace","path":"name","value":{"formatted":"K"}}`, `"name":{"formatted":"K"}`},
		"the work address":         {`{"op":"replace","path":"emails[type eq \"work\"].value","value":"new@example.com"}`, `{"value":"new@example.com","type":"work","primary":true}`},
		"the primary address":      {`{"op":"replace","path":"emails[primary eq true].value","value":"new@example.com"}`, `{"value":"new@example.com","type":"work","primary":true}`},
		"a new kind of address":    {`{"op":"add","path":"emails[type eq \"other\"].value","value":"o@example.com"}`, `{"value":"o@example.com","type":"other"}`},
		"an address as an object":  {`{"op":"add","path":"emails[type eq \"home\"]","value":{"value":"h@example.com","type":"home"}}`, `{"value":"h@example.com","type":"home"}`},
		"one more address":         {`{"op":"add","path":"emails","value":[{"value":"o@example.com","type":"other"}]}`, `"emails":[{"value":"kim@example.com","type":"work","primary":true},{"value":"k@home.example","type":"home"},{"value":"o@example.com","type":"other"}]`},
		"a new primary address":    {`{"op":"add","value":{"emails":[{"value":"K@home.example","type":"home","primary":true}]}}`, `"emails":[{"value":"kim@example.com","type":"work"},{"value":"K@home.example","type":"home","primary":true}]`},
		"other addresses":          {`{"op":"replace","path":"emails","value":[{"value":"o@example.com"}]}`, `"emails":[{"value":"o@example.com"}]`},
		"a name and its part":      {`{"op":"replace","value":{"name.givenName":"Kimberly","name":{"familyName":"Park"}}}`, `"name":{"givenName":"Kimberly","familyName":"Park"}`},
		"no address of a kind":     {`{"op":"remove","path":"emails[type eq \"work\"]"}`, `"emails":[{"value":"k@home.example","type":"home"}]`},
		"no external ID":           {`{"op":"remove","path":"externalId"}`, `"userName":"kim","name"`},
		"an unsupported attribute": {`{"op":"add","path":"nickName","value":"K"}`, start[1 : len(start)-1]},
		"an unsupported part":      {`{"op":"add","path":"emails[type eq \"work\"].display","value":"K"}`, start[1 : len(start)-1]},
	} {
		var got change
		var op operation
		if err := errors.Join(json.Unmarshal([]byte(start), &got), json.Unmarshal([]byte(c.op), &op), op.applyTo(&got)); err != nil {
			t.Errorf("%s = %v", name, err)
			continue
		}
		out, err := json.Marshal(got)
		if err != nil || !strings.Contains(string(out), c.want) {
			t.Errorf("%s = %s, want %s in it", name, out, c.want)
		}
	}
	for name, c := range map[string]struct {
		op   string
		want error
	}{
		"an unknown operation":       {`{"op":"move","path":"active"}`, errInvalidSyntax},
		"a removal without a path":   {`{"op":"remove"}`, errNoTarget},
		"a value that is no object":  {`{"op":"add","value":"x"}`, errInvalidValue},
		"too many added addresses":   {`{"op":"add","path":"emails","value":[{}` + strings.Repeat(",{}", maxEmails) + `]}`, errInvalidValue},
		"added addresses as text":    {`{"op":"add","path":"emails","value":"x"}`, errInvalidValue},
		"active as a word":           {`{"op":"replace","path":"active","value":"maybe"}`, errInvalidValue},
		"a number as a name":         {`{"op":"replace","value":{"displayName":5}}`, errInvalidValue},
		"an address that is no text": {`{"op":"replace","path":"emails[type eq \"work\"].value","value":5}`, errInvalidValue},
		"a filter on the value":      {`{"op":"replace","path":"emails[value eq \"a\"].value","value":"b"}`, errInvalidPath},
	} {
		var op operation
		if err := json.Unmarshal([]byte(c.op), &op); err != nil {
			t.Fatal(err)
		}
		if err := op.applyTo(&change{}); !errors.Is(err, c.want) {
			t.Errorf("%s = %v, want %v", name, err, c.want)
		}
	}
}

func TestTheAddressAndTheNameOfAUser(t *testing.T) {
	t.Parallel()
	for name, c := range map[string]struct {
		user           string
		email, display string
	}{
		"the primary address": {`{"userName":"kim","emails":[{"value":"a@x","type":"work"},{"value":"b@x","primary":"True"}],"displayName":"K"}`, "b@x", "K"},
		"the work address":    {`{"userName":"kim","emails":[{"value":"a@x"},{"value":"b@x","type":"Work"}],"name":{"formatted":"Kim L"}}`, "b@x", "Kim L"},
		"the first address":   {`{"userName":"kim","emails":[{"value":""},{"value":"b@x"}],"name":{"givenName":"Kim"}}`, "b@x", "Kim"},
		"the user name":       {`{"userName":"kim@x"}`, "kim@x", ""},
		"no address":          {`{"userName":"kim"}`, "", ""},
	} {
		var u User
		if err := json.Unmarshal([]byte(c.user), &u); err != nil {
			t.Fatal(err)
		}
		if u.email() != c.email || u.display() != c.display {
			t.Errorf("%s = %q %q, want %q %q", name, u.email(), u.display(), c.email, c.display)
		}
	}
	for name, u := range map[string]User{
		"no user name":       {},
		"a long name":        {UserName: "kim", DisplayName: strings.Repeat("k", 513)},
		"a line break":       {UserName: "kim\n"},
		"too many addresses": {UserName: "kim", Emails: make([]Email, 21)},
	} {
		if u.valid() {
			t.Errorf("%s is valid", name)
		}
	}
}
