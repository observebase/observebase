package revisions

import (
	"net/http"
	"strings"
	"testing"

	"github.com/observebase/observebase/internal/auth"
	"github.com/observebase/observebase/internal/llm/catalogue"
	"github.com/observebase/observebase/internal/llm/pricing"
)

func choiceOfRun(t *testing.T, view map[string]any) [2]any {
	t.Helper()
	return [2]any{view["model"], view["effort"]}
}

func TestARunWithNoChoiceRecordsTheDefaultModelAndEffort(t *testing.T) {
	t.Parallel()
	w := newWorld(t, WithCatalogue(testCatalogue("claude", "haiku")))
	ada := w.user("Ada", auth.RoleEditor)

	question := w.start(ada, map[string]any{"prompt": "Why is checkout slow?"})
	if got := choiceOfRun(t, question); got != [2]any{"claude", "medium"} {
		t.Errorf("an ask records %v", got)
	}
	investigation := w.start(ada, map[string]any{"prompt": "Why is search slow?", "kind": "investigate"})
	if got := choiceOfRun(t, investigation); got != [2]any{"claude", "high"} {
		t.Errorf("an investigation records %v", got)
	}
	held := w.claim(builtin)
	if held.Request.Model != "claude" || held.Request.Effort != "medium" {
		t.Errorf("the claim carries %q %q", held.Request.Model, held.Request.Effort)
	}
}

func TestAChosenModelAndEffortAreRecordedAndClaimed(t *testing.T) {
	t.Parallel()
	w := newWorld(t, WithCatalogue(testCatalogue("claude", "haiku")))
	ada := w.user("Ada", auth.RoleEditor)

	for _, model := range []string{"haiku", "anthropic/haiku"} {
		id := w.start(ada, map[string]any{"prompt": "Why is checkout slow?", "model": model, "effort": " Low "})["id"].(string)
		if got := choiceOfRun(t, w.get(ada, id)); got != [2]any{"haiku", "low"} {
			t.Errorf("%s recorded %v", model, got)
		}
		held := w.claim(builtin)
		if held.Request.Model != "haiku" || held.Request.Effort != "low" || held.Row.Effort.String != "low" {
			t.Errorf("%s claimed %q %q", model, held.Request.Model, held.Request.Effort)
		}
		if _, err := w.svc.End(t.Context(), held.Row, Ending{Failure: FailureProviderError, Usage: &Usage{Provider: "anthropic", Model: "haiku", Effort: "low", ModelCalls: 1}}); err != nil {
			t.Fatal(err)
		}
		if usage := w.get(ada, id)["usage"].(map[string]any); usage["effort"] != "low" || usage["model"] != "haiku" {
			t.Errorf("usage = %v", usage)
		}
	}

	effortOnly := w.start(ada, map[string]any{"prompt": "Why is search slow?", "effort": "max"})
	if got := choiceOfRun(t, effortOnly); got != [2]any{"claude", "max"} {
		t.Errorf("an effort alone records %v", got)
	}
}

func TestAModelOrEffortOutsideTheCatalogueIsRefusedWithAPlainReason(t *testing.T) {
	t.Parallel()
	w := newWorld(t, WithCatalogue(testCatalogue("claude", "haiku")))
	ada := w.user("Ada", auth.RoleEditor)

	model := w.want(ada, http.MethodPost, "/runs", map[string]any{"prompt": "x", "model": "gpt-9"}, http.StatusBadRequest)
	if model["code"] != CodeModelNotAllowed || model["error"] != "model is not one the agent may run on; pick one of anthropic/claude, anthropic/haiku" {
		t.Errorf("an unlisted model = %v", model)
	}
	effort := w.want(ada, http.MethodPost, "/runs", map[string]any{"prompt": "x", "model": "haiku", "effort": "none"}, http.StatusBadRequest)
	if effort["code"] != CodeEffortNotAllowed || effort["error"] != "effort is not one the model takes; anthropic/haiku takes low, medium, high, xhigh, max" {
		t.Errorf("an unsupported effort = %v", effort)
	}
	if code, _ := w.do(ada, http.MethodGet, "/runs", nil); code != http.StatusOK {
		t.Fatal(code)
	}
	w.noClaim(builtin)
}

