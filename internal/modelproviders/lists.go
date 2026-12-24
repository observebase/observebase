package modelproviders

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"strings"
	"sync"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/observebase/observebase/internal/audit"
	"github.com/observebase/observebase/internal/claims"
	"github.com/observebase/observebase/internal/config"
	"github.com/observebase/observebase/internal/db/dbsqlc"
	"github.com/observebase/observebase/internal/llm/listing"
	"github.com/observebase/observebase/internal/logattrs"
	"github.com/observebase/observebase/internal/sealed"
	"github.com/observebase/observebase/internal/workspace"
)

const (
	EnvironmentKey = "environment"

	ListRefreshEvery = 6 * time.Hour

	refreshParallel  = 4
	maxListRetries   = 10
	listRetryEvery   = time.Minute
	availabilityPoll = 2 * time.Second
	environmentLabel = "the server's model provider"
)

type Lister interface {
	Available() bool
	List(ctx context.Context, req listing.Request) ([]listing.Model, error)
}

type ModelList struct {
	Models    []listing.Model
	Hidden    []string
	FetchedAt time.Time
	Failure   string
}

func (l ModelList) FailureMessage() string {
	if l.Failure == "" {
		return ""
	}
	return (&listing.Failure{Code: l.Failure}).Error()
}

func modelListOf(row dbsqlc.ModelProvider) ModelList {
	list := ModelList{Hidden: slices.Clone(row.HiddenModels), Failure: row.ListFailure.String, FetchedAt: row.ListedAt.Time}
	_ = json.Unmarshal(row.ListedModels, &list.Models)
	return list
}

func environmentListOf(stored storedEnvironmentList) ModelList {
	list := ModelList{Models: stored.Models, Hidden: slices.Clone(stored.Hidden), Failure: stored.Failure}
	if stored.ListedAt != nil {
		list.FetchedAt = *stored.ListedAt
	}
	return list
}

func (s *Service) lists(ctx context.Context) (map[string]ModelList, error) {
	rows, err := s.db.Queries().ListModelProviders(ctx)
	if err != nil {
		return nil, errors.Join(errors.New("list model providers"), err)
	}
	out := make(map[string]ModelList, len(rows))
	for _, row := range rows {
		out[row.Uid] = modelListOf(row)
	}
	if s.env.Provider != "" {
		stored, err := loadEnvironmentList(ctx, s.db.Queries())
		if err != nil {
			return nil, err
		}
		out[EnvironmentKey] = environmentListOf(stored)
	}
	return out, nil
}

func (s *Service) listFor(ctx context.Context, key string) (ModelList, error) {
	lists, err := s.lists(ctx)
	return lists[key], err
}

func (s *Service) Listable() bool { return s.lister != nil }

func (s *Service) requestOf(ctx context.Context, row dbsqlc.ModelProvider) (listing.Request, error) {
	req := listing.Request{Provider: harnessProvider(row.Kind), BaseURL: row.BaseUrl.String, PrivateNetworks: s.privateNetworks(row)}
	if err := s.checkDialable(ctx, row); err != nil {
		var refused *claims.UnavailableError
		if errors.As(err, &refused) {
			return req, &listing.Failure{Code: listing.FailureRefused}
		}
		return req, err
	}
	if len(row.KeyCiphertext) == 0 {
		return req, nil
	}
	key, err := s.key.Open(ctx, sealed.PurposeModelProviderKey, row.ID, row.KeyCiphertext)
	switch {
	case errors.Is(err, sealed.ErrNoKey), errors.Is(err, sealed.ErrUnreadable):
		return req, &listing.Failure{Code: listing.FailureKey}
	case err != nil:
		return req, err
	}
	req.APIKey = string(key)
	return req, nil
}

type listTarget struct {
	key     string
	row     *dbsqlc.ModelProvider
	stored  func(model string) string
	request func() (listing.Request, error)
}

func (s *Service) recordTarget(ctx context.Context, row dbsqlc.ModelProvider) listTarget {
	return listTarget{
		key: row.Uid, row: &row,
		stored:  func(model string) string { return StoredModel(row.Uid, model) },
		request: func() (listing.Request, error) { return s.requestOf(ctx, row) },
	}
}

func (s *Service) environmentTarget() listTarget {
	return listTarget{
		key:     EnvironmentKey,
		stored:  func(model string) string { return model },
		request: func() (listing.Request, error) { return s.envList, nil },
	}
}

func (s *Service) fetch(ctx context.Context, t listTarget) (transient bool, err error) {
	req, err := t.request()
	var models []listing.Model
	if err == nil {
		models, err = s.lister.List(ctx, req)
	}
	if err == nil && len(models) == 0 {
		err = &listing.Failure{Code: listing.FailureEmpty}
	}
	var failure *listing.Failure
	switch {
	case err == nil:
		return false, s.saveList(ctx, t, models, "")
	case errors.As(err, &failure):
		return failure.Code == listing.FailureTimeout, s.saveList(ctx, t, nil, failure.Code)
	}
	return errors.Is(err, listing.ErrUnavailable), err
}

