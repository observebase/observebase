package actionrequests

import (
	"context"
	"encoding/json"
	"errors"
	"slices"
	"testing"

	"github.com/google/uuid"

	"github.com/observebase/observebase/internal/auth"
)

func (e *env) underRules(rules ...Rule) {
	e.svc.ApproveUnder(func(context.Context) (func(Call) []Rule, error) {
		return func(Call) []Rule { return rules }, nil
	})
}

func (e *env) userGroup(name string, members ...string) uuid.UUID {
	e.t.Helper()
	id := e.scalar(`INSERT INTO teams (name, workspace_id) SELECT $1, id FROM workspaces LIMIT 1 RETURNING id::text`, name)
	for _, member := range members {
		e.exec(`INSERT INTO team_members (team_id, user_id, workspace_id) SELECT $1::uuid, $2::uuid, id FROM workspaces LIMIT 1`, id, e.users[member].ID)
	}
	return uuid.MustParse(id)
}

func (e *env) members() {
	e.t.Helper()
	for name, p := range e.users {
		if p.Kind == auth.KindUser {
			e.exec(`INSERT INTO workspace_members (workspace_id, user_id, role) SELECT id, $1::uuid, $2 FROM workspaces LIMIT 1 ON CONFLICT DO NOTHING`, e.users[name].ID, string(p.Role))
		}
	}
}

func TestAnActionRunsOnceEveryRuleHasItsApprovals(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	e.members()
	sre := e.userGroup("SRE", "Ed", "Vic")
	e.underRules(Rule{Approvers: 2}, Rule{Approvers: 1, UserGroups: []uuid.UUID{sre}})
	r := e.propose("Vic", `{"n":1}`)

	first, err := e.approve("Eve", r)
	if err != nil || first.State != StateWaiting || len(e.server.sent) != 0 {
		t.Fatalf("after one approval = %+v %v, sent %v", first, err, e.server.sent)
	}
	if len(first.Approvals) != 1 || first.Approvals[0].Name != "Eve" || first.Rules[0].Approved != 1 || first.Rules[1].Approved != 0 || !slices.Equal(first.Rules[1].UserGroupNames, []string{"SRE"}) {
		t.Errorf("progress = %+v %+v", first.Approvals, first.Rules)
	}
	if got := first.AllowedTo(e.users["Eve"]); !slices.Equal(got, []Move{MoveReject}) {
		t.Errorf("who approved may still %v", got)
	}
	if _, err := e.approve("Eve", r); !errors.Is(err, ErrNotApprover) {
		t.Errorf("approving twice = %v", err)
	}
	second, err := e.approve("Ada", r)
	if err != nil || second.State != StateWaiting || second.Rules[0].Approved != 2 || len(e.server.sent) != 0 {
		t.Fatalf("two approvals outside the user group = %+v %v, sent %v", second, err, e.server.sent)
	}
	done, err := e.approve("Ed", r)
	if err != nil || done.State != StateSucceeded || len(done.Approvals) != 3 || len(e.server.sent) != 1 {
		t.Fatalf("with every approval = %+v %v, sent %v", done, err, e.server.sent)
	}
	if n := e.scalar(`SELECT count(*)::text FROM activity WHERE type = 'action_request.approval_added'`); n != "2" {
		t.Errorf("%s stored approvals recorded, want 2", n)
	}
}

func TestOnlyApprovalsThatStillCountRunAnAction(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct{ name, lose string }{
		{"deactivated", `UPDATE users SET deactivated_at = now() WHERE id = $1::uuid`},
		{"no longer an Editor", `UPDATE workspace_members SET role = 'viewer' WHERE user_id = $1::uuid`},
		{"removed from the workspace", `DELETE FROM workspace_members WHERE user_id = $1::uuid`},
		{"out of the user group", `DELETE FROM team_members WHERE user_id = $1::uuid`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			e := newEnv(t)
			e.members()
			e.underRules(Rule{Approvers: 2, UserGroups: []uuid.UUID{e.userGroup("SRE", "Ed", "Eve")}})
			r := e.propose("Vic", `{"n":1}`)
			if _, err := e.approve("Eve", r); err != nil {
				t.Fatal(err)
			}
			e.exec(tc.lose, e.users["Eve"].ID)
			got, err := e.approve("Ed", r)
			if err != nil || got.State != StateWaiting || got.Rules[0].Approved != 1 || len(e.server.sent) != 0 {
				t.Errorf("a second approval after the first stopped counting = %+v %v, sent %v", got, err, e.server.sent)
			}
		})
	}
}

