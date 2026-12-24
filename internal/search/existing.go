package search

import (
	"cmp"
	"context"
	"fmt"
	"net/url"
	"slices"
	"strings"
	"time"

	"github.com/jackc/pgx/v5/pgtype"

	"github.com/observebase/observebase/internal/auth"
	"github.com/observebase/observebase/internal/db"
	"github.com/observebase/observebase/internal/db/dbsqlc"
	"github.com/observebase/observebase/internal/folders"
	"github.com/observebase/observebase/internal/links"
	"github.com/observebase/observebase/internal/queryterms"
)

const (
	MaxExistingMatches = 5
	existingCandidates = 50
)

type ExistingRequest struct {
	AskInput
	Kinds []Kind
	Limit int
}

type Match struct {
	Kind      Kind
	ID        string
	Title     string
	URL       string
	Folder    ResultFolder
	Owner     string
	ChangedBy string
	ChangedAt time.Time
	Grade     Grade
	Score     float64
	Why       []Why
}

type Checked struct {
	Dashboards   int
	Observations int
	NotIndexed   int
}

type Existing struct {
	Verdict Grade
	Matches []Match
	Checked Checked
}

func existingKinds(kinds []Kind) []string {
	if len(kinds) == 0 {
		kinds = []Kind{KindDashboard, KindObservation}
	}
	names := make([]string, 0, len(kinds))
	for _, k := range kinds {
		if (k == KindDashboard || k == KindObservation) && !slices.Contains(names, string(k)) {
			names = append(names, string(k))
		}
	}
	return names
}

func (s *Service) Existing(ctx context.Context, by auth.Principal, r ExistingRequest) (Existing, error) {
	levels, err := s.access.Levels(ctx, by)
	if err != nil {
		return Existing{}, err
	}
	audience, err := folders.AudienceOf(by, levels)
	if err != nil {
		return Existing{}, err
	}
	checked, err := s.db.Queries().ExistingChecked(ctx, dbsqlc.ExistingCheckedParams{Folders: audience.Folders, Extractor: queryterms.Version})
	if err != nil {
		return Existing{}, fmt.Errorf("count what an existing check covers: %w", err)
	}
	out := Existing{Verdict: GradeNone, Matches: []Match{}, Checked: Checked{Dashboards: int(checked.Dashboards), Observations: int(checked.Observations), NotIndexed: int(checked.NotIndexed)}}
	ask := NewAsk(r.AskInput)
	kinds := existingKinds(r.Kinds)
	if ask.Empty() || len(kinds) == 0 {
		return out, nil
	}
	rows, err := s.db.Queries().ExistingCandidates(ctx, dbsqlc.ExistingCandidatesParams{
		Words:     ask.Words,
		Metrics:   ask.Metrics,
		Selectors: ask.Selectors,
		Services:  ask.Services,
		Kinds:     kinds,
		Folders:   audience.Folders,
		RowLimit:  existingCandidates,
	})
	if err != nil {
		return Existing{}, fmt.Errorf("find existing candidates: %w", err)
	}
	for _, row := range rows {
		verdict := ask.Grade(candidateOf(row))
		if verdict.Grade == GradeNone {
			continue
		}
		out.Matches = append(out.Matches, matchOf(s.links.For(ctx), row, verdict))
	}
	slices.SortFunc(out.Matches, compareMatches)
	if limit := cmp.Or(r.Limit, MaxExistingMatches); len(out.Matches) > limit {
		out.Matches = out.Matches[:limit]
	}
	if len(out.Matches) > 0 {
		out.Verdict = out.Matches[0].Grade
	}
	return out, nil
}

func candidateOf(row dbsqlc.ExistingCandidatesRow) Candidate {
	counts := make([]int, len(row.PrefixCounts))
	for i, n := range row.PrefixCounts {
		counts[i] = int(n)
	}
	return Candidate{
		Kind:             Kind(row.Kind),
		DataPanels:       int(row.DataPanels),
		TitleWords:       row.TitleWords,
		BodyWords:        row.BodyWords,
		MatchedMetrics:   row.MatchedMetrics,
		MatchedServices:  row.MatchedServices,
		MatchedSelectors: row.MatchedSelectors,
		MetricTotal:      int(row.MetricTotal),
		MetricPrefixes:   row.MetricPrefixes,
		PrefixCounts:     counts,
		Types:            row.DatasourceTypes,
		DatasourceUIDs:   row.DatasourceUids,
	}
}

func matchOf(base *url.URL, row dbsqlc.ExistingCandidatesRow, v Verdict) Match {
	m := matchAt(base, Kind(row.Kind), row.ID.String(), row.Title, row.FolderID.String(), row.FolderTitle, row.Owner, row.ChangedBy, row.ChangedAt.Time)
	m.Grade, m.Score, m.Why = v.Grade, v.Score, v.Why
	return m
}

func compareMatches(a, b Match) int {
	if c := cmp.Compare(rankOf(b.Grade), rankOf(a.Grade)); c != 0 {
		return c
	}
	if c := cmp.Compare(b.Score, a.Score); c != 0 {
		return c
	}
	if c := b.ChangedAt.Compare(a.ChangedAt); c != 0 {
		return c
	}
	return strings.Compare(a.ID, b.ID)
}

func rankOf(g Grade) int {
	if g == GradeSame {
		return 1
	}
	return 0
}

type Ref struct {
	Kind Kind
	ID   string
}

func (s *Service) Resolve(ctx context.Context, by auth.Principal, refs []Ref) ([]Match, error) {
	var dashboards, observations []pgtype.UUID
	for _, ref := range refs {
		id, err := db.ParseUUID(ref.ID)
		if err != nil {
			continue
		}
		switch ref.Kind {
		case KindDashboard:
			dashboards = append(dashboards, id)
		case KindObservation:
			observations = append(observations, id)
		}
	}
	if len(dashboards)+len(observations) == 0 {
		return nil, nil
	}
	levels, err := s.access.Levels(ctx, by)
	if err != nil {
		return nil, err
	}
	audience, err := folders.AudienceOf(by, levels)
	if err != nil {
		return nil, err
	}
	rows, err := s.db.Queries().ExistingResolve(ctx, dbsqlc.ExistingResolveParams{Dashboards: dashboards, Observations: observations, Folders: audience.Folders})
	if err != nil {
		return nil, fmt.Errorf("resolve existing matches: %w", err)
	}
	out := make([]Match, len(rows))
	base := s.links.For(ctx)
	for i, row := range rows {
		out[i] = matchAt(base, Kind(row.Kind), row.ID.String(), row.Title, row.FolderID.String(), row.FolderTitle, row.Owner, row.ChangedBy, row.ChangedAt.Time)
	}
	return out, nil
}

func matchAt(base *url.URL, kind Kind, id, title, folderID, folderTitle, owner, changedBy string, changedAt time.Time) Match {
	m := Match{Kind: kind, ID: id, Title: title, Folder: ResultFolder{ID: folderID, Title: folderTitle}, Owner: owner, ChangedBy: changedBy, ChangedAt: changedAt.UTC()}
	if kind == KindDashboard {
		m.URL = links.Dashboard(base, id, title)
	} else {
		m.URL = links.Observation(base, id)
	}
	return m
}