func (s *Service) saveList(ctx context.Context, t listTarget, models []listing.Model, failure string) error {
	return s.db.InTx(ctx, func(q *dbsqlc.Queries) error {
		if t.row == nil {
			return s.saveEnvironmentList(ctx, q, t, models, failure)
		}
		current, err := q.GetModelProviderByUIDForUpdate(ctx, t.key)
		if errors.Is(err, pgx.ErrNoRows) {
			return nil
		}
		if err != nil {
			return err
		}
		if !sameEndpoint(current, *t.row) {
			return nil
		}
		if failure != "" {
			_, err := q.SaveModelListFailure(ctx, dbsqlc.SaveModelListFailureParams{Uid: t.key, Failure: pgtype.Text{String: failure, Valid: true}})
			return err
		}
		kept, err := s.stillNamed(ctx, q, t, modelListOf(current).Models, models)
		if err != nil {
			return err
		}
		raw, err := json.Marshal(append(models, kept...))
		if err != nil {
			return err
		}
		_, err = q.SaveFetchedModels(ctx, dbsqlc.SaveFetchedModelsParams{
			Uid: t.key, Models: raw, FetchedAt: pgtype.Timestamptz{Time: s.now(), Valid: true},
		})
		return err
	})
}

func (s *Service) saveEnvironmentList(ctx context.Context, q *dbsqlc.Queries, t listTarget, models []listing.Model, failure string) error {
	if err := lockEnvironmentList(ctx, q); err != nil {
		return err
	}
	stored, err := loadEnvironmentList(ctx, q)
	if err != nil {
		return err
	}
	if failure != "" {
		stored.Failure = failure
		return saveEnvironmentList(ctx, q, stored)
	}
	kept, err := s.stillNamed(ctx, q, t, stored.Models, models)
	if err != nil {
		return err
	}
	listedAt := s.now()
	stored.Models, stored.ListedAt, stored.Failure = slices.Concat(models, kept), &listedAt, ""
	return saveEnvironmentList(ctx, q, stored)
}

func sameEndpoint(locked, fetched dbsqlc.ModelProvider) bool {
	return locked.BaseUrl == fetched.BaseUrl && bytes.Equal(locked.KeyCiphertext, fetched.KeyCiphertext)
}

func (s *Service) stillNamed(ctx context.Context, q *dbsqlc.Queries, t listTarget, before, fetched []listing.Model) ([]listing.Model, error) {
	var kept []listing.Model
	for _, m := range before {
		if slices.ContainsFunc(fetched, func(f listing.Model) bool { return f.ID == m.ID }) {
			continue
		}
		named, err := q.StoredModelInUse(ctx, t.stored(m.ID))
		if err != nil {
			return nil, err
		}
		if named {
			kept = append(kept, m)
		}
	}
	return kept, nil
}

func (s *Service) targets(ctx context.Context) ([]listTarget, error) {
	rows, err := s.db.Queries().ListModelProviders(ctx)
	if err != nil {
		return nil, errors.Join(errors.New("list model providers"), err)
	}
	var targets []listTarget
	if s.envList.Provider != "" {
		targets = append(targets, s.environmentTarget())
	}
	for _, row := range rows {
		targets = append(targets, s.recordTarget(ctx, row))
	}
	return targets, nil
}

func (s *Service) Refresh(ctx context.Context) error {
	_, err := s.refresh(ctx)
	return err
}

func (s *Service) refresh(ctx context.Context) (transient bool, err error) {
	if s.lister == nil || !s.lister.Available() {
		return true, listing.ErrUnavailable
	}
	targets, err := s.targets(ctx)
	if err != nil {
		return false, err
	}
	var (
		wg   sync.WaitGroup
		mu   sync.Mutex
		errs []error
		gate = make(chan struct{}, refreshParallel)
	)
	for _, t := range targets {
		gate <- struct{}{}
		wg.Go(func() {
			defer func() { <-gate }()
			again, err := s.fetch(ctx, t)
			mu.Lock()
			defer mu.Unlock()
			transient = transient || again
			if err != nil {
				errs = append(errs, err)
			}
		})
	}
	wg.Wait()
	return transient, errors.Join(errs...)
}

func (s *Service) refreshAfterSave(ctx context.Context, row dbsqlc.ModelProvider) {
	if s.lister == nil || !s.lister.Available() {
		return
	}
	_, err := s.fetch(ctx, s.recordTarget(ctx, row))
	if err != nil && ctx.Err() == nil {
		s.logger.WarnContext(ctx, "model list refresh failed", logattrs.Failure("model_list_refresh_failed", err, slog.String("uid", row.Uid))...)
	}
}

func (s *Service) RunLists(ctx context.Context, served *workspace.Served, every time.Duration) {
	if s.lister == nil {
		return
	}
	served.Each(ctx, func(wctx context.Context) { s.runWorkspaceLists(wctx, every) })
}

func (s *Service) runWorkspaceLists(ctx context.Context, every time.Duration) {
	retries := 0
	for {
		wait := availabilityPoll
		if s.lister.Available() {
			wait = every
			if s.refreshLogged(ctx) && retries < maxListRetries {
				retries++
				wait = s.retryEvery
			} else {
				retries = 0
			}
		}
		select {
		case <-ctx.Done():
			return
		case <-time.After(wait):
		}
	}
}