func TestAnEffortOrModelIsRefusedOnEveryRouteThatStartsARun(t *testing.T) {
	t.Parallel()
	w := newWorld(t, WithCatalogue(testCatalogue("claude")))
	ada := w.user("Ada", auth.RoleEditor)
	id := w.start(ada, map[string]any{"prompt": "Why is checkout slow?"})["id"].(string)
	chat := w.get(ada, id)["chat_id"].(string)

	queue := "/chats/" + chat + "/queued-turn"
	if got := w.want(ada, http.MethodPut, queue, map[string]any{"prompt": "then", "effort": "none"}, http.StatusBadRequest); got["code"] != CodeEffortNotAllowed {
		t.Errorf("a queued turn with a bad effort = %v", got)
	}
	if got := w.want(ada, http.MethodPut, queue, map[string]any{"prompt": "then", "model": "gpt-9"}, http.StatusBadRequest); got["code"] != CodeModelNotAllowed {
		t.Errorf("a queued turn with a bad model = %v", got)
	}
	w.failWith(id, FailureProviderError)
	rerun := "/runs/" + id + "/rerun"
	if got := w.want(ada, http.MethodPost, rerun, map[string]any{"effort": "none"}, http.StatusBadRequest); got["code"] != CodeEffortNotAllowed {
		t.Errorf("a rerun with a bad effort = %v", got)
	}
	if got := w.want(ada, http.MethodPost, rerun, map[string]any{"model": "gpt-9"}, http.StatusBadRequest); got["code"] != CodeModelNotAllowed {
		t.Errorf("a rerun with a bad model = %v", got)
	}
}

func TestARetryAndARerunKeepTheModelAndEffortUnlessChanged(t *testing.T) {
	t.Parallel()
	w := newWorld(t, WithCatalogue(testCatalogue("claude", "haiku")))
	ada := w.user("Ada", auth.RoleEditor)
	id := w.start(ada, map[string]any{"prompt": "Why is checkout slow?", "model": "haiku", "effort": "low"})["id"].(string)
	w.failWith(id, FailureProviderError)

	retried := w.want(ada, http.MethodPost, "/runs/"+id+"/retry", nil, http.StatusAccepted)["request"].(map[string]any)
	if got := choiceOfRun(t, retried); got != [2]any{"haiku", "low"} {
		t.Errorf("a retry records %v", got)
	}
	w.failWith(retried["id"].(string), FailureProviderError)

	kept := w.want(ada, http.MethodPost, "/runs/"+retried["id"].(string)+"/rerun", map[string]any{"time_zone": "UTC"}, http.StatusAccepted)["request"].(map[string]any)
	if got := choiceOfRun(t, kept); got != [2]any{"haiku", "low"} {
		t.Errorf("a rerun that changes only the zone records %v", got)
	}
	w.failWith(kept["id"].(string), FailureProviderError)

	changed := w.want(ada, http.MethodPost, "/runs/"+kept["id"].(string)+"/rerun", map[string]any{"model": "anthropic/claude", "effort": "high"}, http.StatusAccepted)["request"].(map[string]any)
	if got := choiceOfRun(t, changed); got != [2]any{"claude", "high"} {
		t.Errorf("a rerun with another model and effort records %v", got)
	}
	w.failWith(changed["id"].(string), FailureProviderError)

	effortOnly := w.want(ada, http.MethodPost, "/runs/"+changed["id"].(string)+"/rerun", map[string]any{"effort": "max"}, http.StatusAccepted)["request"].(map[string]any)
	if got := choiceOfRun(t, effortOnly); got != [2]any{"claude", "max"} {
		t.Errorf("a rerun with another effort records %v", got)
	}
}

func TestAQueuedTurnKeepsItsChosenModelAndEffort(t *testing.T) {
	t.Parallel()
	w := newWorld(t, WithCatalogue(testCatalogue("claude", "haiku")))
	ada := w.user("Ada", auth.RoleEditor)
	first := w.start(ada, map[string]any{"prompt": "Why is checkout slow?"})
	chat := first["chat_id"].(string)
	w.want(ada, http.MethodPut, "/chats/"+chat+"/queued-turn", map[string]any{"prompt": "Then compare", "effort": "low"}, http.StatusOK)
	w.failWith(first["id"].(string), FailureProviderError)
	if n, err := w.svc.StartDueQueuedTurns(t.Context()); err != nil || n != 1 {
		t.Fatalf("started = %d, %v", n, err)
	}
	held := w.claim(builtin)
	if held.Request.Prompt != "Then compare" || held.Request.Model != "claude" || held.Request.Effort != "low" {
		t.Errorf("the queued turn runs %q on %q with %q", held.Request.Prompt, held.Request.Model, held.Request.Effort)
	}
}

