package revisions

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgtype"

	"github.com/observebase/observebase/internal/auth"
	"github.com/observebase/observebase/internal/config"
)

func ids(list map[string]any) []string {
	var out []string
	for _, r := range list["requests"].([]any) {
		out = append(out, r.(map[string]any)["id"].(string))
	}
	return out
}

type dailyLimit float64

func (d dailyLimit) For(context.Context) (config.WorkspaceSettings, error) {
	return config.WorkspaceSettings{AgentDailyMaxCostUSD: float64(d)}, nil
}

type unreadSettings struct{}

func (unreadSettings) For(context.Context) (config.WorkspaceSettings, error) {
	return config.WorkspaceSettings{}, errors.New("unread")
}

func TestARunIsReleasedNotFailedWhenTheDailyLimitCannotBeRead(t *testing.T) {
	t.Parallel()
	w := newWorldWith(t, ObservebaseOptions{}, WithSettings(unreadSettings{}), WithCatalogue(testCatalogue("claude", "haiku")))
	ada, root := w.user("Ada", auth.RoleViewer), w.superuser("Root")
	w.want(root, http.MethodGet, "/agent", nil, http.StatusInternalServerError)
	id := w.ask(ada, "Why is search slow?")
	w.noClaim(builtin)
	if got := w.get(ada, id); got["state"] != "queued" || got["failure_code"] != nil {
		t.Errorf("a run whose limit could not be read = %v", got)
	}
	w.svc.settings = dailyLimit(0)
	if held := w.claim(builtin); held.Row.ID.String() != id {
		t.Errorf("the released run was not claimed once the limit could be read")
	}
}

func TestAReleasedRunStillMeetsTheDailyLimitAtItsNextClaim(t *testing.T) {
	t.Parallel()
	w := newWorldWith(t, ObservebaseOptions{}, WithSettings(dailyLimit(1)), WithCatalogue(testCatalogue("claude", "haiku")))
	ada := w.user("Ada", auth.RoleViewer)
	w.ask(ada, "Why is checkout slow?")
	held := w.claim(builtin)
	cost := 2.5
	if _, err := w.svc.End(t.Context(), held.Row, Ending{Failure: FailureProviderError, Usage: &Usage{Provider: "anthropic", Model: "haiku", ModelCalls: 1, CostUSD: &cost}}); err != nil {
		t.Fatal(err)
	}

	w.svc.settings = unreadSettings{}
	over := w.ask(ada, "Why is search slow?")
	w.noClaim(builtin)
	if got := w.get(ada, over); got["state"] != "queued" || got["failure_code"] != nil {
		t.Errorf("a run whose limit could not be read = %v", got)
	}

	w.svc.settings = dailyLimit(1)
	w.noClaim(builtin)
	if got := w.get(ada, over); got["state"] != "failed" || got["failure_code"] != string(FailureDailySpendLimit) {
		t.Errorf("a released run over the daily limit = %v", got)
	}
}