func (s *Service) refreshLogged(ctx context.Context) (transient bool) {
	transient, err := s.refresh(ctx)
	if err != nil && ctx.Err() == nil && !errors.Is(err, listing.ErrUnavailable) {
		s.logger.WarnContext(ctx, "model list refresh failed", logattrs.Failure("model_list_refresh_failed", err)...)
	}
	return transient
}

func cleanHidden(models []string) ([]string, *config.FieldError) {
	out := make([]string, 0, len(models))
	for _, m := range models {
		m = strings.TrimSpace(m)
		if m == "" || utf8.RuneCountInString(m) > maxModelRunes || strings.ContainsFunc(m, func(r rune) bool { return unicode.IsSpace(r) || unicode.IsControl(r) }) {
			return nil, &config.FieldError{Field: "models", Message: fmt.Sprintf("each model must be 1 to %d characters without spaces", maxModelRunes)}
		}
		if !slices.Contains(out, m) {
			out = append(out, m)
		}
	}
	if len(out) > listing.MaxModels {
		return nil, &config.FieldError{Field: "models", Message: fmt.Sprintf("must list at most %d models", listing.MaxModels)}
	}
	return out, nil
}

type hiddenList struct {
	before []string
	save   func(hidden []string) error
}

type hiddenTarget struct {
	open   func(ctx context.Context, q *dbsqlc.Queries) (hiddenList, error)
	label  string
	typed  []string
	stored func(model string) string
	target audit.Target
}

func openEnvironmentHidden(ctx context.Context, q *dbsqlc.Queries) (hiddenList, error) {
	if err := lockEnvironmentList(ctx, q); err != nil {
		return hiddenList{}, err
	}
	stored, err := loadEnvironmentList(ctx, q)
	if err != nil {
		return hiddenList{}, err
	}
	return hiddenList{before: stored.Hidden, save: func(hidden []string) error {
		stored.Hidden = hidden
		return saveEnvironmentList(ctx, q, stored)
	}}, nil
}

func openProviderHidden(ctx context.Context, q *dbsqlc.Queries, uid string) (hiddenList, error) {
	current, err := q.GetModelProviderByUIDForUpdate(ctx, uid)
	if errors.Is(err, pgx.ErrNoRows) {
		return hiddenList{}, ErrNotFound
	}
	if err != nil {
		return hiddenList{}, err
	}
	return hiddenList{before: current.HiddenModels, save: func(hidden []string) error {
		_, err := q.SaveHiddenModels(ctx, dbsqlc.SaveHiddenModelsParams{Uid: uid, Hidden: hidden})
		return err
	}}, nil
}

func (s *Service) hiddenTarget(ctx context.Context, id string) (t hiddenTarget, err error) {
	if id == EnvironmentKey {
		if s.env.Provider == "" {
			return t, ErrNotFound
		}
		return hiddenTarget{
			open:  openEnvironmentHidden,
			label: environmentLabel, typed: s.env.Models, stored: func(m string) string { return m },
			target: audit.Target{Kind: targetKind, ID: EnvironmentKey, Name: environmentLabel},
		}, nil
	}
	var uuid pgtype.UUID
	if uuid.Scan(id) != nil {
		return t, ErrNotFound
	}
	row, err := s.db.Queries().GetModelProvider(ctx, uuid)
	if errors.Is(err, pgx.ErrNoRows) {
		return t, ErrNotFound
	}
	if err != nil {
		return t, err
	}
	return hiddenTarget{
		open: func(ctx context.Context, q *dbsqlc.Queries) (hiddenList, error) {
			return openProviderHidden(ctx, q, row.Uid)
		},
		label: row.Label, typed: row.Models, stored: func(m string) string { return StoredModel(row.Uid, m) }, target: targetOf(row),
	}, nil
}

func (s *Service) SetHidden(ctx context.Context, id string, models []string) error {
	hidden, problem := cleanHidden(models)
	if problem != nil {
		return &InvalidError{Fields: []config.FieldError{*problem}}
	}
	target, err := s.hiddenTarget(ctx, id)
	if err != nil {
		return err
	}
	return s.db.InTx(ctx, func(q *dbsqlc.Queries) error {
		list, err := target.open(ctx, q)
		if err != nil {
			return err
		}
		before := slices.Clone(list.before)
		if before == nil {
			before = []string{}
		}
		for _, m := range hidden {
			if slices.Contains(before, m) || slices.Contains(target.typed, m) {
				continue
			}
			inUse, err := q.StoredModelInUse(ctx, target.stored(m))
			if err != nil {
				return err
			}
			if inUse {
				return &InUseError{Label: target.label, Model: m}
			}
		}
		if err := list.save(hidden); err != nil {
			return err
		}
		return audit.Record(ctx, q, audit.Event{Action: actionUpdate, Target: target.target, Data: map[string]any{
			"changes": map[string]any{"hidden_models": map[string]any{"from": slices.Clone(before), "to": slices.Clone(hidden)}},
		}})
	})
}