func TestARunWithNoChosenEffortStoresNoneAndTakesTheDefaultCurrentAtClaim(t *testing.T) {
	t.Parallel()
	w := newWorld(t, WithCatalogue(testCatalogue("claude", "haiku")))
	ada := w.user("Ada", auth.RoleEditor)
	id := w.start(ada, map[string]any{"prompt": "Why is checkout slow?"})["id"].(string)
	chosen := w.start(ada, map[string]any{"prompt": "Why is search slow?", "effort": "max"})["id"].(string)
	stored := func(id string) (effort *string) {
		if err := w.d.SQLDB(t).QueryRowContext(t.Context(), `SELECT effort FROM runs WHERE id = $1`, id).Scan(&effort); err != nil {
			t.Fatal(err)
		}
		return effort
	}
	if got := stored(id); got != nil {
		t.Errorf("an unchosen effort was stored as %q", *got)
	}
	if got := stored(chosen); got == nil || *got != "max" {
		t.Errorf("a chosen effort was stored as %v", got)
	}

	w.svc.catalogue = catalogue.New(catalogue.Input{Provider: "anthropic", Models: []string{"claude", "haiku"}, Efforts: []string{"low", "medium", "high", "xhigh", "max"}, Effort: "low", QuestionEffort: "high"})
	if got := choiceOfRun(t, w.get(ada, id)); got != [2]any{"claude", "low"} {
		t.Errorf("the run view shows %v", got)
	}
	held := w.claim(builtin)
	if held.Request.Effort != "low" {
		t.Errorf("the claim carries %q, not the default set since", held.Request.Effort)
	}
	if _, err := w.svc.End(t.Context(), held.Row, Ending{Failure: FailureProviderError}); err != nil {
		t.Fatal(err)
	}
	retried := w.want(ada, http.MethodPost, "/runs/"+id+"/retry", nil, http.StatusAccepted)["request"].(map[string]any)
	if got := stored(retried["id"].(string)); got != nil {
		t.Errorf("a retry of a run with no chosen effort stored %q", *got)
	}
}

func TestAnEffortAloneOnARerunIsCheckedAgainstTheRunsOwnModel(t *testing.T) {
	t.Parallel()
	w := newWorld(t, WithCatalogue(testCatalogue("claude", "haiku")))
	ada := w.user("Ada", auth.RoleEditor)
	id := w.start(ada, map[string]any{"prompt": "Why is checkout slow?", "model": "haiku"})["id"].(string)
	w.failWith(id, FailureProviderError)

	w.d.Exec(t, `UPDATE runs SET model = 'retired' WHERE id = $1`, mustUUID(t, id))
	rerun := w.want(ada, http.MethodPost, "/runs/"+id+"/rerun", map[string]any{"effort": "high"}, http.StatusAccepted)["request"].(map[string]any)
	if got := choiceOfRun(t, rerun); got != [2]any{"claude", "high"} {
		t.Errorf("a rerun of a run whose model left the catalogue records %v", got)
	}
	w.want(ada, http.MethodPost, "/runs/"+id+"/rerun", map[string]any{"effort": "ludicrous"}, http.StatusBadRequest)
}

func TestAChoiceThatLeftTheCatalogueFallsBackToTheDefaultsAtClaim(t *testing.T) {
	t.Parallel()
	w := newWorld(t, WithCatalogue(testCatalogue("claude", "haiku")))
	ada := w.user("Ada", auth.RoleEditor)
	id := w.start(ada, map[string]any{"prompt": "Why is checkout slow?", "model": "haiku", "effort": "max"})["id"].(string)
	w.d.Exec(t, `UPDATE runs SET model = 'retired', effort = 'retired' WHERE id = $1`, mustUUID(t, id))
	held := w.claim(builtin)
	if held.Request.Model != "claude" || held.Request.Effort != "medium" {
		t.Errorf("claimed %q %q", held.Request.Model, held.Request.Effort)
	}
}

func TestTheCatalogueRouteListsTheModelsForAnyRole(t *testing.T) {
	t.Parallel()
	w := newWorld(t, WithCatalogue(testCatalogue("claude", "haiku")))
	viewer := w.user("Vi", auth.RoleViewer)
	got := w.want(viewer, http.MethodGet, "/models", nil, http.StatusOK)
	models := got["models"].([]any)
	first := models[0].(map[string]any)
	if got["default_model"] != "anthropic/claude" || len(models) != 2 || first["id"] != "anthropic/claude" || first["default_effort"] != "medium" || first["priced"] != false || len(first["efforts"].([]any)) != 5 {
		t.Errorf("catalogue = %v", got)
	}
}

