package licensing_test

import (
	"bytes"
	"crypto/mldsa"
	"encoding/json/v2"
	"errors"
	"fmt"
	"maps"
	"strings"
	"testing"
	"time"

	"github.com/observebase/observebase/ee/licensing"
	"github.com/observebase/observebase/ee/licensing/licensetest"
)

const year = 365 * 24 * time.Hour

var issued = time.Date(2027, 3, 1, 9, 0, 0, 0, time.UTC)

func reasonOf(t *testing.T, err error) string {
	t.Helper()
	var problem *licensing.Problem
	if err == nil {
		return ""
	}
	if !errors.As(err, &problem) || problem.What == "" || problem.Fix == "" {
		t.Fatalf("%v does not say what is wrong and how to fix it", err)
	}
	return problem.Code
}

func TestAGoodFileOpensAndEveryEditIsRefused(t *testing.T) {
	t.Parallel()
	issuer := licensetest.NewIssuer(t)
	terms := licensetest.Terms(issued, year)
	file := issuer.File(t, terms)
	if got, err := issuer.Trust.Open(file); err != nil || fmt.Sprint(got) != fmt.Sprint(terms) {
		t.Fatalf("opened %+v, %v, want %+v", got, err, terms)
	}
	payload, err := json.Marshal(terms)
	if err != nil {
		t.Fatal(err)
	}
	flipped := func(name string) func(map[string]any) {
		return func(fields map[string]any) {
			edited := bytes.Clone(fields[name].([]byte))
			edited[len(edited)/2] ^= 1
			fields[name] = edited
		}
	}
	dropped := func(name string) func(map[string]any) { return func(fields map[string]any) { delete(fields, name) } }
	other := licensetest.NewIssuer(t)
	signedBy := func(key *mldsa.PrivateKey, opts *mldsa.Options) func(map[string]any) {
		return func(fields map[string]any) {
			signature, err := key.Sign(nil, append([]byte("observebase-license-v1\n"+licensetest.KeyID+"\n"), payload...), opts)
			if err != nil {
				t.Fatal(err)
			}
			fields["signature"] = signature
		}
	}
	weaker, err := mldsa.GenerateKey(mldsa.MLDSA65())
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name   string
		change func(map[string]any)
		want   string
	}{
		{"one edited byte of the license", flipped("payload"), "bad_signature"},
		{"the license signed again", signedBy(issuer.Key, nil), ""},
		{"one edited byte of the signature", flipped("signature"), "bad_signature"},
		{"no signature", dropped("signature"), "bad_signature"},
		{"another key's signature", signedBy(other.Key, nil), "bad_signature"},
		{"an ML-DSA-65 signature", signedBy(weaker, nil), "bad_signature"},
		{"a signature with a context", signedBy(issuer.Key, &mldsa.Options{Context: "x"}), "bad_signature"},
		{"an unknown key ID", func(f map[string]any) { f["key_id"] = "other" }, "unknown_key"},
		{"no key ID", dropped("key_id"), "unknown_key"},
		{"a later format", func(f map[string]any) { f["format"] = "observebase-license-v2"; f["alg"] = "x" }, "newer_format"},
		{"no format", dropped("format"), "malformed"},
		{"another format", func(f map[string]any) { f["format"] = "jwt" }, "malformed"},
		{"an algorithm chosen by the file", func(f map[string]any) { f["alg"] = "none" }, "malformed"},
		{"a field in another case", func(f map[string]any) { f["Payload"] = f["payload"] }, "malformed"},
		{"a license that is too long", func(f map[string]any) { f["payload"] = make([]byte, 4<<10) }, "malformed"},
	} {
		_, err := issuer.Trust.Open(issuer.Seal(t, payload, tc.change))
		if got := reasonOf(t, err); got != tc.want {
			t.Errorf("%s = %q, want %q", tc.name, got, tc.want)
		}
	}
	if _, err := other.Trust.Open(file); reasonOf(t, err) != "bad_signature" {
		t.Errorf("a file signed with a wrong key = %v", err)
	}
	if _, err := (licensing.Trust{}).Open(file); reasonOf(t, err) != "no_keys" {
		t.Errorf("a build without keys = %v", err)
	}
}

func TestAFileThatIsNotOneStrictJSONObjectIsRefused(t *testing.T) {
	t.Parallel()
	issuer := licensetest.NewIssuer(t)
	file := string(issuer.File(t, licensetest.Terms(issued, year)))
	for name, tc := range map[string]struct{ file, want string }{
		"empty":              {"", "malformed"},
		"text":               {"license", "malformed"},
		"cut short":          {file[:len(file)-1], "malformed"},
		"two objects":        {file + file, "malformed"},
		"a repeated field":   {strings.Replace(file, "{", `{"key_id":"test",`, 1), "malformed"},
		"text after it":      {file + "x", "malformed"},
		"too many bytes":     {file + strings.Repeat(" ", licensing.MaxFileBytes), "too_large"},
		"a list":             {"[" + file + "]", "malformed"},
		"a trailing newline": {file + "\n", ""},
	} {
		if _, err := issuer.Trust.Open([]byte(tc.file)); reasonOf(t, err) != tc.want {
			t.Errorf("%s = %v, want %q", name, err, tc.want)
		}
	}
}

