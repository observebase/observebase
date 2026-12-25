package licensing

import (
	"slices"
	"strconv"
	"time"

	"github.com/observebase/observebase/pkg/extension"
)

type State string

const (
	Unlicensed State = "unlicensed"
	Active     State = "active"
	Ended      State = "ended"
	Refused    State = "refused"
)

type Source string

const (
	FromFile   Source = "file"
	FromUpload Source = "upload"
)

type Held struct {
	License
	Source       Source
	LoadedAt     time.Time
	RefusedSince *time.Time

	digest  [32]byte
	refused bool
}

func (h Held) state(now time.Time) State {
	switch {
	case h.refused:
		return Refused
	case !now.Before(h.EndsAt):
		return Ended
	}
	return Active
}

type Status struct {
	State   State
	Current *Held
	Next    *Held
	Notices []Problem

	Accounts     Accounts
	ReadOnlyFrom *time.Time
	ReadOnly     bool
	heldBy       *Problem
}

func (s Status) allows(f Feature) bool {
	return s.Current != nil && slices.Contains(s.Current.Features, f)
}

type Enabled struct {
	Workspaces       bool
	AuditRecord      bool
	SAML             bool
	DatasourceAccess bool
	SCIM             bool
}

func (s Status) Enabled() Enabled {
	return Enabled{Workspaces: s.allows(Workspaces), AuditRecord: s.allows(AuditRecord), SAML: s.allows(SAML), DatasourceAccess: s.allows(DatasourceAccess), SCIM: s.allows(SCIM)}
}

func (s Status) Edition() extension.Edition {
	return extension.Edition{MultiWorkspace: s.Enabled().Workspaces}
}

func (s Status) Lines() []string {
	lines := []string{"state: " + string(s.State)}
	if s.Current != nil {
		lines = append(lines, s.Current.lines("in use")...)
	}
	if s.Next != nil {
		lines = append(lines, s.Next.lines("starts next")...)
	}
	for _, n := range s.Notices {
		lines = append(lines, "problem: "+n.Code)
	}
	return lines
}

func (h Held) lines(label string) []string {
	return []string{
		label + ": " + h.ID + ", loaded from " + string(h.Source),
		label + ", runs: " + day(h.StartsAt) + " to " + day(h.EndsAt),
		label + ", accounts: " + strconv.Itoa(h.Accounts),
	}
}

func outranks(a, b Held, now time.Time) bool {
	if running := a.state(now) == Active; running != (b.state(now) == Active) {
		return running
	}
	if a.Trial != b.Trial {
		return b.Trial
	}
	if !a.IssuedAt.Equal(b.IssuedAt) {
		return a.IssuedAt.After(b.IssuedAt)
	}
	return a.ID > b.ID
}

func choose(held []Held, now time.Time) (current, next *Held) {
	for i := range held {
		h := &held[i]
		best := &current
		if h.StartsAt.After(now) {
			if h.refused {
				continue
			}
			best = &next
		}
		if *best == nil || outranks(*h, **best, now) {
			*best = h
		}
	}
	return current, next
}

func judge(held []Held, now time.Time, accounts Accounts) Status {
	status := Status{State: Unlicensed}
	status.Current, status.Next = choose(held, now)
	if status.Current != nil {
		status.State = status.Current.state(now)
	}
	if status.Current == nil && status.Next != nil {
		status.Notices = append(status.Notices, *notStarted(status.Next.StartsAt))
	}
	status.limit(now, accounts)
	return status
}
