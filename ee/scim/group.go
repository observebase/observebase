package scim

import (
	"encoding/json"
	"slices"
	"strings"

	"github.com/google/uuid"
)

const groupSchema = "urn:ietf:params:scim:schemas:core:2.0:Group"

type member struct {
	Value string `json:"value"`
}

type groupChange struct {
	DisplayName string   `json:"displayName"`
	ExternalID  string   `json:"externalId"`
	Members     []member `json:"members"`
}

func (g groupChange) valid() bool {
	return validText(g.DisplayName) && validText(g.ExternalID)
}

func (g groupChange) memberIDs() ([]uuid.UUID, error) {
	ids := make([]uuid.UUID, len(g.Members))
	for i, m := range g.Members {
		id, err := uuid.Parse(m.Value)
		if err != nil {
			return nil, errUnknownMember
		}
		ids[i] = id
	}
	slices.SortFunc(ids, func(a, b uuid.UUID) int { return slices.Compare(a[:], b[:]) })
	return slices.Compact(ids), nil
}

func (g *groupChange) set(path string, value json.RawMessage, kind opKind) error {
	path = attributePath(path, groupSchema)
	if string(value) == "null" {
		value = nil
	}
	if kind == opRemove && path != "members" {
		return g.removeAt(path)
	}
	switch path {
	case "displayname":
		return into(&g.DisplayName, value)
	case "externalid":
		return into(&g.ExternalID, value)
	case "members":
		return g.setMembers(value, kind)
	}
	return nil
}

func (g *groupChange) removeAt(path string) error {
	condition, ok := strings.CutPrefix(path, "members[")
	if !ok {
		return g.set(path, nil, opReplace)
	}
	attribute, id, ok := equals(strings.TrimSuffix(condition, "]"))
	if !ok || attribute != "value" {
		return errInvalidPath
	}
	g.without([]member{{Value: id}})
	return nil
}

func (g *groupChange) setMembers(value json.RawMessage, kind opKind) error {
	var named []member
	if err := into(&named, value); err != nil {
		return err
	}
	switch {
	case kind == opAdd:
		g.Members = append(g.Members, named...)
	case kind == opRemove && value != nil:
		g.without(named)
	default:
		g.Members = named
	}
	return nil
}

func (g *groupChange) without(gone []member) {
	left := make(map[string]bool, len(gone))
	for _, m := range gone {
		left[strings.ToLower(m.Value)] = true
	}
	g.Members = slices.DeleteFunc(g.Members, func(m member) bool { return left[strings.ToLower(m.Value)] })
}
