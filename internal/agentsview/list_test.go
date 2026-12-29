package agentsview

import (
	"net/http"
	"net/url"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/observebase/observebase/internal/auth"
	"github.com/observebase/observebase/internal/folders/foldertest"
)

const workspaceID = "00000000-0000-0000-0000-000000000001"

func (f fixture) a2aAgent(owner auth.Principal, name string) string {
	f.t.Helper()
	return f.one(`INSERT INTO agents (workspace_id, name, owner_kind, owner_id, cost_cap_usd, protocol, card_url, endpoint_url, kind) VALUES ($1, $2, 'user', $3, 1, 'a2a', 'https://agent.example/card', 'https://agent.example/a2a', 'a2a') RETURNING id`, workspaceID, name, owner.ID)
}

func (f fixture) grantAgent(name, grant string) string {
	f.t.Helper()
	return f.one(`INSERT INTO agents (workspace_id, name, owner_kind, cost_cap_usd, grant_id, kind) VALUES ($1, $2, 'user', 1, $3, 'mcp') RETURNING id`, workspaceID, name, grant)
}

func (f fixture) accountAgent(name, account string) string {
	f.t.Helper()
	return f.one(`INSERT INTO agents (workspace_id, name, owner_kind, cost_cap_usd, service_account_id, kind) VALUES ($1, $2, 'service_account', 1, $3, 'service_account') RETURNING id`, workspaceID, name, account)
}

func (f fixture) customAgentWatching(owner auth.Principal, name, folder string) string {
	f.t.Helper()
	observation := f.one(`INSERT INTO observations (workspace_id, folder_id, title, created_by_kind, created_by_id, created_by_name) VALUES ($1, $2::uuid, $3, 'user', $4, $5) RETURNING id`, workspaceID, folder, name, owner.ID, owner.Name)
	return f.one(`INSERT INTO agents (workspace_id, name, owner_kind, owner_id, instructions, cost_cap_usd, builtin, observation_id, kind) VALUES ($1, $2, 'user', $3, 'watch', 1, true, $4, 'custom') RETURNING id`, workspaceID, name, owner.ID, observation)
}

func agentList(t *testing.T, h http.Handler, query string) overviewJSON {
	t.Helper()
	var out overviewJSON
	if code := get(t, h, "/api/v1/agents"+query, &out); code != http.StatusOK {
		t.Fatalf("GET /agents%s = %d", query, code)
	}
	return out
}

func byName(list overviewJSON) map[string]AgentJSON {
	out := map[string]AgentJSON{}
	for _, a := range list.Agents {
		out[a.Name] = a
	}
	return out
}

func names(list overviewJSON) []string {
	out := make([]string, 0, len(list.Agents))
	for _, a := range list.Agents {
		out = append(out, a.Name)
	}
	slices.Sort(out)
	return out
}

func TestOneListHoldsAnAgentOfEachKindWithItsKind(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	ada := f.user("ada", auth.RoleAdmin)
	f.customAgent(ada, "Nightly")
	grant := f.grant(ada, "Claude Code", true)
	f.grantAgent("Claude", grant)
	f.accountAgent("ci", f.serviceAccount("ci", true))
	f.a2aAgent(ada, "Remote")

	got := byName(agentList(t, router(f.d, ada, Observebase{}), ""))
	want := map[string]string{"Observer": "builtin", "Nightly": "custom", "Claude": "mcp", "ci": "service_account", "Remote": "a2a"}
	if len(got) != len(want) {
		t.Fatalf("agents = %v, want %d", names(overviewJSON{Listing: Listing{Agents: mapValues(got)}}), len(want))
	}
	for name, kind := range want {
		if got[name].Kind != kind {
			t.Errorf("%s has kind %q, want %q", name, got[name].Kind, kind)
		}
	}
	if o := got["Nightly"].Owner; o == nil || o.Kind != "user" || o.Name != "ada" {
		t.Errorf("a custom agent's owner = %+v", o)
	}
	if o := got["Claude"].Owner; o == nil || o.Name != "ada" {
		t.Errorf("a connected agent's owner is the user who connected it, got %+v", o)
	}
	if got["Observer"].Owner != nil || got["ci"].Owner != nil {
		t.Errorf("the Observer and a service account have no owner")
	}
	if got["Claude"].Presence == nil || *got["Claude"].Presence != "offline" || got["ci"].Presence == nil || got["Nightly"].Presence != nil {
		t.Errorf("presence belongs to connected agents and service accounts: %+v %+v %+v", got["Claude"].Presence, got["ci"].Presence, got["Nightly"].Presence)
	}
}