func TestTheAgentShowsSpendOnlyToAdminsAndTheDailyLimitStopsNewRuns(t *testing.T) {
	t.Parallel()
	w := newWorldWith(t, ObservebaseOptions{}, WithSettings(dailyLimit(1)), WithCatalogue(testCatalogue("claude", "haiku")))
	ada, root := w.user("Ada", auth.RoleViewer), w.superuser("Root")

	info := w.want(ada, http.MethodGet, "/agent", nil, http.StatusOK)
	if info["available"] != true || info["model"] != "claude" || fmt.Sprint(info["models"]) != "[claude haiku]" || info["provider"] != "anthropic" || info["effort"] != "medium" || info["today_cost_usd"] != nil || info["daily_max_cost_usd"] != nil {
		t.Errorf("a viewer reads %v", info)
	}
	if got := w.want(ada, http.MethodPost, "/runs", map[string]any{"prompt": "x", "model": "gpt"}, http.StatusBadRequest); got["code"] != CodeModelNotAllowed {
		t.Errorf("an unlisted model = %v", got)
	}
	first := w.start(ada, map[string]any{"prompt": "Why is checkout slow?", "model": "haiku"})
	if first["model"] != "haiku" {
		t.Errorf("model = %v", first["model"])
	}
	held := w.claim(builtin)
	cost := 2.5
	if _, err := w.svc.End(t.Context(), held.Row, Ending{Failure: FailureProviderError, Usage: &Usage{Provider: "anthropic", Model: "haiku", ModelCalls: 1, CostUSD: &cost}}); err != nil {
		t.Fatal(err)
	}
	info = w.want(root, http.MethodGet, "/agent", nil, http.StatusOK)
	if info["today_cost_usd"] != 2.5 || info["daily_max_cost_usd"] != 1.0 {
		t.Errorf("an Admin reads %v", info)
	}
	if got := w.get(ada, first["id"].(string))["usage"].(map[string]any); got["model_calls"] != 1.0 {
		t.Errorf("usage = %v", got)
	}

	over := w.ask(ada, "Why is search slow?")
	w.noClaim(builtin)
	got := w.get(ada, over)
	if got["state"] != "failed" || got["failure_code"] != string(FailureDailySpendLimit) || len(got["steps"].([]any)) != 0 {
		t.Errorf("a run over the daily limit = %v", got)
	}
	if limit := w.get(root, over)["daily_spend_limit_usd"]; limit != 1.0 {
		t.Errorf("an Admin reads the limit as %v", limit)
	}
	if limit := w.get(ada, over)["daily_spend_limit_usd"]; limit != nil {
		t.Errorf("the requester reads the limit as %v", limit)
	}

	if err := w.exec(`ALTER TABLE runs RENAME COLUMN usage TO usage_gone`); err != nil {
		t.Fatal(err)
	}
	if got := w.want(root, http.MethodGet, "/agent", nil, http.StatusInternalServerError); got["code"] != "internal" {
		t.Errorf("an unreadable spend = %v", got)
	}
}

func TestAnUnavailableAgentTakesNoRuns(t *testing.T) {
	t.Parallel()
	w := newWorld(t, func(s *Service) { s.builtIn = nil })
	ada := w.user("Ada", auth.RoleEditor)
	if info := w.want(ada, http.MethodGet, "/agent", nil, http.StatusOK); info["available"] != false || info["model"] != nil || fmt.Sprint(info["models"]) != "[]" {
		t.Errorf("agent = %v", info)
	}
	for _, body := range []map[string]any{{"prompt": "x"}, {"prompt": "x", "kind": "investigate"}, {"prompt": "x", "kind": "revise", "dashboard_id": w.dashboard("D", pgtype.UUID{}).String()}} {
		if got := w.want(ada, http.MethodPost, "/runs", body, http.StatusServiceUnavailable); got["code"] != "agent_unavailable" {
			t.Errorf("%v = %v", body, got)
		}
	}
}

