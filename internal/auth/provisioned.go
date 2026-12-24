package auth

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"log/slog"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/observebase/observebase/internal/audit"
	"github.com/observebase/observebase/internal/db/dbsqlc"
	"github.com/observebase/observebase/internal/opaquetoken"
)

const fileKeyName = "From file"

type FileAccount struct {
	Name        string
	Role        string
	Description string
	TakesRuns   bool
	TakesA2A    bool
	Key         interface{ Reveal() string }
}

type accountAction string

const (
	accountCreate accountAction = "created"
	accountUpdate accountAction = "updated"
	accountKeep   accountAction = "unchanged"
)

type keyAction string

const (
	keyAdd     keyAction = "added"
	keyReplace keyAction = "replaced"
	keyKeep    keyAction = "unchanged"
)

type provisionPlan struct {
	Account accountAction
	Key     keyAction
}

type provisionedState struct {
	Exists      bool
	Provisioned bool
	Role        Role
	Description string
	TakesRuns   bool
	TakesA2A    bool
	KeyHash     []byte
}

type provisionTarget struct {
	Role        Role
	Description string
	TakesRuns   bool
	TakesA2A    bool
	KeyHash     []byte
}

type ProvisionRefusedError struct {
	Name   string
	Reason string
}

func (e *ProvisionRefusedError) Error() string {
	return fmt.Sprintf("service account %q: %s", e.Name, e.Reason)
}

const (
	reasonNotProvisioned = "an account with this name was not created from the service-accounts file and is never taken over by it; give the file's account another name"
	reasonKeyReused      = "the key in its keyFile was used before; write a new key to the file"
	reasonUnknownRole    = "role is not a known role"
)

var errNotProvisioned = errors.New("account not provisioned")

func planProvision(current provisionedState, want provisionTarget) (provisionPlan, error) {
	if !current.Exists {
		return provisionPlan{Account: accountCreate, Key: keyAdd}, nil
	}
	if !current.Provisioned {
		return provisionPlan{}, errNotProvisioned
	}
	plan := provisionPlan{Account: accountKeep, Key: keyKeep}
	if current.Role != want.Role || current.Description != want.Description || current.TakesRuns != want.TakesRuns || current.TakesA2A != want.TakesA2A {
		plan.Account = accountUpdate
	}
	switch {
	case current.KeyHash == nil:
		plan.Key = keyAdd
	case !bytes.Equal(current.KeyHash, want.KeyHash):
		plan.Key = keyReplace
	}
	return plan, nil
}

func (s *Service) EnsureProvisioned(ctx context.Context, accounts []FileAccount) error {
	if err := s.removeUnlisted(ctx, accounts); err != nil {
		return err
	}
	for _, a := range accounts {
		if err := s.ensureProvisioned(ctx, a); err != nil {
			return err
		}
	}
	return nil
}

func (s *Service) removeUnlisted(ctx context.Context, accounts []FileAccount) error {
	listed := make([]string, len(accounts))
	for i, a := range accounts {
		listed[i] = a.Name
	}
	var removed []dbsqlc.DeleteUnlistedProvisionedServiceAccountsRow
	err := s.inTx(ctx, func(q *dbsqlc.Queries) (err error) {
		if removed, err = q.DeleteUnlistedProvisionedServiceAccounts(ctx, listed); err != nil {
			return fmt.Errorf("delete unlisted service accounts: %w", err)
		}
		for _, account := range removed {
			event := provisionedEvent("service_account.delete", account.ID, account.Name, map[string]any{"name": account.Name})
			if err := audit.Record(ctx, q, event); err != nil {
				return fmt.Errorf("record service_account.delete: %w", err)
			}
		}
		return nil
	})
	if err != nil {
		return err
	}
	for _, account := range removed {
		s.logger.InfoContext(ctx, "deleted a service account that the service-accounts file no longer lists",
			slog.String("service_account", account.Name), slog.String("service_account_id", account.ID.String()))
	}
	return nil
}

