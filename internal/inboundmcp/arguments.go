package inboundmcp

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"

	"github.com/santhosh-tekuri/jsonschema/v6"

	"github.com/observebase/observebase/internal/agent/tools"
	"github.com/observebase/observebase/internal/audit"
	"github.com/observebase/observebase/internal/queryproxy"
	"github.com/observebase/observebase/pkg/spec"
)

const (
	maxArgumentIssues   = 5
	maxIssueBytes       = 200
	maxLoggedValueBytes = 200
	maxLoggedArguments  = 16
	maskedValue         = "[secret]"
	schemaResource      = "schema.json"
)

var (
	errNoReferences = errors.New("an MCP tool's schema may not load other documents")
	errHugeExponent = errors.New("the document holds a number with a huge exponent")
)

type noLoader struct{}

func (noLoader) Load(string) (any, error) { return nil, errNoReferences }

func decodeDocument(raw json.RawMessage) (any, error) {
	doc, err := jsonschema.UnmarshalJSON(bytes.NewReader(raw))
	if err != nil {
		return nil, err
	}
	if holdsHugeExponent(doc) {
		return nil, errHugeExponent
	}
	return doc, nil
}

func holdsHugeExponent(doc any) bool {
	switch v := doc.(type) {
	case json.Number:
		return spec.HasHugeExponent(v)
	case []any:
		return slices.ContainsFunc(v, holdsHugeExponent)
	case map[string]any:
		for _, item := range v {
			if holdsHugeExponent(item) {
				return true
			}
		}
	}
	return false
}

func compileSchema(raw json.RawMessage) (*jsonschema.Schema, error) {
	doc, err := decodeDocument(raw)
	if err != nil {
		return nil, err
	}
	c := jsonschema.NewCompiler()
	c.DefaultDraft(jsonschema.Draft2020)
	c.UseLoader(noLoader{})
	if err := c.AddResource(schemaResource, doc); err != nil {
		return nil, err
	}
	return c.Compile(schemaResource)
}

func checkArguments(schema json.RawMessage, arguments json.RawMessage) error {
	compiled, err := compileSchema(schema)
	if err != nil {
		return &tools.ContextFailure{Code: tools.ContextCodeSchemaUnusable, Message: "the pinned input schema of this tool cannot be checked, so the tool cannot be called; an Admin has to look at the source"}
	}
	instance, err := decodeDocument(arguments)
	if errors.Is(err, errHugeExponent) {
		return &tools.ContextFailure{Code: tools.ContextCodeInvalidArguments, Message: "arguments hold a number that is out of range"}
	}
	if err != nil {
		return &tools.ContextFailure{Code: tools.ContextCodeInvalidArguments, Message: "arguments must be a JSON object"}
	}
	err = compiled.Validate(instance)
	if err == nil {
		return nil
	}
	var violation *jsonschema.ValidationError
	if !errors.As(err, &violation) {
		return &tools.ContextFailure{Code: tools.ContextCodeInvalidArguments, Message: "arguments do not match the tool's input schema"}
	}
	return &tools.ContextFailure{Code: tools.ContextCodeInvalidArguments, Message: "arguments do not match the tool's input schema: " + issuesOf(violation)}
}

func issuesOf(violation *jsonschema.ValidationError) string {
	var issues []string
	for _, unit := range violation.BasicOutput().Errors {
		if unit.Error == nil {
			continue
		}
		where := unit.InstanceLocation
		if where == "" {
			where = "/"
		}
		issue := queryproxy.ClipBytes(fmt.Sprintf("%s: %s", where, unit.Error.String()), maxIssueBytes)
		if !slices.Contains(issues, issue) {
			issues = append(issues, issue)
		}
		if len(issues) == maxArgumentIssues {
			break
		}
	}
	return strings.Join(issues, "; ")
}

type propertyMarks struct {
	WriteOnly any `json:"writeOnly"`
	Format    any `json:"format"`
}

func secretArguments(schema json.RawMessage) map[string]bool {
	var declared struct {
		Properties map[string]json.RawMessage `json:"properties"`
	}
	if json.Unmarshal(schema, &declared) != nil {
		return nil
	}
	out := map[string]bool{}
	for name, raw := range declared.Properties {
		var marks propertyMarks
		if json.Unmarshal(raw, &marks) == nil && (marks.WriteOnly == true || marks.Format == "password") {
			out[name] = true
		}
	}
	return out
}

func loggedArguments(schema json.RawMessage, arguments json.RawMessage) map[string]any {
	var values map[string]json.RawMessage
	if json.Unmarshal(arguments, &values) != nil || len(values) == 0 {
		return nil
	}
	secret := secretArguments(schema)
	out := map[string]any{}
	for _, name := range slices.Sorted(maps.Keys(values)) {
		if len(out) == maxLoggedArguments {
			break
		}
		out[name] = loggedValue(values[name], secret[name] || audit.SecretName(name))
	}
	return out
}

func loggedValue(raw json.RawMessage, secret bool) any {
	if secret {
		return maskedValue
	}
	var value any
	if json.Unmarshal(raw, &value) != nil {
		return maskedValue
	}
	switch v := value.(type) {
	case string:
		return queryproxy.ClipBytes(audit.RecordedQuery(v), maxLoggedValueBytes)
	case bool, float64, nil:
		return v
	case []any:
		return fmt.Sprintf("[%d values]", len(v))
	}
	return "[object]"
}