func TestTheRunListShowsOnlyWhatTheCallerMaySeeInPinnedThenNewestOrder(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	ada, grace, root := w.user("Ada", auth.RoleEditor), w.user("Grace", auth.RoleEditor), w.superuser("Root")
	dash := w.dashboard("Checkout", pgtype.UUID{})
	oldest := w.ask(ada, "Why is checkout slow?")
	middle := w.ask(ada, "Why is search 100% slow_ish?")
	revise := w.start(ada, map[string]any{"prompt": "Add a latency panel", "kind": "revise", "dashboard_id": dash.String()})["id"].(string)
	w.ask(grace, "Why is cart slow?")
	newest := revise

	pinned := w.want(ada, http.MethodPatch, "/runs/"+oldest, map[string]any{"pinned": true}, http.StatusOK)["request"].(map[string]any)
	if pinned["pinned_at"] == nil {
		t.Errorf("pinned = %v", pinned)
	}
	titled := w.want(ada, http.MethodPatch, "/runs/"+middle, map[string]any{"title": "  Search  "}, http.StatusOK)["request"].(map[string]any)
	if titled["title"] != "Search" {
		t.Errorf("titled = %v", titled["title"])
	}
	if got := w.want(ada, http.MethodPatch, "/runs/"+middle, map[string]any{"title": nil}, http.StatusOK)["request"].(map[string]any); got["title"] != "Why is search 100% slow_ish?" {
		t.Errorf("a cleared title = %v", got["title"])
	}
	for _, body := range []any{map[string]any{}, map[string]any{"title": 5}, map[string]any{"title": strings.Repeat("t", 1000)}, `{`} {
		w.want(ada, http.MethodPatch, "/runs/"+middle, body, http.StatusBadRequest)
	}
	w.want(grace, http.MethodPatch, "/runs/"+middle, map[string]any{"pinned": true}, http.StatusNotFound)
	w.want(root, http.MethodPatch, "/runs/"+middle, map[string]any{"pinned": true}, http.StatusNotFound)

	list := w.want(ada, http.MethodGet, "/runs", nil, http.StatusOK)
	if got := fmt.Sprint(ids(list)); got != fmt.Sprint([]string{oldest, newest, middle}) {
		t.Errorf("order = %s", got)
	}
	if s := list["summary"].(map[string]any); s["total"] != 3.0 || s["users"] != nil || list["next_cursor"] != nil {
		t.Errorf("summary = %v", list)
	}
	var paged []string
	cursor := ""
	for range 4 {
		page := w.want(ada, http.MethodGet, "/runs?limit=1"+cursor, nil, http.StatusOK)
		paged = append(paged, ids(page)...)
		if cursor != "" && page["summary"] != nil {
			t.Errorf("a later page repeats the summary")
		}
		next, _ := page["next_cursor"].(string)
		if next == "" {
			break
		}
		cursor = "&cursor=" + url.QueryEscape(next)
	}
	if fmt.Sprint(paged) != fmt.Sprint([]string{oldest, newest, middle}) {
		t.Errorf("paged = %v", paged)
	}

	chat := w.row(middle).ChatID.String()
	for _, c := range []struct {
		query string
		want  []string
	}{
		{"q=" + url.QueryEscape("100% slow_"), []string{middle}},
		{"q=cart", nil},
		{"pinned=true", []string{oldest}},
		{"pinned=false", []string{newest, middle}},
		{"state=queued&state=running", []string{oldest, newest, middle}},
		{"state=failed", nil},
		{"dashboard_id=" + dash.String(), []string{newest}},
		{"chat_id=" + chat, []string{middle}},
		{"observation_id=" + chat, nil},
		{"anchored=true", nil},
		{"anchored=false&scope=mine", []string{oldest, newest, middle}},
	} {
		if got := ids(w.want(ada, http.MethodGet, "/runs?"+c.query, nil, http.StatusOK)); fmt.Sprint(got) != fmt.Sprint(c.want) {
			t.Errorf("%s lists %v, want %v", c.query, got, c.want)
		}
	}
	all := w.want(root, http.MethodGet, "/runs?scope=all", nil, http.StatusOK)
	if s := all["summary"].(map[string]any); s["total"] != 4.0 || s["users"] != 2.0 || len(ids(all)) != 4 {
		t.Errorf("all = %v", all["summary"])
	}
	page := w.want(root, http.MethodGet, "/runs?scope=all&limit=3", nil, http.StatusOK)
	rest := w.want(root, http.MethodGet, "/runs?scope=all&limit=3&cursor="+url.QueryEscape(page["next_cursor"].(string)), nil, http.StatusOK)
	if len(ids(page)) != 3 || len(ids(rest)) != 1 {
		t.Errorf("all paged %v then %v", ids(page), ids(rest))
	}
	if got := w.want(ada, http.MethodGet, "/runs?scope=all", nil, http.StatusForbidden); got["code"] != "forbidden_role" {
		t.Errorf("a non-Admin listing all = %v", got)
	}
	for _, q := range []string{"scope=team", "state=done", "q=", "pinned=yes", "dashboard_id=x", "observation_id=x", "anchored=1", "chat_id=x", "limit=0", "cursor=nope", "anchored=true&scope=all"} {
		if got := w.want(root, http.MethodGet, "/runs?"+q, nil, http.StatusBadRequest); got["code"] != "invalid_request" {
			t.Errorf("%s = %v", q, got)
		}
	}

	w.want(grace, http.MethodPost, "/runs/"+middle+"/archive", nil, http.StatusNotFound)
	w.want(ada, http.MethodPost, "/runs/"+middle+"/archive", nil, http.StatusNoContent)
	if got := ids(w.want(ada, http.MethodGet, "/runs", nil, http.StatusOK)); fmt.Sprint(got) != fmt.Sprint([]string{oldest, newest}) {
		t.Errorf("after archive = %v", got)
	}
	w.want(ada, http.MethodPost, "/runs/nope/archive", nil, http.StatusBadRequest)
}

