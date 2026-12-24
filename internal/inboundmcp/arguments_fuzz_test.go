package inboundmcp

import (
	"bytes"
	"encoding/json"
	"errors"
	"testing"

	"github.com/observebase/observebase/internal/agent/tools"
	"github.com/observebase/observebase/internal/audit"
)

func FuzzMCPArguments(f *testing.F) {
	for _, seed := range []struct{ schema, arguments string }{
		{logsSchema, `{"query":"error","limit":5,"token":"tok-123"}`},
		{logsSchema, `{"limit":2}`},
		{logsSchema, `{"query":"x","limit":"two"}`},
		{logsSchema, `{"query":"x","limit":1e400}`},
		{logsSchema, `null`},
		{logsSchema, `{`},
		{logsSchema, `{"query":"x","limit":1e1000001}`},
		{`{"properties":{"a":{"multipleOf":1e1000001}}}`, `{"a":1}`},
		{`{"properties":{"pin":{"writeOnly":true},"any":true}}`, `{"pin":"1234"}`},
		{`{"type":"object"}`, `[1]`},
		{`true`, `"text"`},
		{`{"type":"object","properties":{"a":{"$ref":"https://schemas.example/a.json"}}}`, `{}`},
		{`{"properties":{"child":{"$ref":"#"},"key":{"writeOnly":true}},"additionalProperties":false}`, `{"child":{"child":{}},"key":"k"}`},
		{`{"allOf":[{"$ref":"#"}]}`, `{}`},
		{`{"$defs":{"name":{"type":"string","pattern":"^[a-z]+$","maxLength":8}},"properties":{"name":{"$ref":"#/$defs/name"}},"oneOf":[{"required":["name"]},{"required":["id"]}]}`, `{"name":"web"}`},
	} {
		f.Add([]byte(seed.schema), []byte(seed.arguments))
	}
	f.Fuzz(func(t *testing.T, schema, raw []byte) {
		if len(schema) > maxSchemaBytes {
			return
		}
		tool := Tool{Pinned: Definition{InputSchema: schema}}
		checkLoggedArguments(t, schema, raw)
		args, err := argumentsFor(tool, raw)
		if err != nil {
			checkRefusal(t, args, err)
			return
		}
		written, err := json.Marshal(args)
		if err != nil {
			t.Fatal(err)
		}
		if len(written) > MaxArgumentBytes {
			return
		}
		again, err := argumentsFor(tool, written)
		if err != nil {
			t.Fatalf("the accepted arguments are refused when written again: %v\n%s", err, written)
		}
		if rewritten, err := json.Marshal(again); err != nil || !bytes.Equal(written, rewritten) {
			t.Fatalf("the arguments change when written and read again: %v\n%s\n%s", err, written, rewritten)
		}
	})
}

func checkRefusal(t *testing.T, args map[string]any, err error) {
	t.Helper()
	var failure *tools.ContextFailure
	if args != nil || !errors.As(err, &failure) {
		t.Fatalf("refused arguments returned %v and %v, want only a context failure", args, err)
	}
	if failure.Code != tools.ContextCodeInvalidArguments && failure.Code != tools.ContextCodeSchemaUnusable {
		t.Fatalf("refused arguments failed with %s", failure.Code)
	}
	if limit := 100 + maxArgumentIssues*(maxIssueBytes+len("...; ")); len(failure.Message) > max(limit, 200) {
		t.Fatalf("the refusal is %d bytes long: %s", len(failure.Message), failure.Message)
	}
}

func checkLoggedArguments(t *testing.T, schema, raw []byte) {
	t.Helper()
	logged := loggedArguments(schema, raw)
	if len(logged) > maxLoggedArguments {
		t.Fatalf("%d arguments are logged", len(logged))
	}
	var declared struct{ Properties map[string]any }
	_ = json.Unmarshal(schema, &declared)
	for name, value := range logged {
		property, _ := declared.Properties[name].(map[string]any)
		secret := property["writeOnly"] == true || property["format"] == "password" || audit.SecretName(name)
		if secret && value != maskedValue {
			t.Fatalf("the secret argument %q is logged as %v", name, value)
		}
		if text, ok := value.(string); ok && len(text) > maxLoggedValueBytes+len("...") {
			t.Fatalf("the argument %q is logged with %d bytes", name, len(text))
		}
	}
}
