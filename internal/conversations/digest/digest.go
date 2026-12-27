package digest

import (
	"strings"

	"github.com/observebase/observebase/internal/objects"
)

const (
	Version         = 1
	MaxText         = 200
	MaxRefs         = 20
	MaxParticipants = 5
	ParticipantScan = 200
)

type Ref struct {
	Kind   string `json:"kind"`
	ID     string `json:"id"`
	Parent string `json:"parent,omitempty"`
}

type Run struct {
	ID         string `json:"id"`
	State      string `json:"state"`
	ResultKind string `json:"result_kind"`
}

type Answer struct {
	Title        string `json:"title,omitempty"`
	FirstLine    string `json:"first_line,omitempty"`
	LeadingCause string `json:"leading_cause,omitempty"`
}

type Proposal struct {
	Title string `json:"title"`
}

type Participant struct {
	Kind      string  `json:"kind"`
	ID        *string `json:"id"`
	Name      string  `json:"name"`
	AgentKind *string `json:"agent_kind"`
	Client    *string `json:"client"`
}

type Digest struct {
	V        int       `json:"v"`
	Title    string    `json:"title,omitempty"`
	Root     string    `json:"root"`
	Run      *Run      `json:"run,omitempty"`
	Answer   *Answer   `json:"answer,omitempty"`
	Proposal *Proposal `json:"proposal,omitempty"`
	Refs     []Ref     `json:"refs,omitempty"`
	Links    []Ref     `json:"links,omitempty"`
	Resolved bool      `json:"resolved,omitempty"`

	Participants []Participant `json:"participants,omitempty"`
}

type AnswerFacts struct {
	Title        string
	FirstLine    string
	LeadingCause string
	Restricted   bool
}

type Facts struct {
	Title    string
	Root     string
	Run      *Run
	Answer   *AnswerFacts
	Proposal *Proposal
	Refs     []Ref
	Links    []Ref
	Resolved bool
}

func Build(f Facts) Digest {
	d := Digest{
		V:        Version,
		Title:    f.Title,
		Root:     objects.Cut(f.Root, MaxText),
		Refs:     capped(f.Refs),
		Links:    capped(f.Links),
		Resolved: f.Resolved,
	}
	if f.Run != nil {
		run := *f.Run
		d.Run = &run
	}
	switch {
	case f.Answer != nil && f.Answer.Restricted:
		d.Answer = &Answer{}
	case f.Answer != nil:
		d.Answer = &Answer{
			Title:        objects.Cut(f.Answer.Title, MaxText),
			FirstLine:    objects.Cut(f.Answer.FirstLine, MaxText),
			LeadingCause: objects.Cut(f.Answer.LeadingCause, MaxText),
		}
	case f.Proposal != nil:
		d.Proposal = &Proposal{Title: objects.Cut(f.Proposal.Title, MaxText)}
	}
	return d
}

func capped(refs []Ref) []Ref {
	if len(refs) > MaxRefs {
		refs = refs[:MaxRefs]
	}
	if len(refs) == 0 {
		return nil
	}
	return append([]Ref(nil), refs...)
}

func (d Digest) Line() string {
	parts := []string{d.Root}
	if d.Run != nil {
		run := "run " + d.Run.State
		if d.Run.ResultKind != "" && d.Run.ResultKind != "none" {
			run += ", " + d.Run.ResultKind
		}
		parts = append(parts, run)
	}
	if d.Answer != nil && d.Answer.Title != "" {
		answer := "answer: " + d.Answer.Title
		if d.Answer.LeadingCause != "" {
			answer += ", leading cause: " + d.Answer.LeadingCause
		}
		parts = append(parts, answer)
	}
	if d.Proposal != nil {
		parts = append(parts, "proposal: "+d.Proposal.Title)
	}
	if d.Resolved {
		parts = append(parts, "resolved")
	}
	return strings.Join(parts, "; ")
}
