package datasource

import (
	"context"
	"errors"
	"fmt"

	"github.com/observebase/observebase/internal/auth"
	"github.com/observebase/observebase/internal/lifecycle"
	"github.com/observebase/observebase/internal/objects"
)

func (r *Registry) Objects() []objects.Kind {
	return []objects.Kind{datasourceObjects{r}}
}

func AccessFor(ctx context.Context, p auth.Principal) context.Context {
	if a, ok := AccessFrom(ctx); ok && a.By.Kind == p.Kind && a.By.ID == p.ID {
		return ctx
	}
	return WithAccess(ctx, Access{By: p})
}

func (r *Registry) Readable(ctx context.Context, p auth.Principal, uid string) (Instance, error) {
	in, err := r.Describe(AccessFor(ctx, p), uid)
	if errors.Is(err, ErrNotVisible) {
		return Instance{}, objects.ErrNotFound
	}
	return in, err
}

type datasourceObjects struct{ r *Registry }

func (datasourceObjects) Name() string { return "datasource" }

func (k datasourceObjects) Card(ctx context.Context, p auth.Principal, ref objects.Ref, _ int) (objects.Card, error) {
	in, err := k.r.Readable(ctx, p, ref.ID)
	if err != nil {
		return objects.Card{}, err
	}
	text := fmt.Sprintf("Datasource %s of type %s.", in.UID, in.Datasource.Type())
	if in.Audience == AudienceAdmins {
		text += " " + restrictedText(p)
	}
	return objects.Card{Ref: objects.Ref{Kind: "datasource", ID: in.UID}, Title: in.Name, Text: text, AdminsOnly: in.Audience == AudienceAdmins}, nil
}

func restrictedText(p auth.Principal) string {
	if (Access{By: p}).Reads(AudienceAdmins) {
		return "Only Admins can query it."
	}
	return "Only Admins and chosen user groups can query it."
}

func (k datasourceObjects) State(ctx context.Context, p auth.Principal, ref objects.Ref) (lifecycle.View, error) {
	if _, err := k.r.Readable(ctx, p, ref.ID); err != nil {
		return lifecycle.View{}, err
	}
	return lifecycle.ViewOf[string, string]("configured", nil), nil
}
