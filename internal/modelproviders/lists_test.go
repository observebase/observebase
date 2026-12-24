package modelproviders

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/observebase/observebase/internal/config"
	"github.com/observebase/observebase/internal/egress/allowlist"
	"github.com/observebase/observebase/internal/llm/listing"
	"github.com/observebase/observebase/internal/llm/pricing"
	"github.com/observebase/observebase/internal/workspace"
)

type fakeLister struct {
	mu          sync.Mutex
	down        bool
	echoKey     bool
	unavailable map[string]bool
	answers     map[string][]listing.Model
	failures    map[string]string
	requested   []listing.Request
	during      map[string]func()
}

func newFakeLister() *fakeLister {
	return &fakeLister{answers: map[string][]listing.Model{}, failures: map[string]string{}, unavailable: map[string]bool{}, during: map[string]func(){}}
}

func (f *fakeLister) Available() bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	return !f.down
}

func (f *fakeLister) List(_ context.Context, req listing.Request) ([]listing.Model, error) {
	f.mu.Lock()
	f.requested = append(f.requested, req)
	key := req.Provider + "@" + req.BaseURL
	during := f.during[key]
	delete(f.during, key)
	f.mu.Unlock()
	if during != nil {
		during()
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	switch code, failed := f.failures[key]; {
	case f.echoKey:
		return nil, fmt.Errorf("%w: %s", listing.ErrUnavailable, req.APIKey)
	case f.unavailable[key]:
		return nil, listing.ErrUnavailable
	case failed:
		return nil, &listing.Failure{Code: code}
	}
	return f.answers[key], nil
}

func (f *fakeLister) calls() []listing.Request {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]listing.Request(nil), f.requested...)
}

const (
	anthropicEnv = "anthropic@"
	vllmKey      = "openai@" + vllm
)

func withLister(f *fakeLister) func(*options) {
	return func(o *options) {
		o.lister = f
		o.envList = listing.Request{Provider: "anthropic", APIKey: "env-key"}
	}
}

func claudeModels() []listing.Model {
	return []listing.Model{{ID: "claude-new", Label: "Claude New"}, {ID: "claude-sonnet-5-5", Label: "Claude Sonnet"}}
}

func modelListOfBody(t *testing.T, r reply) map[string]any {
	t.Helper()
	list, ok := r.body["model_list"].(map[string]any)
	if !ok {
		t.Fatalf("no model_list in %s", r.raw)
	}
	return list
}

func catalogueIDs(t *testing.T, e *env) []string {
	t.Helper()
	cat, err := e.svc.For(e.ctx())
	if err != nil {
		t.Fatal(err)
	}
	var ids []string
	for _, m := range cat.View().Models {
		ids = append(ids, m.ID)
	}
	return ids
}

func TestARefreshOffersEveryFetchedModelAfterTheTypedOnes(t *testing.T) {
	t.Parallel()
	lister := newFakeLister()
	lister.answers[anthropicEnv] = claudeModels()
	lister.answers[vllmKey] = []listing.Model{{ID: "llama", Label: "llama"}, {ID: "mistral", Label: "Mistral"}}
	e := newEnv(t, withLister(lister))
	id := e.add(openAICompatible("vLLM"))
	uid := uidOf(e, id)

	r := e.do(http.MethodPost, "/refresh", "")
	if r.status != http.StatusOK {
		t.Fatalf("refresh = %d %s", r.status, r.raw)
	}
	want := []string{
		"anthropic/claude-sonnet-5-5", "anthropic/claude-haiku-5-5", "anthropic/claude-new",
		uid + "/llama", uid + "/qwen", uid + "/mistral",
	}
	if got := catalogueIDs(t, e); strings.Join(got, " ") != strings.Join(want, " ") {
		t.Errorf("catalogue = %v, want %v", got, want)
	}
	cat, _ := e.svc.For(e.ctx())
	for _, m := range cat.View().Models {
		if m.ID == "anthropic/claude-sonnet-5-5" && m.Label != "Sonnet 5.5" {
			t.Errorf("a Claude model takes its short name over the fetched label, got %q", m.Label)
		}
		if m.ID == "anthropic/claude-new" && m.Label != "Claude New" {
			t.Errorf("a model with no short name keeps its fetched label, got %q", m.Label)
		}
	}
	environment, _ := r.body["environment"].(map[string]any)
	if got := environment["model_list"].(map[string]any)["fetched_at"]; got == nil {
		t.Errorf("the environment provider has no fetch time: %s", r.raw)
	}
	var sawEnv, sawRecord bool
	for _, req := range lister.calls() {
		switch {
		case req.Provider == "anthropic" && req.APIKey == "env-key" && req.BaseURL == "":
			sawEnv = true
		case req.Provider == "openai" && req.BaseURL == vllm && req.APIKey == leakyKey:
			sawRecord = true
		}
	}
	if !sawEnv || !sawRecord {
		t.Errorf("requests = %+v", lister.calls())
	}
	for _, body := range e.seen {
		if strings.Contains(body, leakyKey) || strings.Contains(body, "env-key") {
			t.Errorf("a response carries a key: %s", body)
		}
	}
}

