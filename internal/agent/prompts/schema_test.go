package prompts

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/observebase/observebase/pkg/spec"
)

func TestStripSchemaDropsAnnotationsAndOmittedMembersOnlyAtSchemaPositions(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name, in, want string
	}{
		{
			"annotations",
			`{"$schema":"s","$id":"i","title":"T","description":"D","x-omitFromPrompt":false,"type":"object"}`,
			`{"type":"object"}`,
		},
		{
			"properties named like annotations stay",
			`{"properties":{"title":{"type":"string","description":"d"},"hidden":{"x-omitFromPrompt":true},"description":true}}`,
			`{"properties":{"title":{"type":"string"},"description":true}}`,
		},
		{
			"values are copied verbatim",
			`{"const":{"description": "kept"},"enum":[ "a" ],"default":{"title":"t"}}`,
			`{"const":{"description":"kept"},"enum":["a"],"default":{"title":"t"}}`,
		},
		{
			"nested keywords",
			`{"items":{"title":"x","type":"number"},"if":{"description":"d"},"then":{},"else":false,"not":{"title":"n"},"additionalProperties":{"description":"d"},"unevaluatedProperties":false,"$defs":{"a":{"description":"d"},"b":{"x-omitFromPrompt":true}}}`,
			`{"items":{"type":"number"},"if":{},"then":{},"else":false,"not":{},"additionalProperties":{},"unevaluatedProperties":false,"$defs":{"a":{}}}`,
		},
		{
			"omitted alternatives",
			`{"anyOf":[{"x-omitFromPrompt":true},{"type":"string","title":"t"}],"oneOf":[{"type":"null"},{"x-omitFromPrompt":true}],"allOf":[{"title":"a"}],"prefixItems":[true]}`,
			`{"anyOf":[{"type":"string"}],"oneOf":[{"type":"null"}],"allOf":[{}],"prefixItems":[true]}`,
		},
		{"boolean schema", ` true `, `true`},
		{"non-object map", `{"properties":true}`, `{"properties":true}`},
	}
	for _, c := range cases {
		got, err := stripSchema(json.RawMessage(c.in))
		if err != nil || string(got) != c.want {
			t.Errorf("%s: stripSchema = %s, %v\nwant %s", c.name, got, err, c.want)
		}
	}
}

func TestStripSchemaRefusesAnOmissionItCannotHonour(t *testing.T) {
	t.Parallel()
	cases := map[string]string{
		`{"allOf":[{"x-omitFromPrompt":true}]}`:                           "x-omitFromPrompt inside allOf",
		`{"prefixItems":[{"x-omitFromPrompt":true}]}`:                     "x-omitFromPrompt inside prefixItems",
		`{"oneOf":[{"x-omitFromPrompt":true},{"x-omitFromPrompt":true}]}`: "x-omitFromPrompt leaves oneOf empty",
		`{"anyOf":{}}`:                   "json: cannot unmarshal",
		`{"type":}`:                      "invalid character",
		`{"properties":{"a":}}`:          "invalid character",
		`{"properties":{"a":{"type":}}}`: "invalid character",
		`{"anyOf":[{"type":}]}`:          "invalid character",
		`{1:2}`:                          "object member name must be a string",
		`{"anyOf":[{"allOf":[{"x-omitFromPrompt":true}]}]}`: "x-omitFromPrompt inside allOf",
	}
	for in, want := range cases {
		if _, err := stripSchema(json.RawMessage(in)); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("stripSchema(%s) err = %v, want %q", in, err, want)
		}
	}
	if got, err := (stripper{keepMarked: true}).strip(json.RawMessage(`{"anyOf":[{"x-omitFromPrompt":true,"type":"null"}]}`)); err != nil || string(got) != `{"anyOf":[{"type":"null"}]}` {
		t.Errorf("keepMarked = %s, %v", got, err)
	}
}

func TestThePromptSchemaKeepsEveryReferenceResolvableAndLeavesOutMarkedOptions(t *testing.T) {
	t.Parallel()
	out := Schema()
	out[0] = 'x'
	out = Schema()
	if out[0] != '{' {
		t.Fatalf("Schema returned shared bytes")
	}
	var doc map[string]any
	if err := json.Unmarshal(out, &doc); err != nil {
		t.Fatal(err)
	}
	props := doc["properties"].(map[string]any)
	for _, omitted := range []string{"timePicker", "liveNow"} {
		if _, ok := props[omitted]; ok {
			t.Errorf("%s is in the prompt schema", omitted)
		}
	}
	if _, ok := props["refresh"]; !ok {
		t.Errorf("refresh was dropped")
	}
	defs := doc["$defs"].(map[string]any)
	var walk func(any)
	walk = func(v any) {
		switch v := v.(type) {
		case map[string]any:
			if ref, ok := v["$ref"].(string); ok {
				name, isDef := strings.CutPrefix(ref, "#/$defs/")
				if _, found := defs[name]; !isDef || !found {
					t.Errorf("dangling $ref %s", ref)
				}
			}
			if _, ok := v[omitFromPromptKeyword]; ok {
				t.Errorf("%s left in %v", omitFromPromptKeyword, v)
			}
			for _, child := range v {
				walk(child)
			}
		case []any:
			for _, child := range v {
				walk(child)
			}
		}
	}
	walk(doc)
	if len(out) >= len(spec.Schema()) {
		t.Errorf("the prompt schema (%d bytes) is not smaller than the schema (%d)", len(out), len(spec.Schema()))
	}
}