func TestUnarchivingARunBringsItBackToTheListAndTheArchivedFilterListsOnlyArchivedRuns(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	ada, grace, root := w.user("Ada", auth.RoleEditor), w.user("Grace", auth.RoleEditor), w.superuser("Root")
	kept := w.ask(ada, "Why is checkout slow?")
	shelved := w.ask(ada, "Why is search slow?")
	w.ask(grace, "Why is cart slow?")
	chatsOf := func() []string { return chatIDs(w.want(ada, http.MethodGet, "/chats", nil, http.StatusOK)) }
	chat := w.row(shelved).ChatID.String()
	list := func(p auth.Principal, query string) map[string]any {
		return w.want(p, http.MethodGet, "/runs?"+query, nil, http.StatusOK)
	}
	total := func(body map[string]any) float64 { return body["summary"].(map[string]any)["total"].(float64) }

	w.want(ada, http.MethodPost, "/runs/"+shelved+"/archive", nil, http.StatusNoContent)
	if got := ids(list(ada, "archived=true")); fmt.Sprint(got) != fmt.Sprint([]string{shelved}) {
		t.Errorf("archived=true lists %v, want only the archived run", got)
	}
	if body := list(ada, "archived=true"); total(body) != 1 {
		t.Errorf("archived=true counts %v, want 1", body["summary"])
	}
	if got := ids(list(ada, "archived=false")); fmt.Sprint(got) != fmt.Sprint([]string{kept}) {
		t.Errorf("archived=false lists %v, want only the run that is not archived", got)
	}
	if body := list(ada, ""); total(body) != 1 {
		t.Errorf("the default list counts %v, want 1", body["summary"])
	}
	if got := ids(list(grace, "archived=true")); len(got) != 0 {
		t.Errorf("another user's archived list = %v, want none", got)
	}
	everyone := list(root, "scope=all&archived=true")
	if fmt.Sprint(ids(everyone)) != fmt.Sprint([]string{shelved}) || total(everyone) != 1 || everyone["summary"].(map[string]any)["users"] != 1.0 {
		t.Errorf("an Admin's archived list = %v", everyone)
	}
	if slices.Contains(chatsOf(), chat) {
		t.Errorf("the archived run's chat is still listed")
	}

	w.want(grace, http.MethodPost, "/runs/"+shelved+"/unarchive", nil, http.StatusNotFound)
	w.want(root, http.MethodPost, "/runs/"+shelved+"/unarchive", nil, http.StatusNotFound)
	w.want(ada, http.MethodPost, "/runs/nope/unarchive", nil, http.StatusBadRequest)
	if got := ids(list(ada, "archived=true")); len(got) != 1 {
		t.Errorf("a refused unarchive changed the archived list to %v", got)
	}

	for range 2 {
		w.want(ada, http.MethodPost, "/runs/"+shelved+"/unarchive", nil, http.StatusNoContent)
	}
	if got := ids(list(ada, "archived=true")); len(got) != 0 {
		t.Errorf("archived=true after unarchive = %v, want none", got)
	}
	if body := list(ada, ""); len(ids(body)) != 2 || total(body) != 2 {
		t.Errorf("the list after unarchive = %v, want both runs", body)
	}
	if !slices.Contains(chatsOf(), chat) {
		t.Errorf("unarchiving the run left its chat archived")
	}
	w.want(ada, http.MethodPost, "/runs/"+kept+"/unarchive", nil, http.StatusNoContent)
	w.want(ada, http.MethodGet, "/runs?archived=yes", nil, http.StatusBadRequest)
}