func TestAFailedFetchKeepsTheLastListAndShowsTheError(t *testing.T) {
	t.Parallel()
	lister := newFakeLister()
	lister.answers[anthropicEnv] = claudeModels()
	e := newEnv(t, withLister(lister))
	e.do(http.MethodPost, "/refresh", "")
	before := catalogueIDs(t, e)

	lister.failures[anthropicEnv] = listing.FailureUnauthorized
	r := e.do(http.MethodPost, "/refresh", "")
	environment, _ := r.body["environment"].(map[string]any)
	list := environment["model_list"].(map[string]any)
	problem, _ := list["error"].(map[string]any)
	if problem["code"] != listing.FailureUnauthorized || problem["message"] != "the provider refused the key" {
		t.Errorf("error = %v", list["error"])
	}
	if list["fetched_at"] == nil || len(list["models"].([]any)) != 2 {
		t.Errorf("the last list is gone: %v", list)
	}
	if after := catalogueIDs(t, e); strings.Join(after, " ") != strings.Join(before, " ") {
		t.Errorf("catalogue changed from %v to %v", before, after)
	}

	delete(lister.failures, anthropicEnv)
	r = e.do(http.MethodPost, "/refresh", "")
	environment, _ = r.body["environment"].(map[string]any)
	if environment["model_list"].(map[string]any)["error"] != nil {
		t.Errorf("a good fetch keeps the old error: %s", r.raw)
	}
}

func TestARefreshNeedsAListeningAgent(t *testing.T) {
	t.Parallel()
	lister := newFakeLister()
	lister.down = true
	e := newEnv(t, withLister(lister))
	e.problem(e.do(http.MethodPost, "/refresh", ""), http.StatusServiceUnavailable, "agent_unavailable")
	e.add(openAICompatible("vLLM"))
	if n := len(lister.calls()); n != 0 {
		t.Errorf("%d requests went out with no agent listening", n)
	}
	plain := newEnv(t)
	plain.problem(plain.do(http.MethodPost, "/refresh", ""), http.StatusServiceUnavailable, "agent_unavailable")
}

func TestOnlyAnAdminRefreshesOrHidesModels(t *testing.T) {
	t.Parallel()
	e := newEnv(t, withLister(newFakeLister()))
	e.caller = e.editor
	if r := e.do(http.MethodPost, "/refresh", ""); r.status != http.StatusForbidden {
		t.Errorf("refresh as an Editor = %d %s", r.status, r.raw)
	}
	if r := e.do(http.MethodPut, "/"+EnvironmentKey+"/hidden-models", `{"models":["claude-new"]}`); r.status != http.StatusForbidden {
		t.Errorf("hide as an Editor = %d %s", r.status, r.raw)
	}
}

func TestSavingAProviderFetchesItsModelsWhenTheAddressOrKeyChanged(t *testing.T) {
	t.Parallel()
	lister := newFakeLister()
	lister.answers[vllmKey] = []listing.Model{{ID: "mistral", Label: "Mistral"}}
	e := newEnv(t, withLister(lister))

	created := e.do(http.MethodPost, "", `{"kind":"openai_compatible","label":"vLLM","base_url":"`+vllm+`","api_key":"`+leakyKey+`"}`)
	if created.status != http.StatusCreated {
		t.Fatalf("a provider with no typed models = %d %s", created.status, created.raw)
	}
	list := modelListOfBody(t, created)
	if models := list["models"].([]any); len(models) != 1 || models[0].(map[string]any)["label"] != "Mistral" || list["fetched_at"] == nil {
		t.Errorf("created list = %v", list)
	}
	if n := len(lister.calls()); n != 1 {
		t.Fatalf("%d requests after the save", n)
	}
	id := created.body["id"].(string)

	e.do(http.MethodPatch, "/"+id, `{"label":"Local vLLM"}`)
	if n := len(lister.calls()); n != 1 {
		t.Errorf("a label change fetched again: %d requests", n)
	}
	e.do(http.MethodPatch, "/"+id, `{"api_key":"`+leakyKey+`-2"}`)
	if calls := lister.calls(); len(calls) != 2 || calls[1].APIKey != leakyKey+"-2" {
		t.Errorf("a new key did not fetch with it: %+v", calls)
	}
	e.do(http.MethodPatch, "/"+id, `{"base_url":"`+vllm+`"}`)
	if n := len(lister.calls()); n != 2 {
		t.Errorf("the same address fetched again: %d requests", n)
	}
}

