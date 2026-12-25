package alerts

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"slices"
	"strings"
	"time"

	"github.com/observebase/observebase/internal/auth"
	"github.com/observebase/observebase/internal/db"
	"github.com/observebase/observebase/internal/lifecycle"
	"github.com/observebase/observebase/internal/objects"
)

const (
	ObjectKind = "alert"

	maxCardVerdicts = 3
)

func (s *Service) Objects() []objects.Kind {
	return []objects.Kind{alertObjects{s}}
}

type alertObjects struct{ s *Service }

func (alertObjects) Name() string { return ObjectKind }

func (k alertObjects) Card(ctx context.Context, by auth.Principal, ref objects.Ref, _ int) (objects.Card, error) {
	a, err := k.read(ctx, ref.ID)
	if err != nil {
		return objects.Card{}, err
	}
	id, err := db.ParseUUID(a.ID)
	if err != nil {
		return objects.Card{}, err
	}
	verdicts, err := k.s.verdicts(ctx, by, id, false)
	if err != nil {
		return objects.Card{}, err
	}
	return objects.Card{Ref: objects.Ref{Kind: ObjectKind, ID: a.ID}, Title: a.Title, Text: cardText(a) + verdictText(verdicts)}, nil
}

func (k alertObjects) State(ctx context.Context, _ auth.Principal, ref objects.Ref) (lifecycle.View, error) {
	a, err := k.read(ctx, ref.ID)
	if err != nil {
		return lifecycle.View{}, err
	}
	return lifecycle.ViewOf[string, string](a.State, nil), nil
}

func (k alertObjects) read(ctx context.Context, rawID string) (Alert, error) {
	id, err := db.ParseUUID(rawID)
	if err != nil {
		return Alert{}, objects.ErrNotFound
	}
	a, err := k.s.Get(ctx, id)
	if errors.Is(err, ErrNotFound) {
		return Alert{}, objects.ErrNotFound
	}
	return a, err
}

func cardText(a Alert) string {
	var b strings.Builder
	fmt.Fprintf(&b, "Alert from %s, firing since %s", a.Source.Name, a.StartedAt.Format(time.RFC3339))
	if a.EndedAt != nil {
		fmt.Fprintf(&b, " and resolved at %s", a.EndedAt.Format(time.RFC3339))
	}
	fmt.Fprintf(&b, ". Times fired: %d.", a.Count)
	if r := a.Recovery; r != nil {
		fmt.Fprintf(&b, "\nRecovery check: %s at %s", r.Result, r.At.Format(time.RFC3339))
	}
	for _, line := range [][2]string{{"Severity", a.Severity}, {"Service", a.Service}, {"Summary", oneLine(a.Summary)}} {
		if line[1] != "" {
			fmt.Fprintf(&b, "\n%s: %s", line[0], line[1])
		}
	}
	writePairs(&b, "Labels", a.Labels)
	writePairs(&b, "Annotations", a.Annotations)
	return b.String()
}

func verdictText(verdicts []Given) string {
	var b strings.Builder
	for _, v := range verdicts[:min(len(verdicts), maxCardVerdicts)] {
		fmt.Fprintf(&b, "\nVerdict of %s at %s: %s. %s (run %s, observation %s)", v.AgentName, v.At.Format(time.RFC3339), v.Action, v.Reason, v.RunID, v.ObservationID)
	}
	return b.String()
}

func writePairs(b *strings.Builder, title string, in map[string]string) {
	if len(in) == 0 {
		return
	}
	pairs := make([]string, 0, len(in))
	for _, name := range slices.Sorted(maps.Keys(in)) {
		pairs = append(pairs, fmt.Sprintf("%s=%q", name, in[name]))
	}
	fmt.Fprintf(b, "\n%s: %s", title, strings.Join(pairs, ", "))
}