func TestTheRunDeskAnswersTheSameRunsAsTheAPI(t *testing.T) {
	t.Parallel()
	b := &builds{}
	w := newWorld(t, func(s *Service) { s.builds = b })
	b.w = w
	desk := NewRunDesk(w.svc, w.opts)
	ada, grace := w.user("Ada", auth.RoleEditor), w.user("Grace", auth.RoleEditor)
	prompt := "Why is checkout slow?"
	raw, err := desk.Start(t.Context(), ada, StartRequest{Prompt: &prompt})
	if err != nil || !strings.Contains(string(raw), `"state":"queued"`) {
		t.Fatalf("start = %s, %v", raw, err)
	}
	id := w.row(strings.Split(strings.Split(string(raw), `"id":"`)[1], `"`)[0]).ID
	held := w.claim(builtin)
	steps := NewSteps(w.d.DB, w.svc.logger)
	for i := range 3 {
		steps.RecordStep(t.Context(), held.Request, Step{At: time.Now(), Phase: "query", Tool: "query", Status: "ok", Message: fmt.Sprintf("step %d", i)})
	}
	run, err := desk.Run(t.Context(), id, ada, 2)
	if err != nil || !strings.Contains(string(run), `"steps_truncated":true`) || strings.Contains(string(run), "step 0") || !strings.Contains(string(run), "step 2") {
		t.Errorf("run = %s, %v", run, err)
	}
	if _, err := desk.Run(t.Context(), id, grace, 0); err == nil {
		t.Errorf("another user read the run")
	}
	if build, err := desk.Build(t.Context(), id, ada); err != nil || !strings.Contains(string(build), `"planned_panels":3`) {
		t.Errorf("build = %s, %v", build, err)
	}
	title := "Checkout"
	pin := true
	if out, err := desk.Update(t.Context(), id, ada, &title, false, &pin); err != nil || !strings.Contains(string(out), `"title":"Checkout"`) {
		t.Errorf("update = %s, %v", out, err)
	}
	if list, err := desk.List(t.Context(), ada, ListFilter{Scope: ScopeMine}, 10, ""); err != nil || !strings.Contains(string(list), `"total":1`) {
		t.Errorf("list = %s, %v", list, err)
	}
	if out, err := desk.Cancel(t.Context(), id, ada); err != nil || !strings.Contains(string(out), `"state":"canceling"`) {
		t.Errorf("cancel = %s, %v", out, err)
	}
	if _, err := w.svc.End(t.Context(), held.Row, Ending{}); err != nil {
		t.Fatal(err)
	}
	if out, err := desk.Retry(t.Context(), id, ada); err != nil || !strings.Contains(string(out), `"state":"queued"`) {
		t.Errorf("retry = %s, %v", out, err)
	}
	if _, err := desk.Retry(t.Context(), id, ada); err == nil {
		t.Errorf("a second retry was taken")
	}
	if err := desk.Archive(t.Context(), id, ada); err != nil {
		t.Errorf("archive = %v", err)
	}
	if _, err := desk.Build(t.Context(), id, grace); err == nil {
		t.Errorf("another user read the build")
	}
}

type runLimit int