func TestAServiceAccountsOwnerIsTheUserWhoCreatedItAndNoOneOnceTheyAreGone(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	ada := f.user("ada", auth.RoleAdmin)
	bob := f.user("bob", auth.RoleEditor)
	account := f.serviceAccount("ci", true)
	f.accountAgent("ci", account)
	f.d.Exec(t, `UPDATE service_accounts SET created_by = $2 WHERE id = $1`, account, bob.ID)
	h := router(f.d, ada, Observebase{})

	if o := byName(agentList(t, h, ""))["ci"].Owner; o == nil || o.Kind != "user" || o.ID != bob.ID || o.Name != "bob" {
		t.Errorf("a service account's owner = %+v, want bob", o)
	}
	if got := agentList(t, h, "?owner="+bob.ID); !slices.Equal(names(got), []string{"ci"}) || got.TotalCount != 1 {
		t.Errorf("owner=bob = %v, total %d", names(got), got.TotalCount)
	}
	if got := agentList(t, h, "?owner="+ada.ID); len(got.Agents) != 0 || got.TotalCount != 0 {
		t.Errorf("owner=ada = %v, total %d", names(got), got.TotalCount)
	}

	f.d.Exec(t, `UPDATE service_accounts SET created_by = NULL WHERE id = $1`, account)
	if o := byName(agentList(t, h, ""))["ci"].Owner; o != nil {
		t.Errorf("a service account whose creator is gone has owner %+v", o)
	}
}

func mapValues(m map[string]AgentJSON) []AgentJSON {
	out := make([]AgentJSON, 0, len(m))
	for _, a := range m {
		out = append(out, a)
	}
	return out
}

func TestEachKindIsListedOnlyToThoseWhoMaySeeIt(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	ada := f.user("ada", auth.RoleEditor)
	bob := f.user("bob", auth.RoleEditor)
	root := f.user("root", auth.RoleAdmin)
	open := foldertest.Open(f.t, f.d, "Checkout")
	closed := foldertest.AdminsOnly(f.t, f.d, "Private")
	f.customAgentWatching(ada, "Ada's agent", open.String())
	f.customAgentWatching(ada, "Hidden agent", closed.String())
	grant := f.grant(ada, "Claude Code", true)
	f.grantAgent("Claude", grant)
	f.grantAgent("Expired", f.grant(ada, "Expired", false))
	f.accountAgent("ci", f.serviceAccount("ci", true))
	f.accountAgent("idle", f.serviceAccount("idle", false))
	f.a2aAgent(ada, "Remote")

	cases := []struct {
		who  auth.Principal
		want []string
	}{
		{ada, []string{"Ada's agent", "Claude", "Hidden agent", "Observer", "Remote", "ci"}},
		{bob, []string{"Ada's agent", "Hidden agent", "Observer", "ci"}},
		{root, []string{"Ada's agent", "Hidden agent", "Observer", "Remote", "ci"}},
	}
	for _, c := range cases {
		if got := names(agentList(t, router(f.d, c.who, Observebase{}), "")); !slices.Equal(got, c.want) {
			t.Errorf("%s sees %v, want %v", c.who.Name, got, c.want)
		}
	}
}

