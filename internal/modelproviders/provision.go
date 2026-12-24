package modelproviders

import (
	"context"
	"crypto/sha256"
	"encoding/base32"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"strings"

	"github.com/jackc/pgx/v5/pgtype"

	"github.com/observebase/observebase/internal/audit"
	"github.com/observebase/observebase/internal/config"
	"github.com/observebase/observebase/internal/datasource"
	"github.com/observebase/observebase/internal/db/dbsqlc"
	"github.com/observebase/observebase/internal/egress"
	"github.com/observebase/observebase/internal/llm/catalogue"
	"github.com/observebase/observebase/internal/sealed"
	"github.com/observebase/observebase/internal/workspace"
)

var fileFields = map[string]string{"base_url": "baseUrl", "default_effort": "defaultEffort", "api_key": "secretEnv or secretFile"}

func ProvisionedUID(fileUID string) string {
	sum := sha256.Sum256([]byte("model provider " + fileUID))
	return catalogue.UIDPrefix + strings.ToLower(base32.StdEncoding.WithPadding(base32.NoPadding).EncodeToString(sum[:5]))
}

func (s *Service) Provision(ctx context.Context, entries []config.ModelProvider) error {
	return s.db.InTx(ctx, func(q *dbsqlc.Queries) error {
		if err := q.LockModelProviders(ctx, workspace.LockKey(ctx, "model_providers")); err != nil {
			return err
		}
		rows, err := q.ListModelProviders(ctx)
		if err != nil {
			return err
		}
		wanted := make(map[string]bool, len(entries))
		for _, e := range entries {
			wanted[ProvisionedUID(e.UID)] = true
		}
		kept, err := removeUnlisted(ctx, q, rows, wanted)
		if err != nil {
			return err
		}
		cleans := make([]checked, len(entries))
		for i, e := range entries {
			if cleans[i], err = s.checkEntry(ctx, e); err != nil {
				return fmt.Errorf("model provider %q: %w", e.UID, err)
			}
		}
		if err := checkLabels(entries, cleans, kept); err != nil {
			return err
		}
		if err := parkChangedLabels(ctx, q, entries, cleans, kept); err != nil {
			return err
		}
		for i, e := range entries {
			row, err := s.provisionOne(ctx, q, e, cleans[i], kept)
			if err != nil {
				return fmt.Errorf("model provider %q: %w", e.UID, err)
			}
			kept = withRow(kept, row)
		}
		return s.warnOfDomainsNotAllowed(ctx, entries, cleans)
	})
}

func (s *Service) warnOfDomainsNotAllowed(ctx context.Context, entries []config.ModelProvider, cleans []checked) error {
	if len(entries) == 0 {
		return nil
	}
	list, err := s.domains.Allowed(ctx)
	if err != nil {
		return err
	}
	for i, e := range entries {
		var refused *egress.HostError
		if errors.As(s.refusal(list, cleans[i].host, false), &refused) {
			s.logger.WarnContext(ctx, "a model provider from the file cannot be called until an Admin allows its domain", slog.String("uid", e.UID), slog.String("host", refused.Host))
		}
	}
	return nil
}

func removeUnlisted(ctx context.Context, q *dbsqlc.Queries, rows []dbsqlc.ModelProvider, wanted map[string]bool) ([]dbsqlc.ModelProvider, error) {
	kept := make([]dbsqlc.ModelProvider, 0, len(rows))
	for _, row := range rows {
		if !row.Provisioned || wanted[row.Uid] {
			kept = append(kept, row)
			continue
		}
		if _, err := q.DeleteModelProvider(ctx, row.ID); err != nil {
			return nil, err
		}
		if err := audit.Record(ctx, q, audit.Event{Action: actionDelete, Target: targetOf(row), Data: createdData(row)}); err != nil {
			return nil, err
		}
	}
	return kept, nil
}

