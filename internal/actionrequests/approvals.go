package actionrequests

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/observebase/observebase/internal/actor"
	"github.com/observebase/observebase/internal/auth"
	"github.com/observebase/observebase/internal/db/dbsqlc"
)

const MaxApprovers = 10

var ErrNotApprover = errors.New("your approval is already stored, or the rules for this action do not count it")

type Call struct {
	Source      string
	Tool        string
	Destructive bool
}

type Rule struct {
	Approvers    int
	UserGroups   []uuid.UUID
	NotRequester bool
}

type Policy func(ctx context.Context) (func(Call) []Rule, error)

type Approval struct {
	UserID string
	Name   string
	At     time.Time
}

type RuleProgress struct {
	Rule
	Approved       int
	UserGroupNames []string
}

type approver struct {
	id     string
	groups []pgtype.UUID
}

func (s *Service) ApproveUnder(policy Policy) { s.policy = policy }

func (r Rule) counts(a approver, requester actor.Actor) bool {
	if r.NotRequester && requester.Kind == auth.KindUser && requester.ID == a.id {
		return false
	}
	return len(r.UserGroups) == 0 || slices.ContainsFunc(a.groups, func(id pgtype.UUID) bool { return slices.Contains(r.UserGroups, id.Bytes) })
}

func (r Request) approved() bool {
	return !slices.ContainsFunc(r.Rules, func(p RuleProgress) bool { return p.Approved < p.Approvers })
}

func (r Request) countsFor(a approver) bool {
	return len(r.Rules) == 0 || slices.ContainsFunc(r.Rules, func(p RuleProgress) bool { return p.counts(a, r.RequestedBy) })
}

func (s *Service) withRules(ctx context.Context, requests []Request) error {
	if s.policy == nil || !slices.ContainsFunc(requests, func(r Request) bool { return r.State == StateWaiting }) {
		return nil
	}
	rulesOf, err := s.policy(ctx)
	if err != nil {
		return fmt.Errorf("read the approval rules of an action: %w", err)
	}
	for i := range requests {
		r := &requests[i]
		if r.State != StateWaiting {
			continue
		}
		for _, rule := range rulesOf(Call{Source: r.Action.SourceUID, Tool: r.Action.Tool, Destructive: r.Action.Destructive}) {
			rule.Approvers = min(max(rule.Approvers, 1), MaxApprovers)
			r.Rules = append(r.Rules, RuleProgress{Rule: rule})
		}
	}
	return nil
}

func withApprovals(ctx context.Context, q *dbsqlc.Queries, by auth.Principal, requests []Request) error {
	ids := make([]pgtype.UUID, len(requests))
	at := make(map[pgtype.UUID]*Request, len(requests))
	ruled := false
	for i := range requests {
		r := &requests[i]
		ids[i], at[r.ID] = r.ID, r
		r.Approvals = nil
		for j := range r.Rules {
			r.Rules[j].Approved, r.Rules[j].UserGroupNames = 0, nil
		}
		ruled = ruled || len(r.Rules) > 0
	}
	rows, err := q.ListActionApprovals(ctx, ids)
	if err != nil {
		return fmt.Errorf("list the approvals of an action: %w", err)
	}
	for _, row := range rows {
		r := at[row.ActionRequestID]
		r.Approvals = append(r.Approvals, Approval{UserID: row.UserID.String(), Name: row.UserName, At: row.ApprovedAt.Time.UTC()})
		for i := range r.Rules {
			if row.Counts && r.Rules[i].counts(approver{row.UserID.String(), row.UserGroupIds}, r.RequestedBy) {
				r.Rules[i].Approved++
			}
		}
	}
	if !ruled {
		return nil
	}
	return withApprover(ctx, q, by, requests)
}

func withApprover(ctx context.Context, q *dbsqlc.Queries, by auth.Principal, requests []Request) error {
	mine, err := q.ListUserGroupsOf(ctx, by.UserID())
	if err != nil {
		return fmt.Errorf("list the user groups of an approver: %w", err)
	}
	var ids []pgtype.UUID
	for i := range requests {
		r := &requests[i]
		has := slices.ContainsFunc(r.Approvals, func(a Approval) bool { return a.UserID == by.ID })
		r.approvalSpent = has && !r.approved() || !r.countsFor(approver{by.ID, mine})
		for _, rule := range r.Rules {
			for _, id := range rule.UserGroups {
				ids = append(ids, pgtype.UUID{Bytes: id, Valid: true})
			}
		}
	}
	names, err := q.ListUserGroupNames(ctx, ids)
	if err != nil {
		return fmt.Errorf("name the user groups that approve an action: %w", err)
	}
	for i := range requests {
		for j := range requests[i].Rules {
			rule := &requests[i].Rules[j]
			for _, group := range names {
				if slices.Contains(rule.UserGroups, group.ID.Bytes) {
					rule.UserGroupNames = append(rule.UserGroupNames, group.Name)
				}
			}
		}
	}
	return nil
}