func TestTheListFiltersByKindOwnerAndStateAndPagesByOffset(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	ada := f.user("ada", auth.RoleAdmin)
	bob := f.user("bob", auth.RoleEditor)
	f.customAgent(ada, "Alpha")
	paused := f.customAgent(bob, "Bravo")
	f.customAgent(bob, "Charlie")
	f.d.Exec(t, `UPDATE agents SET state = 'paused' WHERE id = $1`, paused)
	h := router(f.d, ada, Observebase{})

	if got := names(agentList(t, h, "?kind=custom")); !slices.Equal(got, []string{"Alpha", "Bravo", "Charlie"}) {
		t.Errorf("kind=custom = %v", got)
	}
	if got := names(agentList(t, h, "?kind=builtin")); !slices.Equal(got, []string{"Observer"}) {
		t.Errorf("kind=builtin = %v", got)
	}
	if got := names(agentList(t, h, "?owner="+bob.ID)); !slices.Equal(got, []string{"Bravo", "Charlie"}) {
		t.Errorf("owner=bob = %v", got)
	}
	if got := names(agentList(t, h, "?state=paused")); !slices.Equal(got, []string{"Bravo"}) {
		t.Errorf("state=paused = %v", got)
	}
	remote := f.a2aAgent(ada, "Remote")
	f.d.Exec(t, `UPDATE agents SET state = 'unreachable' WHERE id = $1`, remote)
	if got := agentList(t, h, "?state=unreachable"); !slices.Equal(names(got), []string{"Remote"}) || got.Agents[0].State != "unreachable" {
		t.Errorf("state=unreachable = %v", names(got))
	}
	f.d.Exec(t, `DELETE FROM agents WHERE id = $1`, remote)
	if got := names(agentList(t, h, "?kind=custom&owner="+bob.ID+"&state=active")); !slices.Equal(got, []string{"Charlie"}) {
		t.Errorf("kind, owner and state together = %v", got)
	}

	if got := names(agentList(t, h, "?q=%20rAv%20")); !slices.Equal(got, []string{"Bravo"}) {
		t.Errorf("q=rAv = %v", got)
	}
	if got := agentList(t, h, "?q=observ&limit=1"); !slices.Equal(names(got), []string{"Observer"}) || got.TotalCount != 1 {
		t.Errorf("q=observ = %v, total %d", names(got), got.TotalCount)
	}

	first := agentList(t, h, "?limit=2")
	if len(first.Agents) != 2 || first.Agents[0].Name != "Observer" || first.TotalCount != 4 || first.NextCursor == nil {
		t.Fatalf("first page = %+v", first.Page)
	}
	second := agentList(t, h, "?limit=2&cursor="+url.QueryEscape(*first.NextCursor))
	if len(second.Agents) != 2 || second.NextCursor != nil || second.TotalCount != 4 {
		t.Fatalf("second page = %d agents, %+v", len(second.Agents), second.Page)
	}
	if got := append(names(first), names(second)...); len(got) != 4 || got[0] == got[2] {
		t.Errorf("pages repeat or drop agents: %v", got)
	}
}

func TestTheListRefusesAFilterItDoesNotKnow(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	h := router(f.d, f.user("ada", auth.RoleAdmin), Observebase{})
	for _, q := range []string{"?kind=robot", "?state=asleep", "?owner=ada", "?q=%20%20", "?q=" + strings.Repeat("a", 201)} {
		var body map[string]any
		if code := get(t, h, "/api/v1/agents"+q, &body); code != http.StatusBadRequest || body["code"] != "invalid_request" {
			t.Errorf("GET /agents%s = %d %v, want 400 invalid_request", q, code, body)
		}
	}
}