func TestAFetchFailureOnSaveIsShownAndDoesNotRefuseTheSave(t *testing.T) {
	t.Parallel()
	lister := newFakeLister()
	lister.failures[vllmKey] = listing.FailureUnreachable
	e := newEnv(t, withLister(lister))
	created := e.do(http.MethodPost, "", openAICompatible("vLLM"))
	if created.status != http.StatusCreated {
		t.Fatalf("create = %d %s", created.status, created.raw)
	}
	problem, _ := modelListOfBody(t, created)["error"].(map[string]any)
	if problem["code"] != listing.FailureUnreachable {
		t.Errorf("error = %v", problem)
	}
}

func TestTheListCallFollowsTheAddressChecks(t *testing.T) {
	t.Parallel()
	for name, tc := range map[string]struct {
		change func(*testing.T, *env)
		want   string
	}{
		"a host that left the allowlist": {func(t *testing.T, e *env) { e.d.Exec(t, `DELETE FROM outbound_domains`) }, listing.FailureRefused},
		"an address that is refused now": {func(t *testing.T, e *env) {
			e.d.Exec(t, `UPDATE model_providers SET base_url = 'http://169.254.169.254/v1'`)
		}, listing.FailureRefused},
		"a key the install key cannot open": {func(_ *testing.T, e *env) { e.svc.key = otherKey }, listing.FailureKey},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			lister := newFakeLister()
			e := newEnv(t, withLister(lister))
			e.add(openAICompatible("vLLM"))
			before := len(lister.calls())
			tc.change(t, e)
			r := e.do(http.MethodPost, "/refresh", "")
			var failure string
			for _, p := range r.body["providers"].([]any) {
				if problem, ok := p.(map[string]any)["model_list"].(map[string]any)["error"].(map[string]any); ok {
					failure, _ = problem["code"].(string)
				}
			}
			if failure != tc.want {
				t.Errorf("error code = %q, want %q: %s", failure, tc.want, r.raw)
			}
			for _, req := range lister.calls()[before:] {
				if req.Provider == "openai" {
					t.Errorf("a provider that cannot be called was called: %+v", req)
				}
			}
		})
	}
	t.Run("a numeric address under a locked allowlist", func(t *testing.T) {
		t.Parallel()
		lister := newFakeLister()
		e := newEnv(t, withLister(lister), func(o *options) { o.lock = allowlist.Lock{Locked: true} })
		insertRow(t, e, "http://10.0.0.5:8000/v1")
		r := e.do(http.MethodPost, "/refresh", "")
		providers := r.body["providers"].([]any)
		problem, _ := providers[0].(map[string]any)["model_list"].(map[string]any)["error"].(map[string]any)
		if problem["code"] != listing.FailureRefused {
			t.Errorf("error = %v", problem)
		}
	})
}

func TestAnAdminHidesAndShowsFetchedModels(t *testing.T) {
	t.Parallel()
	lister := newFakeLister()
	lister.answers[anthropicEnv] = claudeModels()
	lister.answers[vllmKey] = []listing.Model{{ID: "mistral", Label: "Mistral"}, {ID: "llama", Label: "llama"}}
	e := newEnv(t, withLister(lister))
	id := e.add(openAICompatible("vLLM"))
	uid := uidOf(e, id)
	e.do(http.MethodPost, "/refresh", "")

	r := e.do(http.MethodPut, "/"+EnvironmentKey+"/hidden-models", `{"models":["claude-new","claude-sonnet-5-5"]}`)
	if r.status != http.StatusOK {
		t.Fatalf("hide = %d %s", r.status, r.raw)
	}
	hidden := map[string]bool{}
	for _, m := range r.body["environment"].(map[string]any)["model_list"].(map[string]any)["models"].([]any) {
		entry := m.(map[string]any)
		hidden[entry["id"].(string)] = entry["hidden"].(bool)
	}
	if !hidden["claude-new"] || !hidden["claude-sonnet-5-5"] {
		t.Errorf("hidden = %v", hidden)
	}
	for _, id := range catalogueIDs(t, e) {
		if id == "anthropic/claude-new" {
			t.Error("a hidden model is offered")
		}
	}
	if ids := strings.Join(catalogueIDs(t, e), " "); !strings.Contains(ids, "anthropic/claude-sonnet-5-5") {
		t.Errorf("a typed model is hidden with the fetched one: %s", ids)
	}

	e.do(http.MethodPut, "/"+id+"/hidden-models", `{"models":["mistral"]}`)
	if ids := strings.Join(catalogueIDs(t, e), " "); strings.Contains(ids, uid+"/mistral") || !strings.Contains(ids, uid+"/llama") {
		t.Errorf("catalogue = %s", ids)
	}
	e.do(http.MethodPost, "/refresh", "")
	if ids := strings.Join(catalogueIDs(t, e), " "); strings.Contains(ids, uid+"/mistral") {
		t.Errorf("a refresh showed a hidden model again: %s", ids)
	}

	e.do(http.MethodPut, "/"+id+"/hidden-models", `{"models":[]}`)
	if ids := strings.Join(catalogueIDs(t, e), " "); !strings.Contains(ids, uid+"/mistral") {
		t.Errorf("a shown model is not offered: %s", ids)
	}
}