func checkLabels(entries []config.ModelProvider, cleans []checked, rows []dbsqlc.ModelProvider) error {
	taken := make(map[string]bool, len(rows)+len(entries))
	for _, row := range rows {
		if !row.Provisioned {
			taken[strings.ToLower(row.Label)] = true
		}
	}
	for i, e := range entries {
		label := strings.ToLower(cleans[i].label)
		if taken[label] {
			err := invalidField("label", fmt.Sprintf("%q is already used by another model provider", cleans[i].label))
			return fmt.Errorf("model provider %q: %w", e.UID, err)
		}
		taken[label] = true
	}
	return nil
}

func parkChangedLabels(ctx context.Context, q *dbsqlc.Queries, entries []config.ModelProvider, cleans []checked, rows []dbsqlc.ModelProvider) error {
	for i, e := range entries {
		uid := ProvisionedUID(e.UID)
		index := slices.IndexFunc(rows, func(r dbsqlc.ModelProvider) bool { return r.Uid == uid && r.Provisioned })
		if index < 0 || rows[index].Label == cleans[i].label {
			continue
		}
		row := rows[index]
		_, err := q.UpdateProvisionedModelProvider(ctx, dbsqlc.UpdateProvisionedModelProviderParams{
			ID: row.ID, Kind: row.Kind, Label: "parked " + row.ID.String(), BaseUrl: row.BaseUrl, Models: row.Models,
			DefaultEffort: row.DefaultEffort, KeyCiphertext: row.KeyCiphertext,
		})
		if err != nil {
			return err
		}
	}
	return nil
}

func withRow(rows []dbsqlc.ModelProvider, row dbsqlc.ModelProvider) []dbsqlc.ModelProvider {
	for i := range rows {
		if rows[i].ID == row.ID {
			rows[i] = row
			return rows
		}
	}
	return append(rows, row)
}

func (s *Service) checkEntry(ctx context.Context, e config.ModelProvider) (checked, error) {
	clean, err := checkFields(e.Kind, e.Label, e.BaseURL, e.Models, e.DefaultEffort)
	if err != nil {
		return checked{}, inFileTerms(err)
	}
	if e.Key.IsZero() && clean.kind != KindOpenAICompatible {
		return checked{}, invalidField("secretEnv or secretFile", "is required for this kind of provider")
	}
	if !e.Key.IsZero() {
		if problem := checkKey(e.Key.Reveal()); problem != nil {
			return checked{}, invalidField("secretEnv or secretFile", problem.Message)
		}
	}
	err = s.mayConnect(ctx, clean.host)
	var refused *egress.HostError
	if errors.Is(err, ErrAddressRefused) || errors.As(err, &refused) {
		return checked{}, invalidField("baseUrl", err.Error())
	}
	return clean, err
}

func invalidField(field, message string) error {
	return &InvalidError{Fields: []config.FieldError{{Field: field, Message: message}}}
}

func inFileTerms(err error) error {
	var invalid *InvalidError
	if !errors.As(err, &invalid) {
		return err
	}
	fields := make([]config.FieldError, len(invalid.Fields))
	for i, f := range invalid.Fields {
		if name, renamed := fileFields[f.Field]; renamed {
			f.Field = name
		}
		fields[i] = f
	}
	return &InvalidError{Fields: fields}
}

func (s *Service) provisionOne(ctx context.Context, q *dbsqlc.Queries, e config.ModelProvider, clean checked, rows []dbsqlc.ModelProvider) (dbsqlc.ModelProvider, error) {
	uid := ProvisionedUID(e.UID)
	index := slices.IndexFunc(rows, func(r dbsqlc.ModelProvider) bool { return r.Uid == uid })
	switch {
	case index < 0:
		return s.provisionNew(ctx, q, e.Key, uid, clean, len(rows))
	case !rows[index].Provisioned:
		return dbsqlc.ModelProvider{}, invalidField("uid", "is already used by a model provider added in the app")
	}
	return s.provisionExisting(ctx, q, e.Key, rows[index], clean)
}