func TestAnAgentShowsItsLastRunAndMonthSpendAndNeverPricesAnUnpricedRunAsZero(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	ada := f.user("ada", auth.RoleAdmin)
	priced := f.customAgent(ada, "Priced")
	unpriced := f.customAgent(ada, "Unpriced")
	mixed := f.customAgent(ada, "Mixed")
	f.customAgent(ada, "Quiet")
	canceled := f.customAgent(ada, "Canceled")
	run := func(agent, state, cost string, age time.Duration, origin string) string {
		calls := 0
		if cost == "" && state != "queued" && state != "running" {
			calls = 2
		}
		return f.run(run{by: ada, state: state, cost: cost, origin: origin, saved: agent, age: age, calls: calls})
	}
	run(priced, "succeeded", "0.25", 0, "agent")
	run(priced, "succeeded", "0.5", 0, "agent")
	run(priced, "succeeded", "9", 40*24*time.Hour, "agent")
	run(unpriced, "failed", "", 0, "agent")
	run(mixed, "succeeded", "1.5", 2*time.Hour, "agent")
	run(mixed, "succeeded", "", time.Hour, "agent")
	latest := run(mixed, "running", "", 0, "agent")
	run(mixed, "queued", "", 0, "system")
	run(canceled, "canceled", "", 0, "agent")

	got := byName(agentList(t, router(f.d, ada, Observebase{}), "?kind=custom"))
	if c := got["Priced"].MonthCostUSD; c == nil || *c != 0.75 || got["Priced"].MonthUnpricedRuns != 0 {
		t.Errorf("Priced spends %v with %d unpriced, want 0.75 and 0: last month and the dearer run are not counted twice", c, got["Priced"].MonthUnpricedRuns)
	}
	if got["Unpriced"].MonthCostUSD != nil || got["Unpriced"].MonthUnpricedRuns != 1 {
		t.Errorf("Unpriced = %v %d, want no cost and 1 unpriced run", got["Unpriced"].MonthCostUSD, got["Unpriced"].MonthUnpricedRuns)
	}
	if c := got["Mixed"].MonthCostUSD; c == nil || *c != 1.5 || got["Mixed"].MonthUnpricedRuns != 1 {
		t.Errorf("Mixed = %v %d, want 1.5 and 1 unpriced run", c, got["Mixed"].MonthUnpricedRuns)
	}
	if lr := got["Mixed"].LastRun; lr == nil || lr.ID != latest || lr.State != "running" {
		t.Errorf("Mixed last run = %+v, want the running run and not the system run", lr)
	}
	if got["Canceled"].MonthCostUSD != nil || got["Canceled"].MonthUnpricedRuns != 1 {
		t.Errorf("Canceled = %v %d, want no cost and 1 unpriced run: a canceled run that called a model and has no cost is not free", got["Canceled"].MonthCostUSD, got["Canceled"].MonthUnpricedRuns)
	}
	if c := got["Quiet"].MonthCostUSD; c == nil || *c != 0 || got["Quiet"].LastRun != nil {
		t.Errorf("Quiet = %v %+v, want zero spend for no runs and no last run", c, got["Quiet"].LastRun)
	}
}

func TestTheObserversRowCountsOnlyUserAndMentionRunsAndOnlyTheCallersOwnUnlessAdmin(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	ada := f.user("ada", auth.RoleEditor)
	bob := f.user("bob", auth.RoleEditor)
	root := f.user("root", auth.RoleAdmin)
	saved := f.customAgent(bob, "Nightly")
	f.run(run{by: ada, state: "succeeded", cost: "1"})
	f.run(run{by: bob, state: "succeeded", cost: "2", origin: "mention"})
	f.run(run{by: bob, state: "succeeded", cost: "4", origin: "agent", saved: saved})

	super := root
	super.Role = auth.RoleSuperuser
	cases := []struct {
		name    string
		who     auth.Principal
		want    float64
		lastRun bool
	}{{"ada", ada, 1, true}, {"bob", bob, 2, true}, {"an Admin with no run of their own", root, 3, false}, {"a Superuser", super, 3, true}}
	for _, c := range cases {
		got := byName(agentList(t, router(f.d, c.who, Observebase{}), "?kind=builtin"))["Observer"]
		if got.MonthCostUSD == nil || *got.MonthCostUSD != c.want || (got.LastRun != nil) != c.lastRun {
			t.Errorf("%s sees the Observer spend %v and last run %v, want %v and %v", c.name, got.MonthCostUSD, got.LastRun != nil, c.want, c.lastRun)
		}
	}
}

func TestADraftRunAddsToTheObserversMonthSpendAndIsNeverItsLastRun(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	ada := f.user("ada", auth.RoleEditor)
	bob := f.user("bob", auth.RoleEditor)
	asked := f.run(run{by: ada, state: "succeeded", cost: "1"})
	for _, by := range []auth.Principal{ada, bob} {
		f.d.Exec(t, `INSERT INTO runs (workspace_id, kind, intent, requested_by_kind, requested_by_id, requested_by_name, origin, state, usage, started_at, finished_at)
			VALUES ('00000000-0000-0000-0000-000000000001', 'draft', 'ask', 'user', $1, $2, 'system', 'succeeded', '{"cost_usd": 0.5, "model_calls": 2}', now(), now())`, by.ID, by.Name)
	}

	got := byName(agentList(t, router(f.d, ada, Observebase{}), "?kind=builtin"))["Observer"]
	if got.MonthCostUSD == nil || *got.MonthCostUSD != 1.5 {
		t.Errorf("the Observer's month spend for Ada = %v, want 1.5 with her own draft and not Bob's", got.MonthCostUSD)
	}
	if got.LastRun == nil || got.LastRun.ID != asked {
		t.Errorf("the Observer's last run = %+v, want the asked run %s and never a draft", got.LastRun, asked)
	}
}