func TestHidingAModelThatAChatNamesIsRefused(t *testing.T) {
	t.Parallel()
	lister := newFakeLister()
	lister.answers[vllmKey] = []listing.Model{{ID: "mistral", Label: "Mistral"}}
	e := newEnv(t, withLister(lister))
	id := e.add(openAICompatible("vLLM"))
	uid := uidOf(e, id)
	chat := e.oneID(`INSERT INTO conversations (workspace_id, subject_kind, visibility, owner_kind, owner_id) VALUES ($1, 'home', 'private', 'user', $2) RETURNING id`, serverWS.ID, e.admin.ID)
	e.d.Exec(t, `INSERT INTO messages (workspace_id, conversation_id, state, author_kind, author_id, author_name, body, refs, model) SELECT $1, $2, 'queued', 'user', owner_id, 'Ada', 'why', '{"run_kind":"ask"}', $3 FROM conversations WHERE id = $2`, serverWS.ID, chat, StoredModel(uid, "mistral"))

	e.problem(e.do(http.MethodPut, "/"+id+"/hidden-models", `{"models":["mistral"]}`), http.StatusConflict, "provider_in_use")
	if r := e.do(http.MethodPut, "/"+id+"/hidden-models", `{"models":["qwen-unnamed"]}`); r.status != http.StatusOK {
		t.Errorf("hiding a model nothing names = %d %s", r.status, r.raw)
	}
}

func TestHidingModelsChecksItsInput(t *testing.T) {
	t.Parallel()
	e := newEnv(t, withLister(newFakeLister()))
	id := e.add(openAICompatible("vLLM"))
	e.problem(e.do(http.MethodPut, "/"+id+"/hidden-models", `{}`), http.StatusBadRequest, "invalid_request")
	e.problem(e.do(http.MethodPut, "/"+id+"/hidden-models", `{"models":["a b"]}`), http.StatusUnprocessableEntity, "invalid_model_provider")
	e.problem(e.do(http.MethodPut, "/"+id+"/hidden-models", `{"models":["`+strings.Repeat("m", 101)+`"]}`), http.StatusUnprocessableEntity, "invalid_model_provider")
	e.problem(e.do(http.MethodPut, "/00000000-0000-4000-8000-000000000000/hidden-models", `{"models":[]}`), http.StatusNotFound, "not_found")
	e.problem(e.do(http.MethodPut, "/nonsense/hidden-models", `{"models":[]}`), http.StatusNotFound, "not_found")
	none := newEnv(t, func(o *options) { o.env.Provider = "" })
	none.problem(none.do(http.MethodPut, "/"+EnvironmentKey+"/hidden-models", `{"models":[]}`), http.StatusNotFound, "not_found")
}

func TestRemovingAProviderRemovesItsList(t *testing.T) {
	t.Parallel()
	lister := newFakeLister()
	lister.answers[vllmKey] = []listing.Model{{ID: "mistral", Label: "Mistral"}}
	e := newEnv(t, withLister(lister))
	id := e.add(openAICompatible("vLLM"))
	if n := e.oneID(`SELECT count(*)::text FROM model_providers WHERE uid = $1 AND listed_at IS NOT NULL`, uidOf(e, id)); n != "1" {
		t.Fatalf("lists before = %s", n)
	}
	if r := e.do(http.MethodDelete, "/"+id, ""); r.status != http.StatusNoContent {
		t.Fatalf("remove = %d %s", r.status, r.raw)
	}
	if n := e.oneID(`SELECT count(*)::text FROM model_providers`); n != "0" {
		t.Errorf("lists after = %s", n)
	}
}

