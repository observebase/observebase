package tools

import (
	"cmp"
	"context"
	"errors"
	"slices"
	"time"

	"github.com/jackc/pgx/v5/pgtype"
	"golang.org/x/sync/errgroup"

	"github.com/observebase/observebase/internal/answers"
	"github.com/observebase/observebase/internal/datasource"
	"github.com/observebase/observebase/internal/logattrs"
	"github.com/observebase/observebase/internal/runresults"
	"github.com/observebase/observebase/pkg/spec"
)

const (
	cardsOfAnAnswer   = 3
	parallelCardReads = 4
	sameRangeWithin   = time.Minute
)

func (run Run) showsItsEvidence() bool {
	return run.PrivateInvestigation && run.BuiltIn && run.CustomAgent == ""
}

func signalOfPanel(t spec.PanelType) string {
	switch t {
	case spec.Logs:
		return runresults.Logs
	case spec.Traces:
		return runresults.Traces
	case spec.Timeseries:
		return runresults.Metrics
	}
	return ""
}

func (req resultRequest) sameAs(card runresults.Body) bool {
	return card.Signal == req.signal && card.DatasourceUID == req.inst.UID && card.Query == req.query &&
		near(card.From, req.rng.From) && near(card.To, req.rng.To)
}

func near(saved string, t time.Time) bool {
	at, err := time.Parse(time.RFC3339, saved)
	return err == nil && at.Sub(t).Abs() < sameRangeWithin
}

func (r *Registry) showEvidence(ctx context.Context, run Run, runID pgtype.UUID, a answers.Answer) {
	if !run.showsItsEvidence() || r.deps.Results == nil {
		return
	}
	saved, failed := r.deps.Results.List(ctx, runID)
	requests := slices.DeleteFunc(r.evidenceRequests(ctx, a), func(req resultRequest) bool {
		return slices.ContainsFunc(saved, req.sameAs)
	})
	cards := make([]*runresults.Body, len(requests))
	var group errgroup.Group
	group.SetLimit(parallelCardReads)
	for i, req := range requests {
		group.Go(func() error {
			card, _, _, ok, err := r.buildCard(ctx, req)
			if ok {
				cards[i] = &card
			}
			return err
		})
	}
	failed = errors.Join(failed, group.Wait())
	for _, card := range cards {
		if card == nil {
			continue
		}
		_, err := r.deps.Results.Save(ctx, runID, run.ClaimEpoch, cardsOfAnAnswer, *card)
		if errors.Is(err, runresults.ErrLimit) {
			break
		}
		if err != nil && !errors.Is(err, runresults.ErrSame) {
			failed = errors.Join(failed, err)
		}
	}
	if failed != nil && r.deps.Logger != nil {
		r.deps.Logger.WarnContext(ctx, "show the evidence of an answer as result cards", logattrs.Failure("evidence_cards_not_saved", failed)...)
	}
}

func (r *Registry) evidenceRequests(ctx context.Context, a answers.Answer) []resultRequest {
	var out []resultRequest
	for _, p := range a.Evidence {
		window, own := a.Windows[p.ID]
		if !own {
			window = answers.Window{From: a.From, To: a.To}
		}
		at := slices.IndexFunc(p.Queries, func(q spec.Query) bool { return !q.Hide })
		if at < 0 || p.Queries[at].Query == "" {
			continue
		}
		q := p.Queries[at]
		inst, err := r.deps.Datasources.For(ctx, cmp.Or(q.Datasource, p.Datasource))
		if err != nil {
			continue
		}
		signal := signalOfPanel(p.Type)
		languages := runresults.LanguagesFor(signal, inst.Datasource.Type())
		if len(languages) != 1 {
			continue
		}
		out = append(out, resultRequest{
			inst: inst, signal: signal, lang: languages[0], query: q.Query, caption: cutAtRune(p.Title, maxCaption),
			rng: datasource.TimeRange{From: window.From, To: window.To},
		})
	}
	return out
}