func TestAServiceAccountsRunsAreShownToAnAdminOnly(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	ada := f.user("ada", auth.RoleEditor)
	root := f.user("root", auth.RoleAdmin)
	account := f.serviceAccount("ci", true)
	f.accountAgent("ci", account)
	f.run(run{by: ada, state: "succeeded", cost: "1", assigned: "service_account", agentID: account})

	asAda := byName(agentList(t, router(f.d, ada, Observebase{}), ""))["ci"]
	asRoot := byName(agentList(t, router(f.d, root, Observebase{}), ""))["ci"]
	if asAda.LastRun != nil || asRoot.LastRun == nil {
		t.Errorf("last run for ada %+v and for root %+v, want only root to see it", asAda.LastRun, asRoot.LastRun)
	}
}

func TestAKeyListsAgentsWithoutObservebaseAgentAndSeesEveryCustomAgent(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	ada := f.user("ada", auth.RoleEditor)
	closed := foldertest.AdminsOnly(f.t, f.d, "Private")
	account := f.serviceAccount("ci", true)
	f.accountAgent("ci", account)
	f.customAgentWatching(ada, "Ada's agent", closed.String())
	owned := f.one(`INSERT INTO agents (workspace_id, name, owner_kind, owner_id, instructions, cost_cap_usd, builtin, kind) VALUES ($1, 'Key-owned', 'service_account', $2, 'watch', 1, true, 'custom') RETURNING id`, workspaceID, account)
	editor := auth.Principal{Kind: auth.KindServiceAccount, ID: account, Name: "ci", Role: auth.RoleEditor}
	admin := auth.Principal{Kind: auth.KindServiceAccount, ID: account, Name: "ci", Role: auth.RoleAdmin}

	var asEditor map[string]any
	if code := get(t, router(f.d, editor, Observebase{}), "/api/v1/agents", &asEditor); code != http.StatusOK || asEditor["observebase_agent"] != nil {
		t.Fatalf("an Editor key: %d %v, want 200 and a null observebase_agent", code, asEditor["observebase_agent"])
	}
	if got := names(agentList(t, router(f.d, editor, Observebase{}), "")); !slices.Equal(got, []string{"Ada's agent", "Key-owned", "Observer", "ci"}) {
		t.Errorf("an Editor key sees %v, want every custom agent", got)
	}
	if got := agentList(t, router(f.d, editor, Observebase{}), "?owner="+account); len(got.Agents) != 1 || got.Agents[0].ID != owned {
		t.Errorf("owner filter for the key = %+v", got.Agents)
	}
	if got := names(agentList(t, router(f.d, admin, Observebase{}), "")); !slices.Equal(got, []string{"Ada's agent", "Key-owned", "Observer", "ci"}) {
		t.Errorf("an Admin key sees %v, want every custom agent", got)
	}
}

func TestEachConnectedAgentAndServiceAccountShowsItsOwnRunStats(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	root := f.user("root", auth.RoleAdmin)
	busy := f.grant(root, "Busy", true)
	quiet := f.grant(root, "Quiet", true)
	f.grantAgent("Quiet", quiet)
	ci := f.serviceAccount("ci", true)
	idle := f.serviceAccount("idle", true)
	f.accountAgent("idle", idle)
	f.run(run{by: root, state: "succeeded", assigned: "mcp", agentID: busy, cost: "0.5", waited: 2 * time.Second, origin: "agent"})
	f.run(run{by: root, state: "failed", assigned: "mcp", agentID: busy, calls: 1, waited: 4 * time.Second, origin: "agent"})
	f.run(run{by: root, state: "succeeded", assigned: "mcp", agentID: busy, cost: "7", age: 8 * 24 * time.Hour, origin: "agent"})
	f.run(run{by: root, state: "succeeded", assigned: "service_account", agentID: ci, cost: "1", waited: 6 * time.Second, origin: "agent"})
	f.run(run{by: root, state: "succeeded", assigned: "service_account", agentID: ci, cost: "3", origin: "system"})
	h := router(f.d, root, Observebase{})

	var connected connectedListJSON
	if code := get(t, h, "/api/v1/agents/connected", &connected); code != http.StatusOK {
		t.Fatalf("GET /agents/connected = %d", code)
	}
	gotConnected := map[string]statsJSON{}
	for _, c := range connected.Connected {
		gotConnected[c.GrantID] = c.Last7Days
	}
	wantConnected := map[string]statsJSON{
		busy:  {Runs: 2, Failed: 1, CostUSD: ptr(0.5), UnpricedRuns: 1, MedianQueueWaitSeconds: ptr(3.0)},
		quiet: {CostUSD: ptr(0.0)},
	}
	if js(gotConnected) != js(wantConnected) {
		t.Errorf("connected stats = %s, want %s", js(gotConnected), js(wantConnected))
	}

	var accounts serviceAccountListJSON
	if code := get(t, h, "/api/v1/agents/service-accounts", &accounts); code != http.StatusOK {
		t.Fatalf("GET /agents/service-accounts = %d", code)
	}
	gotAccounts := map[string]*statsJSON{}
	for _, a := range accounts.ServiceAccounts {
		gotAccounts[a.ID] = a.Last7Days
	}
	wantAccounts := map[string]*statsJSON{
		ci:   {Runs: 1, CostUSD: ptr(1.0), MedianQueueWaitSeconds: ptr(6.0)},
		idle: {CostUSD: ptr(0.0)},
	}
	if js(gotAccounts) != js(wantAccounts) {
		t.Errorf("service account stats = %s, want %s", js(gotAccounts), js(wantAccounts))
	}
}