func (s *Service) provisionNew(ctx context.Context, q *dbsqlc.Queries, key datasource.Secret, uid string, clean checked, count int) (dbsqlc.ModelProvider, error) {
	if count >= MaxProviders {
		return dbsqlc.ModelProvider{}, ErrTooMany
	}
	id := newID()
	sealedKey, err := s.sealOptional(ctx, id, key)
	if err != nil {
		return dbsqlc.ModelProvider{}, err
	}
	row, err := q.InsertModelProvider(ctx, dbsqlc.InsertModelProviderParams{
		ID: id, Uid: uid, Kind: clean.kind, Label: clean.label, BaseUrl: textOrNull(clean.baseURL), KeyCiphertext: sealedKey,
		Models: clean.models, DefaultEffort: textOrNull(clean.defaultEffort), Provisioned: true,
	})
	if err != nil {
		return dbsqlc.ModelProvider{}, err
	}
	return row, audit.Record(ctx, q, audit.Event{Action: actionCreate, Target: targetOf(row), Data: createdData(row)})
}

func (s *Service) provisionExisting(ctx context.Context, q *dbsqlc.Queries, key datasource.Secret, row dbsqlc.ModelProvider, clean checked) (dbsqlc.ModelProvider, error) {
	keySame, err := s.holdsKey(ctx, row, key)
	if err != nil {
		return dbsqlc.ModelProvider{}, err
	}
	if keySame && sameFields(row, clean) {
		return row, nil
	}
	if err := s.warnOfDroppedModels(ctx, q, row, clean.models); err != nil {
		return dbsqlc.ModelProvider{}, err
	}
	sealedKey := row.KeyCiphertext
	if !keySame {
		if sealedKey, err = s.sealOptional(ctx, row.ID, key); err != nil {
			return dbsqlc.ModelProvider{}, err
		}
	}
	updated, err := q.UpdateProvisionedModelProvider(ctx, dbsqlc.UpdateProvisionedModelProviderParams{
		ID: row.ID, Kind: clean.kind, Label: clean.label, BaseUrl: textOrNull(clean.baseURL), Models: clean.models,
		DefaultEffort: textOrNull(clean.defaultEffort), KeyCiphertext: sealedKey,
	})
	if err != nil {
		return dbsqlc.ModelProvider{}, err
	}
	if !keySame || row.BaseUrl != updated.BaseUrl {
		if err := q.ClearModelList(ctx, updated.Uid); err != nil {
			return dbsqlc.ModelProvider{}, err
		}
	}
	return updated, audit.Record(ctx, q, audit.Event{Action: actionUpdate, Target: targetOf(updated), Data: updatedData(row, updated, !keySame)})
}

func (s *Service) warnOfDroppedModels(ctx context.Context, q *dbsqlc.Queries, row dbsqlc.ModelProvider, kept []string) error {
	for _, gone := range row.Models {
		if slices.Contains(kept, gone) {
			continue
		}
		named, err := q.CountStoredModelNames(ctx, StoredModel(row.Uid, gone))
		if err != nil {
			return err
		}
		if named.Agents > 0 {
			s.logger.WarnContext(ctx, "provisioned model dropped while custom agents name it",
				slog.String("uid", row.Uid), slog.String("model", gone), slog.Int64("agents", named.Agents), slog.Int64("triggers", named.Triggers))
		}
	}
	return nil
}

func sameFields(row dbsqlc.ModelProvider, clean checked) bool {
	return row.Kind == clean.kind && row.Label == clean.label && row.BaseUrl.String == clean.baseURL &&
		slices.Equal(row.Models, clean.models) && row.DefaultEffort.String == clean.defaultEffort
}

func (s *Service) sealOptional(ctx context.Context, id pgtype.UUID, key datasource.Secret) ([]byte, error) {
	if key.IsZero() {
		return nil, nil
	}
	return s.seal(ctx, id, key.Reveal())
}

func (s *Service) holdsKey(ctx context.Context, row dbsqlc.ModelProvider, key datasource.Secret) (bool, error) {
	if len(row.KeyCiphertext) == 0 {
		return key.IsZero(), nil
	}
	if key.IsZero() {
		return false, nil
	}
	plain, err := s.key.Open(ctx, sealed.PurposeModelProviderKey, row.ID, row.KeyCiphertext)
	switch {
	case errors.Is(err, sealed.ErrKeyLookup):
		return false, err
	case err != nil:
		return false, nil
	}
	return string(plain) == key.Reveal(), nil
}