func TestTheListsOfOneWorkspaceAreInvisibleInAnother(t *testing.T) {
	t.Parallel()
	lister := newFakeLister()
	lister.answers[anthropicEnv] = claudeModels()
	e := newEnv(t, withLister(lister))
	e.do(http.MethodPost, "/refresh", "")
	cat, err := e.svc.For(e.inWorkspace(uuid.New(), "other"))
	if err != nil {
		t.Fatal(err)
	}
	for _, m := range cat.View().Models {
		if m.Model == "claude-new" {
			t.Errorf("the other workspace offers %s", m.ID)
		}
	}
}

func TestTheRefreshLoopWaitsForTheAgentThenFetchesEveryInterval(t *testing.T) {
	t.Parallel()
	lister := newFakeLister()
	lister.down = true
	lister.answers[anthropicEnv] = claudeModels()
	e := newEnv(t, withLister(lister))
	ctx, cancel := context.WithCancel(e.ctx())
	done := make(chan struct{})
	go func() {
		e.svc.RunLists(ctx, workspace.NewServed(serverWS), 20*time.Millisecond)
		close(done)
	}()
	time.Sleep(50 * time.Millisecond)
	if n := len(lister.calls()); n != 0 {
		t.Fatalf("%d requests before an agent listened", n)
	}
	lister.mu.Lock()
	lister.down = false
	lister.mu.Unlock()
	deadline := time.Now().Add(10 * time.Second)
	for len(lister.calls()) < 2 && time.Now().Before(deadline) {
		time.Sleep(10 * time.Millisecond)
	}
	cancel()
	<-done
	if n := len(lister.calls()); n < 2 {
		t.Fatalf("%d requests; want the first and one more interval", n)
	}
	if list, err := e.svc.listFor(e.ctx(), EnvironmentKey); err != nil || len(list.Models) != 2 {
		t.Errorf("stored list = %+v %v", list, err)
	}
}

func TestAWorkspaceServedAfterTheLoopStartedIsFetchedAtOnce(t *testing.T) {
	t.Parallel()
	lister := newFakeLister()
	lister.answers[anthropicEnv] = claudeModels()
	e := newEnv(t, withLister(lister))
	served := workspace.NewServed()
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() {
		e.svc.RunLists(ctx, served, time.Hour)
		close(done)
	}()
	time.Sleep(50 * time.Millisecond)
	if n := len(lister.calls()); n != 0 {
		t.Fatalf("%d requests with no workspace served", n)
	}
	served.Serve(serverWS, "default")
	deadline := time.Now().Add(10 * time.Second)
	for len(listedIDs(t, e, EnvironmentKey)) == 0 && time.Now().Before(deadline) {
		time.Sleep(10 * time.Millisecond)
	}
	cancel()
	<-done
	if got := listedIDs(t, e, EnvironmentKey); len(got) == 0 {
		t.Error("a workspace admitted at runtime was not fetched before the next interval")
	}
}

func TestARefreshThatFailsToReachTheAgentStoresNothing(t *testing.T) {
	t.Parallel()
	lister := newFakeLister()
	lister.down = true
	e := newEnv(t, withLister(lister))
	if err := e.svc.Refresh(e.ctx()); !errors.Is(err, listing.ErrUnavailable) {
		t.Errorf("err = %v", err)
	}
	if n := e.oneID(`SELECT ((SELECT count(*) FROM model_providers WHERE listed_at IS NOT NULL OR list_failure IS NOT NULL) + (SELECT count(*) FROM workspace_settings WHERE key = 'model_list.environment'))::text`); n != "0" {
		t.Errorf("%s lists stored", n)
	}
}

func listedIDs(t *testing.T, e *env, key string) []string {
	t.Helper()
	list, err := e.svc.listFor(e.ctx(), key)
	if err != nil {
		t.Fatal(err)
	}
	var ids []string
	for _, m := range list.Models {
		ids = append(ids, m.ID)
	}
	return ids
}

func TestAnEmptyAnswerIsAFailureThatKeepsTheLastList(t *testing.T) {
	t.Parallel()
	lister := newFakeLister()
	lister.answers[anthropicEnv] = claudeModels()
	e := newEnv(t, withLister(lister))
	e.do(http.MethodPost, "/refresh", "")

	lister.answers[anthropicEnv] = []listing.Model{}
	r := e.do(http.MethodPost, "/refresh", "")
	list := r.body["environment"].(map[string]any)["model_list"].(map[string]any)
	problem, _ := list["error"].(map[string]any)
	if problem["code"] != listing.FailureEmpty {
		t.Errorf("error = %v", list["error"])
	}
	if got := listedIDs(t, e, EnvironmentKey); strings.Join(got, " ") != "claude-new claude-sonnet-5-5" {
		t.Errorf("list = %v", got)
	}
}