func (r runLimit) For(context.Context) (config.WorkspaceSettings, error) {
	return config.WorkspaceSettings{Limits: config.WorkspaceLimits{AgentRunsPerDay: int(r)}}, nil
}

type readsOnce struct {
	calls *atomic.Int32
}

func (r readsOnce) For(context.Context) (config.WorkspaceSettings, error) {
	if r.calls.Add(1) > 1 {
		return config.WorkspaceSettings{}, errors.New("unread")
	}
	return config.WorkspaceSettings{Limits: config.WorkspaceLimits{AgentRunsPerDay: 5}}, nil
}

func TestARunFailsWhenTheDailyRunLimitCannotBeCheckedInsteadOfSlippingPastIt(t *testing.T) {
	t.Parallel()
	w := newWorldWith(t, ObservebaseOptions{}, WithSettings(readsOnce{calls: &atomic.Int32{}}), WithCatalogue(testCatalogue("claude", "haiku")))
	ada := w.user("Ada", auth.RoleViewer)
	id := w.ask(ada, "Why is search slow?")
	w.noClaim(builtin)
	got := w.get(ada, id)
	if got["state"] != "failed" || got["failure_code"] != string(FailureDailySpendUnread) || len(got["steps"].([]any)) != 0 {
		t.Errorf("a run whose run limit could not be checked = %v", got)
	}
}

func TestTheDailyRunLimitStopsTheRunPastItWithAPlainReason(t *testing.T) {
	t.Parallel()
	w := newWorldWith(t, ObservebaseOptions{}, WithSettings(runLimit(1)), WithCatalogue(testCatalogue("claude", "haiku")))
	ada := w.user("Ada", auth.RoleViewer)
	var ids []string
	for _, question := range []string{"Why is search slow?", "Why is checkout slow?", "Why is login slow?"} {
		ids = append(ids, w.ask(ada, question))
	}
	held := w.claim(builtin)
	if held.Row.ID.String() != ids[0] {
		t.Fatalf("the first claim took %s", held.Row.ID)
	}
	if _, err := w.svc.End(t.Context(), held.Row, Ending{Failure: FailureProviderError}); err != nil {
		t.Fatal(err)
	}
	w.noClaim(builtin)
	for _, id := range ids[1:] {
		got := w.get(ada, id)
		if got["state"] != "failed" || got["failure_code"] != string(FailureDailyRunLimit) || len(got["steps"].([]any)) != 0 {
			t.Errorf("a run past the daily run limit = %v", got)
		}
		if msg, _ := got["error"].(string); !strings.Contains(msg, "limit of agent runs for the day") {
			t.Errorf("the reason is %q", msg)
		}
	}
	w.svc.settings = runLimit(0)
	if got := w.get(ada, ids[0])["failure_code"]; got != string(FailureProviderError) {
		t.Errorf("a run inside the limit = %v", got)
	}
}

func TestTheBuiltInCapabilityIsReadForEachRequest(t *testing.T) {
	t.Parallel()
	var on atomic.Bool
	on.Store(true)
	w := newWorld(t, WithBuiltInAgentWhen(func(context.Context) bool { return on.Load() }))
	ada := w.user("Ada", auth.RoleEditor)
	if info := w.want(ada, http.MethodGet, "/agent", nil, http.StatusOK); info["available"] != true {
		t.Errorf("on: agent = %v", info)
	}
	on.Store(false)
	if info := w.want(ada, http.MethodGet, "/agent", nil, http.StatusOK); info["available"] != false {
		t.Errorf("off: agent = %v", info)
	}
	if got := w.want(ada, http.MethodPost, "/runs", map[string]any{"prompt": "x"}, http.StatusServiceUnavailable); got["code"] != "agent_unavailable" {
		t.Errorf("off: observebase = %v", got)
	}
	if (*Service)(nil).BuiltIn(t.Context()) {
		t.Error("a missing service offers the built-in agent")
	}
}
