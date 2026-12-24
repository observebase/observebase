package signals

import (
	"strconv"
	"strings"
	"time"
	"unicode/utf8"
)

type Kind string

const (
	KindAsk         Kind = "ask"
	KindInvestigate Kind = "investigate"
	KindRevise      Kind = "revise"
)

type Basis string

const (
	BasisChanged  Basis = "changed"
	BasisServices Basis = "services"
	BasisStart    Basis = "start"
)

const (
	DefaultSuggestions = 4
	MaxSuggestions     = 8
	maxNameRunes       = 60
)

type DashboardRef struct {
	ID    string
	Title string
}

type Suggestion struct {
	Kind      Kind
	Text      string
	Basis     Basis
	Service   string
	Dashboard *DashboardRef
	At        *time.Time
}

type SuggestInput struct {
	Window     time.Duration
	Now        time.Time
	Location   *time.Location
	Moves      []Move
	Rollouts   []Rollout
	Services   []string
	Dashboards map[string]DashboardRef
	Readable   bool
	Limit      int
}

func Suggest(in SuggestInput) []Suggestion {
	if in.Limit <= 0 {
		in.Limit = DefaultSuggestions
	}
	if in.Location == nil {
		in.Location = time.UTC
	}
	b := suggestions{limit: in.Limit}
	window := windowText(in.Window)
	errorRise, latencyRise, traffic := firstMoves(in.Moves)
	if m := errorRise; m != nil {
		text := "Why did " + clip(m.Service) + " errors rise in " + window + "?"
		if m.Since != nil {
			text = "Why did " + clip(m.Service) + " errors rise at " + clock(*m.Since, in.Now, in.Location) + "?"
		}
		b.add(Suggestion{Kind: KindInvestigate, Text: text, Basis: BasisChanged, Service: m.Service, At: m.Since})
	}
	if len(in.Rollouts) > 0 {
		r := in.Rollouts[0]
		text := "What changed in " + clip(r.Service) + " after version " + clip(r.Version) + " rolled out at " + clock(r.At, in.Now, in.Location) + "?"
		b.add(Suggestion{Kind: KindAsk, Text: text, Basis: BasisChanged, Service: r.Service, At: &r.At})
	}
	if m := latencyRise; m != nil {
		b.add(Suggestion{Kind: KindAsk, Text: "Which " + clip(m.Service) + " routes are slowest right now?", Basis: BasisChanged, Service: m.Service})
	}
	if revise, ok := reviseFor(in); ok {
		b.add(revise)
	}
	if m := traffic; m != nil {
		b.add(Suggestion{Kind: KindAsk, Text: "Why are " + clip(m.Service) + " requests per second " + m.Change() + " against the " + previousText(in.Window) + "?", Basis: BasisChanged, Service: m.Service})
	}
	if len(in.Services) > 0 {
		top := in.Services[0]
		b.add(Suggestion{Kind: KindAsk, Text: "What is going on with " + clip(top) + " in " + window + "?", Basis: BasisServices, Service: top})
		b.add(Suggestion{Kind: KindAsk, Text: "Which services had the most errors in " + window + "?", Basis: BasisServices})
		b.add(Suggestion{Kind: KindAsk, Text: "Which " + clip(top) + " routes are slowest right now?", Basis: BasisServices, Service: top})
	}
	if in.Readable {
		b.add(Suggestion{Kind: KindAsk, Text: "Which services are reporting right now?", Basis: BasisStart})
	}
	return b.list
}

func firstMoves(moves []Move) (errorRise, latencyRise, traffic *Move) {
	for i := range moves {
		m := &moves[i]
		switch {
		case errorRise == nil && m.Measure == MeasureErrors && m.Direction == DirectionUp:
			errorRise = m
		case latencyRise == nil && m.Measure == MeasureLatency && m.Direction == DirectionUp:
			latencyRise = m
		case traffic == nil && m.Measure == MeasureRequests && !m.New:
			traffic = m
		}
	}
	return errorRise, latencyRise, traffic
}

func reviseFor(in SuggestInput) (Suggestion, bool) {
	type candidate struct {
		service string
		measure Measure
		basis   Basis
	}
	var candidates []candidate
	for _, m := range in.Moves {
		candidates = append(candidates, candidate{m.Service, m.Measure, BasisChanged})
	}
	for _, s := range in.Services {
		candidates = append(candidates, candidate{s, MeasureLatency, BasisServices})
	}
	for _, c := range candidates {
		d, ok := in.Dashboards[c.service]
		if !ok {
			continue
		}
		return Suggestion{
			Kind:      KindRevise,
			Text:      "Add " + panelFor(c.measure) + " panel to " + clip(d.Title),
			Basis:     c.basis,
			Service:   c.service,
			Dashboard: &d,
		}, true
	}
	return Suggestion{}, false
}

func panelFor(m Measure) string {
	switch m {
	case MeasureErrors:
		return "an errors per minute"
	case MeasureRequests:
		return "a requests per second"
	}
	return "a p95 latency"
}

type suggestions struct {
	limit int
	list  []Suggestion
}

func (s *suggestions) add(next Suggestion) {
	if len(s.list) >= s.limit {
		return
	}
	for _, have := range s.list {
		if strings.EqualFold(have.Text, next.Text) {
			return
		}
	}
	s.list = append(s.list, next)
}

func clip(name string) string {
	if utf8.RuneCountInString(name) <= maxNameRunes {
		return name
	}
	return string([]rune(name)[:maxNameRunes]) + "..."
}

func windowText(d time.Duration) string {
	switch {
	case d == time.Hour:
		return "the last hour"
	case d%time.Hour == 0:
		return "the last " + strconv.Itoa(int(d/time.Hour)) + " hours"
	case d == time.Minute:
		return "the last minute"
	}
	return "the last " + strconv.Itoa(int(d/time.Minute)) + " minutes"
}

func previousText(d time.Duration) string {
	switch {
	case d == time.Hour:
		return "hour before"
	case d%time.Hour == 0:
		return strconv.Itoa(int(d/time.Hour)) + " hours before"
	}
	return strconv.Itoa(int(d/time.Minute)) + " minutes before"
}

func clock(at, now time.Time, loc *time.Location) string {
	local, today := at.In(loc), now.In(loc)
	if local.YearDay() == today.YearDay() && local.Year() == today.Year() {
		return local.Format("15:04")
	}
	return local.Format("2 Jan 15:04")
}