func TestARefreshKeepsTheModelsThatSomethingStillNames(t *testing.T) {
	t.Parallel()
	lister := newFakeLister()
	lister.answers[anthropicEnv] = claudeModels()
	lister.answers[vllmKey] = []listing.Model{{ID: "llama", Label: "llama"}, {ID: "mistral", Label: "Mistral"}}
	e := newEnv(t, withLister(lister))
	id := e.add(openAICompatible("vLLM"))
	uid := uidOf(e, id)
	e.do(http.MethodPost, "/refresh", "")
	chat := e.oneID(`INSERT INTO conversations (workspace_id, subject_kind, visibility, owner_kind, owner_id) VALUES ($1, 'home', 'private', 'user', $2) RETURNING id`, serverWS.ID, e.admin.ID)
	other := e.oneID(`INSERT INTO conversations (workspace_id, subject_kind, visibility, owner_kind, owner_id) VALUES ($1, 'home', 'private', 'user', $2) RETURNING id`, serverWS.ID, e.admin.ID)
	e.d.Exec(t, `INSERT INTO messages (workspace_id, conversation_id, state, author_kind, author_id, author_name, body, refs, model) SELECT $1, $2, 'queued', 'user', owner_id, 'Ada', 'why', '{"run_kind":"ask"}', $3 FROM conversations WHERE id = $2`, serverWS.ID, chat, StoredModel(uid, "mistral"))
	e.d.Exec(t, `INSERT INTO messages (workspace_id, conversation_id, state, author_kind, author_id, author_name, body, refs, model) SELECT $1, $2, 'queued', 'user', owner_id, 'Ada', 'why', '{"run_kind":"ask"}', 'claude-new' FROM conversations WHERE id = $2`, serverWS.ID, other)

	lister.answers[anthropicEnv] = []listing.Model{{ID: "claude-sonnet-5-5", Label: "Claude Sonnet"}}
	lister.answers[vllmKey] = []listing.Model{{ID: "llama", Label: "llama"}}
	e.do(http.MethodPost, "/refresh", "")
	if got := listedIDs(t, e, uid); strings.Join(got, " ") != "llama mistral" {
		t.Errorf("record list = %v", got)
	}
	if got := listedIDs(t, e, EnvironmentKey); strings.Join(got, " ") != "claude-sonnet-5-5 claude-new" {
		t.Errorf("environment list = %v", got)
	}
	offered := strings.Join(catalogueIDs(t, e), " ")
	if !strings.Contains(offered, "anthropic/claude-new") || !strings.Contains(offered, uid+"/mistral") {
		t.Errorf("a model something names is not offered: %s", offered)
	}

	e.d.Exec(t, `DELETE FROM messages WHERE state = 'queued'`)
	e.do(http.MethodPost, "/refresh", "")
	if got := listedIDs(t, e, uid); strings.Join(got, " ") != "llama" {
		t.Errorf("record list once nothing names mistral = %v", got)
	}
	if got := listedIDs(t, e, EnvironmentKey); strings.Join(got, " ") != "claude-sonnet-5-5" {
		t.Errorf("environment list once nothing names claude-new = %v", got)
	}
	if offered := strings.Join(catalogueIDs(t, e), " "); strings.Contains(offered, "claude-new") || strings.Contains(offered, uid+"/mistral") {
		t.Errorf("a dropped model is still offered: %s", offered)
	}
}

func TestAChangedKeyOrAddressClearsTheOldListButKeepsWhatWasHidden(t *testing.T) {
	t.Parallel()
	lister := newFakeLister()
	lister.answers[vllmKey] = []listing.Model{{ID: "mistral", Label: "Mistral"}, {ID: "llama", Label: "llama"}}
	e := newEnv(t, withLister(lister))
	id := e.add(openAICompatible("vLLM"))
	uid := uidOf(e, id)
	e.do(http.MethodPut, "/"+id+"/hidden-models", `{"models":["mistral"]}`)

	lister.down = true
	r := e.do(http.MethodPatch, "/"+id, `{"api_key":"`+leakyKey+`-2"}`)
	list := modelListOfBody(t, r)
	if len(list["models"].([]any)) != 0 || list["fetched_at"] != nil {
		t.Errorf("the old list stays after a new key: %v", list)
	}
	if hidden := e.oneID(`SELECT array_to_string(hidden_models, ',') FROM model_providers WHERE uid = $1`, uid); hidden != "mistral" {
		t.Errorf("hidden = %q", hidden)
	}
	if got := strings.Join(catalogueIDs(t, e), " "); strings.Contains(got, uid+"/mistral") || !strings.Contains(got, uid+"/qwen") {
		t.Errorf("a record with a cleared list offers %s", got)
	}

	lister.down = false
	lister.failures[vllmKey] = listing.FailureUnreachable
	r = e.do(http.MethodPatch, "/"+id, `{"api_key":"`+leakyKey+`-3"}`)
	list = modelListOfBody(t, r)
	if problem, _ := list["error"].(map[string]any); problem["code"] != listing.FailureUnreachable || len(list["models"].([]any)) != 0 {
		t.Errorf("list after a failed fetch = %v", list)
	}
	if got := strings.Join(catalogueIDs(t, e), " "); strings.Contains(got, uid+"/mistral") {
		t.Errorf("catalogue = %s", got)
	}
}