func TestAnEditorsApprovalStopsCountingOnceTheSourceIsKeptToAdmins(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	e.members()
	e.underRules(Rule{Approvers: 3})
	r := e.propose("Ada", `{"n":1}`)
	for _, name := range []string{"Eve", "Ada"} {
		if _, err := e.approve(name, r); err != nil {
			t.Fatal(err)
		}
	}
	e.exec(`UPDATE datasources SET audience = 'admins' WHERE uid = 'ops'`)
	if got, err := e.svc.Get(e.as("Ada"), e.users["Ada"], r.ID); err != nil || got.Rules[0].Approved != 1 {
		t.Errorf("approvals that count = %+v %v, want the Admin's alone", got.Rules, err)
	}
}

func TestAnApprovalThatNoRuleCountsIsRefused(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	e.members()
	e.underRules(Rule{NotRequester: true, UserGroups: []uuid.UUID{e.userGroup("SRE", "Ed", "Eve")}})
	r := e.propose("Ed", `{"n":1}`)
	for _, name := range []string{"Ed", "Ada"} {
		shown, err := e.svc.Get(e.as(name), e.users[name], r.ID)
		if err != nil || slices.Contains(shown.AllowedTo(e.users[name]), MoveApprove) {
			t.Errorf("%s may approve: %+v %v", name, shown.AllowedTo(e.users[name]), err)
		}
		if _, err := e.approve(name, r); !errors.Is(err, ErrNotApprover) {
			t.Errorf("%s approving = %v", name, err)
		}
	}
	if n := e.scalar(`SELECT count(*)::text FROM action_request_approvals`); n != "0" || len(e.server.sent) != 0 {
		t.Errorf("%s approvals stored, sent %v", n, e.server.sent)
	}
	if done, err := e.approve("Eve", r); err != nil || done.State != StateSucceeded {
		t.Errorf("a member who did not ask = %+v %v", done, err)
	}
}

func TestAnActionNeverRunsWhileItsRulesCannotBeRead(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	r := e.propose("Vic", `{"n":1}`)
	e.svc.ApproveUnder(func(context.Context) (func(Call) []Rule, error) { return nil, errBroken })
	if _, err := e.approve("Eve", r); !errors.Is(err, errBroken) || len(e.server.sent) != 0 {
		t.Errorf("approving without readable rules = %v, sent %v", err, e.server.sent)
	}
	if _, err := e.svc.List(e.as("Eve"), e.users["Eve"], Query{Limit: 10}); !errors.Is(err, errBroken) {
		t.Errorf("listing without readable rules = %v", err)
	}
	if got, err := e.svc.Reject(e.as("Eve"), e.users["Eve"], r.ID, r.Digest); err != nil || got.State != StateRejected {
		t.Errorf("rejecting without readable rules = %+v %v", got, err)
	}
}

func TestTheAPIShowsApprovalsAndWhatIsMissing(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	e.members()
	e.underRules(Rule{Approvers: 2, NotRequester: true})
	r := e.propose("Vic", `{"n":1}`)
	if _, err := e.approve("Eve", r); err != nil {
		t.Fatal(err)
	}
	shown, err := e.svc.Get(e.as("Ed"), e.users["Ed"], r.ID)
	if err != nil {
		t.Fatal(err)
	}
	raw, err := json.Marshal(jsonOf(e.users["Ed"], shown))
	if err != nil {
		t.Fatal(err)
	}
	var body struct {
		Approvals     []approvalJSON `json:"approvals"`
		ApprovalRules []ruleJSON     `json:"approval_rules"`
	}
	if err := json.Unmarshal(raw, &body); err != nil {
		t.Fatal(err)
	}
	if len(body.Approvals) != 1 || body.Approvals[0].Name != "Eve" || len(body.ApprovalRules) != 1 || body.ApprovalRules[0].Approvers != 2 || body.ApprovalRules[0].Approved != 1 || !body.ApprovalRules[0].NotRequester {
		t.Errorf("body = %s", raw)
	}
}