func TestSignedTermsAreStillCheckedStrictly(t *testing.T) {
	t.Parallel()
	issuer := licensetest.NewIssuer(t)
	good := map[string]any{}
	raw, err := json.Marshal(licensetest.Terms(issued, year))
	if err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(raw, &good); err != nil {
		t.Fatal(err)
	}
	with := func(name string, value any) []byte {
		terms := maps.Clone(good)
		terms[name] = value
		payload, err := json.Marshal(terms)
		if err != nil {
			t.Fatal(err)
		}
		return payload
	}
	for _, tc := range []struct {
		name    string
		payload []byte
		want    string
	}{
		{"as issued", raw, ""},
		{"a feature this version does not know", with("features", []string{"workspaces", "other"}), ""},
		{"another product", with("product", "other"), "wrong_product"},
		{"an unknown field", with("seats", 5), "malformed"},
		{"a repeated field", bytes.Replace(raw, []byte("{"), []byte(`{"accounts":9999,`), 1), "malformed"},
		{"not an object", []byte(`"x"`), "malformed"},
		{"accounts as text", with("accounts", "10"), "malformed"},
		{"half an account", with("accounts", 1.5), "malformed"},
		{"no accounts", with("accounts", 0), "invalid_terms"},
		{"too many accounts", with("accounts", 10_000_001), "invalid_terms"},
		{"an ID that is not a UUID", with("license_id", "1"), "invalid_terms"},
		{"an ID in another form", with("license_id", "{"+good["license_id"].(string)+"}"), "invalid_terms"},
		{"no customer", with("customer", " "), "invalid_terms"},
		{"a customer with a line break", with("customer", "Acme\nlevel=error"), "invalid_terms"},
		{"another edition", with("edition", "cloud"), "invalid_terms"},
		{"no end", with("ends_at", "0001-01-01T00:00:00Z"), "invalid_terms"},
		{"an end before the start", with("ends_at", "2020-01-01T00:00:00Z"), "invalid_terms"},
		{"a date that is not one", with("ends_at", "2030-02-31"), "malformed"},
		{"no features", with("features", []string{}), "invalid_terms"},
		{"a repeated feature", with("features", []string{"workspaces", "workspaces"}), "invalid_terms"},
		{"a malformed feature", with("features", []string{"Work Spaces"}), "invalid_terms"},
	} {
		if _, err := issuer.Trust.Open(issuer.Seal(t, tc.payload, nil)); reasonOf(t, err) != tc.want {
			t.Errorf("%s = %v, want %q", tc.name, err, tc.want)
		}
	}
}

func TestTheLargestLicenseFitsAFile(t *testing.T) {
	t.Parallel()
	issuer := licensetest.NewIssuer(t)
	terms := licensetest.Terms(issued, year)
	terms.Customer = strings.Repeat("\U0001F600", 200)
	terms.Features = nil
	for i := range 32 {
		terms.Features = append(terms.Features, licensing.Feature(fmt.Sprintf("f%039d", i)))
	}
	if _, err := issuer.Trust.Open(issuer.File(t, terms)); err != nil {
		t.Error(err)
	}
}

func FuzzLicenseFile(f *testing.F) {
	issuer := licensetest.NewIssuer(f)
	file := issuer.File(f, licensetest.Terms(issued, year))
	signed, err := issuer.Trust.Open(file)
	if err != nil {
		f.Fatal(err)
	}
	f.Add(file)
	f.Add([]byte(`{"format":"observebase-license-v1","key_id":"test","payload":"e30=","signature":""}`))
	f.Add([]byte(`{"format":"observebase-license-v2"}`))
	f.Fuzz(func(t *testing.T, raw []byte) {
		got, err := issuer.Trust.Open(raw)
		if reasonOf(t, err) == "" && fmt.Sprint(got) != fmt.Sprint(signed) {
			t.Errorf("opened a license that was never signed: %+v", got)
		}
	})
}

func FuzzLicenseTerms(f *testing.F) {
	raw, err := json.Marshal(licensetest.Terms(issued, year))
	if err != nil {
		f.Fatal(err)
	}
	f.Add(raw)
	f.Add([]byte(`{"product":"observebase","accounts":1e3}`))
	f.Fuzz(func(t *testing.T, payload []byte) {
		terms, err := licensing.ParseTerms(payload)
		if reasonOf(t, err) != "" {
			return
		}
		again, err := json.Marshal(terms)
		if err != nil {
			t.Fatal(err)
		}
		if reread, err := licensing.ParseTerms(again); err != nil || fmt.Sprint(reread) != fmt.Sprint(terms) {
			t.Errorf("%+v read back as %+v, %v", terms, reread, err)
		}
	})
}
