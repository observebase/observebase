package scim

import (
	"encoding/json"
	"maps"
	"net/http"
	"slices"
	"strings"
)

type opKind string

const (
	opAdd     opKind = "add"
	opRemove  opKind = "remove"
	opReplace opKind = "replace"
)

type operation struct {
	Op    string          `json:"op"`
	Path  string          `json:"path"`
	Value json.RawMessage `json:"value"`
}

type resource interface {
	set(path string, value json.RawMessage, kind opKind) error
}

func (op operation) applyTo(target resource) error {
	kind := opKind(strings.ToLower(op.Op))
	if kind != opAdd && kind != opRemove && kind != opReplace {
		return errInvalidSyntax
	}
	if op.Path != "" {
		return target.set(op.Path, op.Value, kind)
	}
	if kind == opRemove {
		return errNoTarget
	}
	var values map[string]json.RawMessage
	if err := json.Unmarshal(op.Value, &values); err != nil {
		return errInvalidValue
	}
	for _, path := range slices.Sorted(maps.Keys(values)) {
		if err := target.set(path, values[path], kind); err != nil {
			return err
		}
	}
	return nil
}

func applyOperations(r *http.Request, target resource) error {
	var asked struct {
		Operations []operation `json:"Operations"`
	}
	if err := decode(r, &asked); err != nil {
		return err
	}
	if len(asked.Operations) == 0 || len(asked.Operations) > maxOperations {
		return errInvalidSyntax
	}
	for _, op := range asked.Operations {
		if err := op.applyTo(target); err != nil {
			return err
		}
	}
	return nil
}

func attributePath(path, schema string) string {
	path = strings.TrimSpace(path)
	if len(path) > len(schema) && strings.EqualFold(path[:len(schema)], schema) {
		path = path[len(schema)+1:]
	}
	return strings.ToLower(path)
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
