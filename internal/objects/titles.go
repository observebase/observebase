package objects

import (
	"context"
	"strings"
)

type TitleRule int

const (
	ListEveryTitle TitleRule = iota
	LeaveOutRestrictedTitles
	ListRestrictedTitles
	RefuseRestrictedTitles
)

type Reader struct {
	InRun       bool
	Everyone    bool
	ReadsAdmins bool
}

func (r Reader) TitleRule(include bool) TitleRule {
	switch {
	case !r.InRun:
		return ListEveryTitle
	case r.Everyone && include:
		return RefuseRestrictedTitles
	case !r.ReadsAdmins:
		return ListEveryTitle
	case include:
		return ListRestrictedTitles
	}
	return LeaveOutRestrictedTitles
}

type Showing int

const (
	Shown Showing = iota
	ShownRestricted
	LeftOut
)

func (rule TitleRule) Show(restricted, exempt bool) Showing {
	switch {
	case rule == ListEveryTitle || !restricted || exempt:
		return Shown
	case rule == LeaveOutRestrictedTitles:
		return LeftOut
	}
	return ShownRestricted
}

type Titles struct {
	Rule   TitleRule
	Exempt func(folder string, ref Ref) bool
}

type titlesKey struct{}

func WithTitles(ctx context.Context, t Titles) context.Context {
	return context.WithValue(ctx, titlesKey{}, t)
}

func (t Titles) Shows(c Card) bool {
	exempt := t.Exempt != nil && t.Exempt(c.Folder, c.Ref)
	return t.Rule.Show(c.AdminsOnly, exempt) != LeftOut
}

func shown(ctx context.Context, c Card) bool {
	t, ok := ctx.Value(titlesKey{}).(Titles)
	return !ok || t.Shows(c)
}

func withheld(c Card) Card {
	return Card{
		Ref:        c.Ref,
		Text:       "Left out: only Admins can read this " + strings.ReplaceAll(c.Ref.Kind, "_", " ") + "; a private chat reads it.",
		Folder:     c.Folder,
		AdminsOnly: c.AdminsOnly,
	}
}
