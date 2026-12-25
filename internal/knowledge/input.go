package knowledge

import (
	"errors"
	"slices"

	"github.com/observebase/observebase/internal/db/dbsqlc"
	"github.com/observebase/observebase/internal/usertext"
)

const (
	FieldKind     = "kind"
	FieldTitle    = "title"
	FieldBody     = "body"
	FieldServices = "services"
)

type Input struct {
	Kind     string   `json:"kind"`
	Title    string   `json:"title"`
	Body     string   `json:"body"`
	Services []string `json:"services"`
}

type Fields struct {
	Kind     *string   `json:"kind"`
	Title    *string   `json:"title"`
	Body     *string   `json:"body"`
	Services *[]string `json:"services"`
}

func (f Fields) On(in Input) Input {
	if f.Kind != nil {
		in.Kind = *f.Kind
	}
	if f.Title != nil {
		in.Title = *f.Title
	}
	if f.Body != nil {
		in.Body = *f.Body
	}
	if f.Services != nil {
		in.Services = *f.Services
	}
	return in
}

func InputOf(r dbsqlc.Knowledge) Input {
	return Input{Kind: r.Kind, Title: r.Title, Body: r.Body, Services: r.Services}
}

func Diff(before, now Input) []string {
	fields := []string{}
	for _, f := range []struct {
		name string
		same bool
	}{
		{FieldKind, before.Kind == now.Kind},
		{FieldTitle, before.Title == now.Title},
		{FieldBody, before.Body == now.Body},
		{FieldServices, slices.Equal(before.Services, now.Services)},
	} {
		if !f.same {
			fields = append(fields, f.name)
		}
	}
	return fields
}

func Take(field string, from, onto Input) Input {
	switch field {
	case FieldKind:
		onto.Kind = from.Kind
	case FieldTitle:
		onto.Title = from.Title
	case FieldBody:
		onto.Body = from.Body
	case FieldServices:
		onto.Services = from.Services
	}
	return onto
}

func Clean(in Input) (Input, error) {
	if !ValidKind(in.Kind) {
		return in, &InvalidError{Err: errors.New("kind must be runbook or lesson")}
	}
	var err error
	if in.Title, err = usertext.Clean(FieldTitle, in.Title, usertext.Line(MaxTitleRunes)); err != nil {
		return in, &InvalidError{Err: err}
	}
	if in.Body, err = usertext.Clean(FieldBody, in.Body, usertext.Text(MaxBodyRunes)); err != nil {
		return in, &InvalidError{Err: err}
	}
	if len(in.Services) > MaxServices {
		return in, &InvalidError{Err: errors.New("services must be at most 10 names")}
	}
	services := []string{}
	for _, raw := range in.Services {
		name, err := usertext.Clean("service", raw, usertext.Line(MaxServiceRunes))
		if err != nil {
			return in, &InvalidError{Err: err}
		}
		if !slices.Contains(services, name) {
			services = append(services, name)
		}
	}
	in.Services = services
	return in, nil
}