func TestEachRowCarriesWhatItsKindShows(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	ada := f.user("ada", auth.RoleAdmin)
	saved := f.customAgent(ada, "Nightly")
	f.d.Exec(t, `UPDATE agents SET monthly_cap_usd = 40 WHERE id = $1`, saved)
	for i, filter := range []string{
		`{"interval_seconds": 21600}`,
		`{"types": ["dashboard.version"]}`,
		`{"interval_seconds": 3600}`,
		`{"interval_seconds": 7200}`,
	} {
		kind := "schedule"
		if i == 1 {
			kind = "event"
		}
		f.d.Exec(t, `INSERT INTO agent_triggers (workspace_id, agent_id, kind, filter, cooldown_seconds, state, created_at) VALUES ('00000000-0000-0000-0000-000000000001', $1, $2, $3::jsonb, 0, 'active', now() + make_interval(secs => $4))`, saved, kind, filter, i)
	}
	f.d.Exec(t, `INSERT INTO agent_triggers (workspace_id, agent_id, kind, filter, cooldown_seconds, state, created_at) VALUES ('00000000-0000-0000-0000-000000000001', $1, 'schedule', '{"interval_seconds": 60}', 0, 'paused', now() - interval '1 hour')`, saved)
	remote := f.a2aAgent(ada, "Remote")
	f.d.Exec(t, `UPDATE agents SET role = 'editor', write_mode = 'propose' WHERE id = $1`, remote)
	grant := f.grant(ada, "Claude Code", true)
	f.grantAgent("Claude", grant)
	account := f.serviceAccount("ci", true)
	f.accountAgent("ci", account)
	f.d.Exec(t, `UPDATE service_accounts SET role = 'viewer' WHERE id = $1`, account)
	f.run(run{by: ada, state: "succeeded", intent: "ask"})

	got := byName(agentList(t, router(f.d, ada, Observebase{}), ""))

	nightly := got["Nightly"]
	if nightly.MonthlyCapUSD == nil || *nightly.MonthlyCapUSD != 40 || nightly.TriggerCount != 4 || len(nightly.Triggers) != 3 {
		t.Fatalf("a custom agent's cap and triggers = %v, %d, %+v", nightly.MonthlyCapUSD, nightly.TriggerCount, nightly.Triggers)
	}
	if nightly.Triggers[0].Kind != "schedule" || string(nightly.Triggers[0].Schedule) != `{"interval_seconds":21600}` || string(nightly.Triggers[0].Event) != "null" {
		t.Errorf("the first trigger = %+v", nightly.Triggers[0])
	}
	if nightly.Triggers[1].Kind != "event" || string(nightly.Triggers[1].Event) != `{"types":["dashboard.version"]}` {
		t.Errorf("the second trigger = %+v", nightly.Triggers[1])
	}
	if nightly.Role != nil || nightly.EndpointHost != nil || nightly.ConnectedAt != nil || nightly.GrantID != nil || nightly.ServiceAccountID != nil {
		t.Errorf("a custom agent carries no role, host or connection time: %+v", nightly)
	}

	remoteRow := got["Remote"]
	if remoteRow.EndpointHost == nil || *remoteRow.EndpointHost != "agent.example" || remoteRow.WriteMode == nil || *remoteRow.WriteMode != "propose" || remoteRow.Role == nil || *remoteRow.Role != "editor" {
		t.Errorf("an A2A agent's host, write mode and role = %v %v %v", remoteRow.EndpointHost, remoteRow.WriteMode, remoteRow.Role)
	}
	if ci := got["ci"]; ci.Role == nil || *ci.Role != "viewer" || ci.MonthlyCapUSD != nil || len(ci.Triggers) != 0 || ci.ServiceAccountID == nil || *ci.ServiceAccountID != account || ci.GrantID != nil {
		t.Errorf("a service account's role, cap, triggers and ids = %v %v %v %v %v", ci.Role, ci.MonthlyCapUSD, ci.Triggers, ci.ServiceAccountID, ci.GrantID)
	}
	if claude := got["Claude"]; claude.ConnectedAt == nil || claude.Role != nil || claude.GrantID == nil || *claude.GrantID != grant || claude.ServiceAccountID != nil {
		t.Errorf("a connected agent's connection time, role and ids = %v %v %v %v", claude.ConnectedAt, claude.Role, claude.GrantID, claude.ServiceAccountID)
	}
	bo := f.user("bo", auth.RoleEditor)
	if ci := byName(agentList(t, router(f.d, bo, Observebase{}), ""))["ci"]; ci.Role != nil {
		t.Errorf("a service account's role is shown to an Admin only, an Editor saw %v", *ci.Role)
	}
	observer := got["Observer"]
	if observer.MonthlyCapUSD != nil || observer.Triggers == nil || len(observer.Triggers) != 0 {
		t.Errorf("Observer has no cap and an empty trigger list: %v %v", observer.MonthlyCapUSD, observer.Triggers)
	}
	if observer.LastRun == nil || observer.LastRun.ResultKind != "none" || observer.LastRun.Investigation {
		t.Errorf("Observer's last run = %+v", observer.LastRun)
	}
}