func TestAFetchThatFinishesAfterTheProviderWasRemovedStoresNothing(t *testing.T) {
	t.Parallel()
	lister := newFakeLister()
	lister.answers[vllmKey] = []listing.Model{{ID: "mistral", Label: "Mistral"}}
	e := newEnv(t, withLister(lister))
	id := e.add(openAICompatible("vLLM"))
	uid := uidOf(e, id)

	lister.during[vllmKey] = func() {
		if r := e.do(http.MethodDelete, "/"+id, ""); r.status != http.StatusNoContent {
			t.Errorf("remove = %d %s", r.status, r.raw)
		}
	}
	_ = e.svc.Refresh(e.ctx())
	if n := e.oneID(`SELECT count(*)::text FROM model_providers WHERE uid = $1`, uid); n != "0" {
		t.Errorf("%s list rows of a removed provider", n)
	}
}

func TestAFetchThatStartedBeforeTheAddressOrKeyChangedIsDiscarded(t *testing.T) {
	t.Parallel()
	for name, change := range map[string]string{
		"address": `UPDATE model_providers SET base_url = 'http://other.example.com:8000/v1'`,
		"key":     `UPDATE model_providers SET key_ciphertext = '\x0102'`,
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			lister := newFakeLister()
			lister.answers[vllmKey] = []listing.Model{{ID: "mistral", Label: "Mistral"}}
			e := newEnv(t, withLister(lister))
			id := e.add(openAICompatible("vLLM"))
			uid := uidOf(e, id)

			lister.answers[vllmKey] = []listing.Model{{ID: "from-the-old-address", Label: "x"}}
			lister.during[vllmKey] = func() { e.d.Exec(t, change) }
			_ = e.svc.Refresh(e.ctx())
			if got := listedIDs(t, e, uid); strings.Join(got, " ") != "mistral" {
				t.Errorf("list = %v, want the one stored before the change", got)
			}
		})
	}
}

type fixedLimits struct {
	mu  sync.Mutex
	run float64
}

func (f *fixedLimits) For(context.Context) (config.WorkspaceSettings, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return config.WorkspaceSettings{AgentRunMaxCostUSD: f.run}, nil
}

func (f *fixedLimits) set(run float64) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.run = run
}

func TestACostLimitKeepsUnpricedFetchedModelsOutOfTheCatalogue(t *testing.T) {
	t.Parallel()
	lister := newFakeLister()
	lister.answers[anthropicEnv] = []listing.Model{{ID: "claude-haiku-5-5", Label: "Haiku"}, {ID: "claude-unpriced", Label: "Unpriced"}}
	lister.answers[vllmKey] = []listing.Model{{ID: "mistral", Label: "Mistral"}}
	limits := &fixedLimits{}
	e := newEnv(t, withLister(lister), func(o *options) {
		o.limits = limits
		o.env.Prices = pricing.Default()
		o.prices = pricing.Default()
	})
	id := e.add(openAICompatible("vLLM"))
	uid := uidOf(e, id)
	e.do(http.MethodPost, "/refresh", "")
	if got := strings.Join(catalogueIDs(t, e), " "); !strings.Contains(got, "anthropic/claude-unpriced") || !strings.Contains(got, uid+"/mistral") {
		t.Fatalf("without a limit = %s", got)
	}

	limits.set(1)
	got := strings.Join(catalogueIDs(t, e), " ")
	for _, gone := range []string{"anthropic/claude-unpriced", uid + "/mistral"} {
		if strings.Contains(got, gone) {
			t.Errorf("under a limit %s is offered: %s", gone, got)
		}
	}
	for _, kept := range []string{"anthropic/claude-sonnet-5-5", "anthropic/claude-haiku-5-5", uid + "/llama"} {
		if !strings.Contains(got, kept) {
			t.Errorf("under a limit %s is not offered: %s", kept, got)
		}
	}
	r := e.do(http.MethodGet, "", "")
	for _, m := range r.body["environment"].(map[string]any)["models"].([]any) {
		if m.(map[string]any)["model"] == "claude-unpriced" {
			t.Error("the settings page lists an unpriced model that cannot run")
		}
	}
}