func (s *Service) ensureProvisioned(ctx context.Context, a FileAccount) error {
	role, ok := ParseAnyRole(a.Role)
	if !ok {
		return &ProvisionRefusedError{Name: a.Name, Reason: reasonUnknownRole}
	}
	token := a.Key.Reveal()
	want := provisionTarget{Role: role, Description: a.Description, TakesRuns: a.TakesRuns, TakesA2A: a.TakesA2A, KeyHash: opaquetoken.Hash(token)}
	current, accountID, err := s.provisionedState(ctx, a.Name)
	if err != nil {
		return fmt.Errorf("read service account: %w", err)
	}
	plan, err := planProvision(current, want)
	if errors.Is(err, errNotProvisioned) {
		return &ProvisionRefusedError{Name: a.Name, Reason: reasonNotProvisioned}
	}
	if plan.Account != accountKeep {
		row, err := s.queries.UpsertProvisionedServiceAccount(ctx, dbsqlc.UpsertProvisionedServiceAccountParams{
			Name: a.Name, Description: a.Description, Role: string(role), TakesRuns: a.TakesRuns, TakesA2aTasks: a.TakesA2A,
		})
		if errors.Is(err, pgx.ErrNoRows) {
			return &ProvisionRefusedError{Name: a.Name, Reason: reasonNotProvisioned}
		}
		if err != nil {
			return fmt.Errorf("write service account: %w", err)
		}
		accountID = row.ID
		accountEvent := audit.Action("service_account.update")
		if plan.Account == accountCreate {
			accountEvent = "service_account.create"
		}
		if err := recordProvisioned(ctx, accountEvent, accountID, a.Name, map[string]any{"name": a.Name, "role": string(role), "takes_runs": a.TakesRuns, "takes_a2a_tasks": a.TakesA2A}); err != nil {
			return err
		}
	}
	if plan.Key != keyKeep {
		err := s.queries.ReplaceProvisionedKey(ctx, dbsqlc.ReplaceProvisionedKeyParams{
			ServiceAccountID: accountID,
			Name:             fileKeyName,
			DisplayPrefix:    token[:displayPrefixLength],
			TokenHash:        want.KeyHash,
		})
		if isUniqueViolation(err) {
			return &ProvisionRefusedError{Name: a.Name, Reason: reasonKeyReused}
		}
		if err != nil {
			return fmt.Errorf("write service account key: %w", err)
		}
		keyData := map[string]any{"name": a.Name, "key_name": fileKeyName}
		if plan.Key == keyReplace {
			if err := recordProvisioned(ctx, "service_account.key_revoke", accountID, a.Name, keyData); err != nil {
				return err
			}
		}
		if err := recordProvisioned(ctx, "service_account.key_create", accountID, a.Name, keyData); err != nil {
			return err
		}
	}
	s.logger.InfoContext(ctx, "service account provisioned", slog.String("service_account", a.Name),
		slog.String("account", string(plan.Account)), slog.String("key", string(plan.Key)), slog.String("role", string(role)), slog.Bool("takes_runs", a.TakesRuns), slog.Bool("takes_a2a_tasks", a.TakesA2A))
	return nil
}

func provisionedEvent(action audit.Action, accountID pgtype.UUID, name string, data map[string]any) audit.Event {
	return audit.Event{Action: action, Target: audit.Target{Kind: "service_account", ID: accountID.String(), Name: name}, Data: data}
}

func recordProvisioned(ctx context.Context, action audit.Action, accountID pgtype.UUID, name string, data map[string]any) error {
	err := audit.RecordNow(ctx, provisionedEvent(action, accountID, name, data))
	if err != nil && !errors.Is(err, audit.ErrNotInstalled) {
		return fmt.Errorf("record %s: %w", action, err)
	}
	return nil
}

func (s *Service) provisionedState(ctx context.Context, name string) (provisionedState, pgtype.UUID, error) {
	account, err := s.queries.GetServiceAccountByName(ctx, name)
	if errors.Is(err, pgx.ErrNoRows) {
		return provisionedState{}, pgtype.UUID{}, nil
	}
	if err != nil {
		return provisionedState{}, pgtype.UUID{}, err
	}
	state := provisionedState{Exists: true, Provisioned: account.Provisioned, Role: Role(account.Role), Description: account.Description, TakesRuns: account.TakesRuns, TakesA2A: account.TakesA2aTasks}
	key, err := s.queries.ActiveKeyByName(ctx, dbsqlc.ActiveKeyByNameParams{ServiceAccountID: account.ID, Name: fileKeyName})
	switch {
	case errors.Is(err, pgx.ErrNoRows):
	case err != nil:
		return provisionedState{}, pgtype.UUID{}, err
	default:
		state.KeyHash = key.TokenHash
	}
	return state, account.ID, nil
}