func TestAnInstallWithNoCatalogueRecordsNoModelOrEffort(t *testing.T) {
	t.Parallel()
	w := newWorld(t)
	ada := w.user("Ada", auth.RoleEditor)
	if got := w.want(ada, http.MethodGet, "/models", nil, http.StatusOK); len(got["models"].([]any)) != 0 || got["default_model"] != nil {
		t.Errorf("catalogue = %v", got)
	}
	run := w.start(ada, map[string]any{"prompt": "Why is checkout slow?"})
	if run["model"] != nil || run["effort"] != nil {
		t.Errorf("a run records %v", choiceOfRun(t, run))
	}
	held := w.claim(builtin)
	if held.Request.Model != "" || held.Request.Effort != "" {
		t.Errorf("the claim carries %q %q", held.Request.Model, held.Request.Effort)
	}
}

func twoProviders() catalogue.Catalogue {
	return catalogue.Merge(
		testCatalogue("claude", "haiku"),
		catalogue.New(catalogue.Input{Provider: "prov-aaaaaaaa", ProviderLabel: "vLLM", Record: true, Models: []string{"llama"}, Efforts: []string{"low", "high"}, Effort: "low", QuestionEffort: "high"}),
		catalogue.New(catalogue.Input{Provider: "prov-bbbbbbbb", ProviderLabel: "OpenAI", Record: true, Models: []string{"gpt-5"}, Efforts: []string{"minimal", "low"}}),
	)
}

func TestRunsOnTwoProvidersEachRecordAndClaimTheirOwnModelAndEffort(t *testing.T) {
	t.Parallel()
	w := newWorld(t, WithCatalogue(twoProviders()))
	ada := w.user("Ada", auth.RoleEditor)

	for _, c := range []struct {
		ask       map[string]any
		want      [2]any
		wantModel string
	}{
		{map[string]any{"model": "claude"}, [2]any{"claude", "medium"}, "claude"},
		{map[string]any{"model": "prov-aaaaaaaa/llama"}, [2]any{"prov-aaaaaaaa/llama", "low"}, "prov-aaaaaaaa/llama"},
		{map[string]any{"model": "prov-aaaaaaaa/llama", "kind": "investigate"}, [2]any{"prov-aaaaaaaa/llama", "high"}, "prov-aaaaaaaa/llama"},
		{map[string]any{"model": "gpt-5", "effort": "minimal"}, [2]any{"prov-bbbbbbbb/gpt-5", "minimal"}, "prov-bbbbbbbb/gpt-5"},
	} {
		c.ask["prompt"] = "Why is checkout slow?"
		id := w.start(ada, c.ask)["id"].(string)
		if got := choiceOfRun(t, w.get(ada, id)); got != c.want {
			t.Errorf("%v recorded %v, want %v", c.ask, got, c.want)
		}
		held := w.claim(builtin)
		if held.Request.Model != c.wantModel || held.Request.Effort != c.want[1] {
			t.Errorf("%v claimed %q %q", c.ask, held.Request.Model, held.Request.Effort)
		}
		if _, err := w.svc.End(t.Context(), held.Row, Ending{Failure: FailureProviderError}); err != nil {
			t.Fatal(err)
		}
	}
}

func TestAModelOrEffortOfAnotherProviderIsRefusedNamingWhatThatProviderTakes(t *testing.T) {
	t.Parallel()
	w := newWorld(t, WithCatalogue(twoProviders()))
	ada := w.user("Ada", auth.RoleEditor)

	effort := w.want(ada, http.MethodPost, "/runs", map[string]any{"prompt": "x", "model": "prov-bbbbbbbb/gpt-5", "effort": "high"}, http.StatusBadRequest)
	if effort["code"] != CodeEffortNotAllowed || effort["error"] != "effort is not one the model takes; prov-bbbbbbbb/gpt-5 takes minimal, low" {
		t.Errorf("an effort the second provider's model does not take = %v", effort)
	}
	model := w.want(ada, http.MethodPost, "/runs", map[string]any{"prompt": "x", "model": "prov-cccccccc/llama"}, http.StatusBadRequest)
	if model["code"] != CodeModelNotAllowed {
		t.Errorf("a provider that does not exist = %v", model)
	}
	w.noClaim(builtin)
}