func TestARefreshThatLosesTheAgentHalfwayKeepsWhatItStored(t *testing.T) {
	t.Parallel()
	lister := newFakeLister()
	lister.answers[anthropicEnv] = claudeModels()
	lister.answers[vllmKey] = []listing.Model{{ID: "mistral", Label: "Mistral"}}
	e := newEnv(t, withLister(lister))
	id := e.add(openAICompatible("vLLM"))
	uid := uidOf(e, id)

	lister.answers[vllmKey] = []listing.Model{{ID: "newer", Label: "Newer"}}
	lister.unavailable[vllmKey] = true
	r := e.do(http.MethodPost, "/refresh", "")
	e.problem(r, http.StatusServiceUnavailable, "agent_unavailable")
	if got := listedIDs(t, e, EnvironmentKey); strings.Join(got, " ") != "claude-new claude-sonnet-5-5" {
		t.Errorf("a provider the agent could still list = %v", got)
	}
	if got := listedIDs(t, e, uid); strings.Join(got, " ") != "mistral" {
		t.Errorf("the provider that lost the agent changed to %v", got)
	}
}

func TestTheRefreshLoopRetriesAfterAMinuteWhenAnAnswerWasLostThenGivesUp(t *testing.T) {
	t.Parallel()
	lister := newFakeLister()
	lister.answers[anthropicEnv] = claudeModels()
	lister.unavailable[anthropicEnv] = true
	e := newEnv(t, withLister(lister))
	e.svc.retryEvery = 5 * time.Millisecond
	ctx, cancel := context.WithCancel(e.ctx())
	done := make(chan struct{})
	go func() {
		e.svc.RunLists(ctx, workspace.NewServed(serverWS), time.Hour)
		close(done)
	}()
	deadline := time.Now().Add(10 * time.Second)
	for len(lister.calls()) < maxListRetries+1 && time.Now().Before(deadline) {
		time.Sleep(5 * time.Millisecond)
	}
	time.Sleep(100 * time.Millisecond)
	calls := len(lister.calls())
	cancel()
	<-done
	if calls != maxListRetries+1 {
		t.Errorf("%d attempts, want the first and %d retries", calls, maxListRetries)
	}
}

func TestTheRefreshLoopRetriesAfterATimeoutAndStopsOnceItWorks(t *testing.T) {
	t.Parallel()
	lister := newFakeLister()
	lister.failures[anthropicEnv] = listing.FailureTimeout
	e := newEnv(t, withLister(lister))
	e.svc.retryEvery = 5 * time.Millisecond
	ctx, cancel := context.WithCancel(e.ctx())
	done := make(chan struct{})
	go func() {
		e.svc.RunLists(ctx, workspace.NewServed(serverWS), time.Hour)
		close(done)
	}()
	deadline := time.Now().Add(10 * time.Second)
	for len(lister.calls()) < 3 && time.Now().Before(deadline) {
		time.Sleep(5 * time.Millisecond)
	}
	lister.mu.Lock()
	delete(lister.failures, anthropicEnv)
	lister.answers[anthropicEnv] = claudeModels()
	lister.mu.Unlock()
	for len(listedIDs(t, e, EnvironmentKey)) == 0 && time.Now().Before(deadline) {
		time.Sleep(5 * time.Millisecond)
	}
	settled := len(lister.calls())
	time.Sleep(100 * time.Millisecond)
	after := len(lister.calls())
	cancel()
	<-done
	if after > settled+1 {
		t.Errorf("%d more attempts after a good answer", after-settled)
	}
}

func TestTwoRefreshesSavingOneProvidersListAtOnceNeitherAbort(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	id := e.add(openAICompatible("vLLM"))
	row, err := e.svc.db.Queries().GetModelProviderByUID(e.ctx(), uidOf(e, id))
	if err != nil {
		t.Fatal(err)
	}
	target := e.svc.recordTarget(e.ctx(), row)
	models := []listing.Model{{ID: "mistral", Label: "Mistral"}}
	errs := make(chan error, 64)
	var wg sync.WaitGroup
	for range 8 {
		wg.Go(func() {
			for range 8 {
				if err := e.svc.saveList(e.ctx(), target, models, ""); err != nil {
					errs <- err
				}
			}
		})
	}
	wg.Wait()
	close(errs)
	for err := range errs {
		t.Errorf("a concurrent save failed: %v", err)
	}
	if list, err := e.svc.listFor(e.ctx(), row.Uid); err != nil || len(list.Models) != 1 {
		t.Errorf("the saved list is %+v, %v", list, err)
	}
}