func TestACustomAgentWhoseObservationIsClosedListsWithoutItsUseOrWhatItWatches(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	ada := f.user("ada", auth.RoleEditor)
	bob := f.user("bob", auth.RoleEditor)
	agent := f.customAgentWatching(ada, "Hidden agent", foldertest.AdminsOnly(f.t, f.d, "Private").String())
	for kind, filter := range map[string]string{"schedule": `{"interval_seconds": 3600}`, "event": `{"types": ["dashboard.version"]}`, "rule": `{"service": "payroll"}`} {
		f.d.Exec(t, `INSERT INTO agent_triggers (workspace_id, agent_id, kind, filter, cooldown_seconds, state) VALUES ($1, $2, $3, $4::jsonb, 0, 'active')`, workspaceID, agent, kind, filter)
	}
	f.run(run{by: ada, state: "succeeded", cost: "0.5", origin: "agent", saved: agent})

	row := func(who auth.Principal) map[string]any {
		var got struct {
			Agents []map[string]any `json:"agents"`
		}
		if code := get(t, router(f.d, who, Observebase{}), "/api/v1/agents?kind=custom", &got); code != http.StatusOK || len(got.Agents) != 1 {
			t.Fatalf("%s lists %d %+v", who.Name, code, got)
		}
		return got.Agents[0]
	}
	whole, summary := row(ada), row(bob)
	for _, field := range []string{"last_run", "month_cost_usd", "month_unpriced_runs", "monthly_cap_usd"} {
		if whole[field] == nil {
			t.Errorf("the owner reads no %s", field)
		}
		if got, sent := summary[field]; sent {
			t.Errorf("a member who cannot view the observation reads %s = %v", field, got)
		}
	}
	if len(summary["triggers"].([]any)) != 3 {
		t.Fatalf("triggers = %v, want the three", summary["triggers"])
	}
	for _, trigger := range summary["triggers"].([]any) {
		sent := trigger.(map[string]any)
		_, event := sent["event"]
		_, rule := sent["rule"]
		if event || rule || (sent["kind"] == "schedule") != (sent["schedule"] != nil) {
			t.Errorf("trigger = %v, want its kind and a schedule's times only", sent)
		}
	}
}