func TestARunOnAProviderThatWentAwayFailsAtClaimInsteadOfMovingToTheDefaultModel(t *testing.T) {
	t.Parallel()
	w := newWorld(t, WithCatalogue(twoProviders()))
	ada := w.user("Ada", auth.RoleEditor)
	id := w.start(ada, map[string]any{"prompt": "Why is checkout slow?", "model": "prov-aaaaaaaa/llama"})["id"].(string)
	bare := w.start(ada, map[string]any{"prompt": "Why is checkout slow?", "model": "claude"})["id"].(string)

	w.svc.catalogue = testCatalogue("claude", "haiku")
	held := w.claim(builtin)
	if held.Request.Model != "claude" || held.Row.ID.String() != bare {
		t.Errorf("claimed %s as %q, want the run on the default provider", held.Row.ID, held.Request.Model)
	}
	w.noClaim(builtin)
	got := w.get(ada, id)
	if got["state"] != "failed" || got["failure_code"] != string(FailureProviderError) || got["error"] != "the model provider this run asked for no longer exists" {
		t.Errorf("run = %v", got)
	}
	if w.get(ada, bare)["state"] == "failed" {
		t.Error("a bare model name failed instead of keeping the fallback")
	}
}

func TestAQueuedTurnOnAProviderThatWentAwayFailsInsteadOfMovingToTheDefaultModel(t *testing.T) {
	t.Parallel()
	w := newWorld(t, WithCatalogue(twoProviders()))
	ada := w.user("Ada", auth.RoleEditor)
	first := w.start(ada, map[string]any{"prompt": "Why is checkout slow?"})
	chat := first["chat_id"].(string)
	w.want(ada, http.MethodPut, "/chats/"+chat+"/queued-turn", map[string]any{"prompt": "Then compare", "model": "prov-aaaaaaaa/llama"}, http.StatusOK)
	w.failWith(first["id"].(string), FailureProviderError)

	w.svc.catalogue = testCatalogue("claude", "haiku")
	if n, err := w.svc.StartDueQueuedTurns(t.Context()); err != nil || n != 1 {
		t.Fatalf("started = %d, %v", n, err)
	}
	w.noClaim(builtin)
	if state, failure, message := w.turnOutcome(chat, "Then compare"); state != "failed" || failure != string(FailureProviderError) || message != modelProviderGoneMessage {
		t.Errorf("the queued turn = %s %s %q", state, failure, message)
	}
}

func costLimited(models ...string) catalogue.Catalogue {
	return catalogue.New(catalogue.Input{Provider: "anthropic", Models: models, Efforts: []string{"low", "medium"}, Effort: "medium", Prices: pricing.Default(), PricedOnly: true})
}

func TestACostLimitRefusesEveryStartOnAModelWithoutAPrice(t *testing.T) {
	t.Parallel()
	w := newWorld(t, WithCatalogue(testCatalogue("house-model", "claude-sonnet-5-5")))
	ada := w.user("Ada", auth.RoleEditor)
	first := w.start(ada, map[string]any{"prompt": "Why is checkout slow?", "kind": "investigate"})
	id, chat := first["id"].(string), first["chat_id"].(string)
	w.want(ada, http.MethodPut, "/chats/"+chat+"/queued-turn", map[string]any{"prompt": "Then compare", "thread_id": id}, http.StatusOK)
	w.failWith(id, FailureProviderError)

	w.svc.catalogue = costLimited("house-model", "claude-sonnet-5-5")
	for path, body := range map[string]map[string]any{
		"/runs":                   {"prompt": "x"},
		"/runs/" + id + "/rerun":  {"effort": "low"},
		"/runs/" + id + "/retry":  nil,
		"/runs/" + id + "/resume": {},
	} {
		got := w.want(ada, http.MethodPost, path, body, http.StatusBadRequest)
		if message, _ := got["error"].(string); got["code"] != "model_unpriced" || !strings.Contains(message, "OBSERVEBASE_LLM_PRICES_FILE, or remove the limit") {
			t.Errorf("%s = %v", path, got)
		}
	}
	if n, err := w.svc.StartDueQueuedTurns(t.Context()); err != nil || n != 1 {
		t.Fatalf("started = %d, %v", n, err)
	}
	if state, failure, message := w.turnOutcome(chat, "Then compare"); state != "failed" || failure != string(FailureProviderError) || !strings.Contains(message, "OBSERVEBASE_LLM_PRICES_FILE") {
		t.Errorf("the queued turn = %s %s %q", state, failure, message)
	}
	w.noClaim(builtin)

	w.start(ada, map[string]any{"prompt": "Why is search slow?", "model": "claude-sonnet-5-5"})
}
