package catalogue

import (
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/observebase/observebase/internal/llm/listing"
	"github.com/observebase/observebase/internal/llm/pricing"
)

var anthropicEfforts = []string{"low", "medium", "high", "xhigh", "max"}

func anthropic() Catalogue {
	return New(Input{
		Provider:       "anthropic",
		Models:         []string{"claude-sonnet-5-5", "claude-haiku-5-5", "claude-unpriced"},
		Efforts:        anthropicEfforts,
		Effort:         "medium",
		QuestionEffort: "high",
		Prices:         pricing.Default(),
	})
}

func TestDisplayNameTurnsAClaudeIdIntoItsFamilyAndVersionAndLeavesOthersAlone(t *testing.T) {
	t.Parallel()
	for id, want := range map[string]string{
		"claude-haiku-5-5":           "Haiku 5.5",
		"claude-sonnet-5-5":          "Sonnet 5.5",
		"claude-opus-5-5":            "Opus 5.5",
		"claude-fable-5-2":           "Fable 5.2",
		"claude-opus-5":              "Opus 5",
		"claude-sonnet-4-5-20250929": "Sonnet 4.5",
		"claude-sonnet-4-20250514":   "Sonnet 4",
		"claude-3-5-haiku-20241022":  "claude-3-5-haiku-20241022",
		"claude-unpriced":            "claude-unpriced",
		"gpt-5":                      "gpt-5",
		"":                           "",
	} {
		if got := DisplayName(id); got != want {
			t.Errorf("DisplayName(%q) = %q, want %q", id, got, want)
		}
	}
}

func text(s string) *string { return &s }

func TestTheViewListsEachModelWithItsProviderFormIdEffortsAndPrice(t *testing.T) {
	t.Parallel()
	view := anthropic().View()
	if view.DefaultModel == nil || *view.DefaultModel != "anthropic/claude-sonnet-5-5" || len(view.Models) != 3 {
		t.Fatalf("view = %+v", view)
	}
	first := view.Models[0]
	if first.ID != "anthropic/claude-sonnet-5-5" || first.Provider != "anthropic" || first.Model != "claude-sonnet-5-5" || first.Label != "Sonnet 5.5" || !first.Priced {
		t.Errorf("first = %+v", first)
	}
	if !slices.Equal(first.Efforts, anthropicEfforts) || first.DefaultEffort == nil || *first.DefaultEffort != "medium" {
		t.Errorf("efforts = %v default %v", first.Efforts, first.DefaultEffort)
	}
	if view.Models[2].Priced {
		t.Errorf("a model with no price is listed as priced: %+v", view.Models[2])
	}
	view.Models[0].Efforts[0] = "changed"
	if anthropic().View().Models[0].Efforts[0] != "low" {
		t.Error("the view shares its efforts with the catalogue")
	}
}

func TestTheViewsDefaultModelIsACopyNotTheCataloguesOwnEntry(t *testing.T) {
	t.Parallel()
	c := anthropic()
	*c.View().DefaultModel = "changed"
	if got := *c.View().DefaultModel; got != "anthropic/claude-sonnet-5-5" {
		t.Errorf("the view shares its default model with the catalogue: %q", got)
	}
	if c.entries[0].ID != "anthropic/claude-sonnet-5-5" {
		t.Errorf("the first entry became %q", c.entries[0].ID)
	}
}

func TestACatalogueWithNoProviderIsEmptyAndListsNothing(t *testing.T) {
	t.Parallel()
	c := New(Input{Models: []string{"x"}})
	view := c.View()
	if !c.Empty() || view.DefaultModel != nil || view.Models == nil || len(view.Models) != 0 || c.DefaultModel() != "" {
		t.Errorf("empty catalogue = %+v", view)
	}
	if _, err := c.Resolve(text("anything"), nil); !errors.Is(err, ErrModelNotAllowed) {
		t.Errorf("a model on an empty catalogue: %v", err)
	}
	if _, err := c.Resolve(nil, text("max")); !errors.Is(err, ErrModelNotAllowed) {
		t.Errorf("an effort on an empty catalogue: %v", err)
	}
}

func TestAProviderWithoutAModelListsItselfAsTheModel(t *testing.T) {
	t.Parallel()
	c := New(Input{Provider: "replay", Efforts: anthropicEfforts})
	if got := c.Models(); !slices.Equal(got, []string{"replay"}) || c.DefaultModel() != "replay" {
		t.Errorf("models = %v", got)
	}
	if entry := c.View().Models[0]; entry.ID != "replay/replay" || entry.DefaultEffort != nil {
		t.Errorf("entry = %+v", entry)
	}
}

func TestAModelIsPickedByItsNameOrItsProviderFormId(t *testing.T) {
	t.Parallel()
	for _, requested := range []string{"claude-haiku-5-5", "anthropic/claude-haiku-5-5"} {
		choice, err := anthropic().Resolve(text(requested), nil)
		if err != nil || choice != (Choice{Model: "claude-haiku-5-5"}) {
			t.Errorf("%s: %+v, %v", requested, choice, err)
		}
	}
}

func TestAModelNameThatHoldsASlashIsPickedWithOrWithoutTheProvider(t *testing.T) {
	t.Parallel()
	c := New(Input{Provider: "openai", Models: []string{"meta/llama-3", "other"}, Efforts: []string{"low"}})
	for _, requested := range []string{"meta/llama-3", "openai/meta/llama-3"} {
		if choice, err := c.Resolve(text(requested), nil); err != nil || choice.Model != "meta/llama-3" {
			t.Errorf("%s: %+v, %v", requested, choice, err)
		}
	}
}

func TestAModelOutsideTheCatalogueIsRefusedWithTheIdsToPickFrom(t *testing.T) {
	t.Parallel()
	for _, requested := range []string{"gpt-9", "openai/claude-haiku-5-5", "", "anthropic/"} {
		_, err := anthropic().Resolve(text(requested), nil)
		if !errors.Is(err, ErrModelNotAllowed) || !strings.Contains(err.Error(), "anthropic/claude-sonnet-5-5, anthropic/claude-haiku-5-5") {
			t.Errorf("%q: %v", requested, err)
		}
	}
}

func TestAnEffortTheModelDoesNotTakeIsRefusedNamingTheOnesItTakes(t *testing.T) {
	t.Parallel()
	_, err := anthropic().Resolve(nil, text("none"))
	if !errors.Is(err, ErrEffortNotAllowed) || !strings.Contains(err.Error(), "anthropic/claude-sonnet-5-5 takes low, medium, high, xhigh, max") {
		t.Errorf("err = %v", err)
	}
	if _, err := New(Input{Provider: "openai", Models: []string{"m"}}).Resolve(nil, text("low")); !errors.Is(err, ErrEffortNotAllowed) || !strings.Contains(err.Error(), "takes no effort") {
		t.Errorf("a model with no efforts: %v", err)
	}
	if _, err := anthropic().Resolve(nil, text("")); !errors.Is(err, ErrEffortNotAllowed) {
		t.Errorf("an empty effort: %v", err)
	}
}

func TestAnEffortIsCheckedAgainstTheModelChosenNotTheDefault(t *testing.T) {
	t.Parallel()
	c := New(Input{Provider: "openai", Models: []string{"default"}, Efforts: []string{"low", "high"}})
	choice, err := c.Resolve(text("openai/default"), text(" HIGH "))
	if err != nil || choice != (Choice{Model: "default", Effort: "high"}) {
		t.Errorf("choice = %+v, %v", choice, err)
	}
	if choice, err := c.Resolve(nil, nil); err != nil || choice != (Choice{}) {
		t.Errorf("nothing chosen = %+v, %v", choice, err)
	}
}

func TestARunTakesTheDefaultsWhenNothingWasChosenOrWhatWasChosenIsGone(t *testing.T) {
	t.Parallel()
	c := anthropic()
	cases := []struct {
		name         string
		model        string
		chosen       string
		investigates bool
		wantModel    string
		wantEffort   string
	}{
		{"nothing chosen", "", "", false, "claude-sonnet-5-5", "medium"},
		{"question default", "", "", true, "claude-sonnet-5-5", "high"},
		{"chosen", "claude-haiku-5-5", "max", true, "claude-haiku-5-5", "max"},
		{"model no longer listed", "retired", "max", false, "claude-sonnet-5-5", "max"},
		{"effort no longer taken", "claude-haiku-5-5", "none", false, "claude-haiku-5-5", "medium"},
	}
	for _, tc := range cases {
		model := c.RunModel(tc.model)
		if model != tc.wantModel {
			t.Errorf("%s: model %q, want %q", tc.name, model, tc.wantModel)
		}
		if got := c.RunEffort(model, tc.chosen, tc.investigates); got != tc.wantEffort {
			t.Errorf("%s: effort %q, want %q", tc.name, got, tc.wantEffort)
		}
	}
}

func TestAModelTakesOnlyTheEffortsOfItsEntry(t *testing.T) {
	t.Parallel()
	c := anthropic()
	if !c.Takes("claude-haiku-5-5", "max") || c.Takes("claude-haiku-5-5", "none") || c.Takes("gone", "max") || c.Takes("claude-haiku-5-5", "") {
		t.Error("Takes disagrees with the entry")
	}
}

func TestAProviderWithNoEffortDefaultLeavesTheRunsEffortEmpty(t *testing.T) {
	t.Parallel()
	c := New(Input{Provider: "openai", Models: []string{"m"}, Efforts: []string{"low"}})
	if got := c.RunEffort("m", "", true); got != "" {
		t.Errorf("effort = %q", got)
	}
}

func TestAModelIsPricedWhenItsEntryHasAFullPriceAndTheDefaultIsUsedWhenNoneIsGiven(t *testing.T) {
	t.Parallel()
	c := anthropic()
	for name, tc := range map[string]struct {
		model *string
		want  bool
	}{
		"the default":        {nil, true},
		"a priced model":     {text("claude-haiku-5-5"), true},
		"its provider form":  {text("anthropic/claude-haiku-5-5"), true},
		"an unpriced model":  {text("claude-unpriced"), false},
		"a model not listed": {text("other"), false},
	} {
		if got := c.Priced(tc.model); got != tc.want {
			t.Errorf("%s: priced = %v, want %v", name, got, tc.want)
		}
	}
	unpricedDefault := New(Input{Provider: "openai", Models: []string{"local"}, Efforts: []string{"low"}, Prices: pricing.Default()})
	if unpricedDefault.Priced(nil) {
		t.Error("an unpriced default model reads as priced")
	}
	if !New(Input{}).Priced(nil) {
		t.Error("a server with no model has nothing to price")
	}
}

func record(provider, label string, models ...string) Catalogue {
	return New(Input{Provider: provider, ProviderLabel: label, Record: true, Models: models, Efforts: []string{"low", "high"}, Effort: "low", QuestionEffort: "high"})
}

func merged() Catalogue {
	return Merge(anthropic(), record("prov-aaaaaaaa", "vLLM", "llama", "shared"), record("prov-bbbbbbbb", "OpenAI", "gpt-5", "shared"))
}

func TestMergingPutsTheEnvironmentFirstAndSourcesReturnTheCatalogueAsIs(t *testing.T) {
	t.Parallel()
	c := merged()
	var ids []string
	for _, e := range c.View().Models {
		ids = append(ids, e.ID)
	}
	want := "anthropic/claude-sonnet-5-5 anthropic/claude-haiku-5-5 anthropic/claude-unpriced prov-aaaaaaaa/llama prov-aaaaaaaa/shared prov-bbbbbbbb/gpt-5 prov-bbbbbbbb/shared"
	if strings.Join(ids, " ") != want {
		t.Errorf("ids = %v", ids)
	}
	view := c.View()
	if !view.Models[0].Environment || view.Models[3].Environment || view.Models[3].ProviderLabel != "vLLM" {
		t.Errorf("entries = %+v %+v", view.Models[0], view.Models[3])
	}
	got, err := c.For(t.Context())
	if err != nil || len(got.View().Models) != len(view.Models) {
		t.Errorf("For = %v %v", got.View(), err)
	}
	if !Merge().Empty() {
		t.Error("merging nothing is not empty")
	}
}

func TestARecordModelIsStoredWithItsProviderAndAnEnvironmentModelBare(t *testing.T) {
	t.Parallel()
	c := merged()
	if got := c.Models(); got[0] != "claude-sonnet-5-5" || got[3] != "prov-aaaaaaaa/llama" {
		t.Errorf("models = %v", got)
	}
	for name, tc := range map[string]struct{ ask, want string }{
		"an environment name":          {"claude-haiku-5-5", "claude-haiku-5-5"},
		"a record id":                  {"prov-bbbbbbbb/gpt-5", "prov-bbbbbbbb/gpt-5"},
		"a bare name only one has":     {"llama", "prov-aaaaaaaa/llama"},
		"a bare name two records have": {"shared", "claude-sonnet-5-5"},
	} {
		if got := c.RunModel(tc.ask); got != tc.want {
			t.Errorf("%s: RunModel(%q) = %q, want %q", name, tc.ask, got, tc.want)
		}
	}
	if _, err := c.Resolve(text("shared"), nil); !errors.Is(err, ErrModelNotAllowed) {
		t.Errorf("an ambiguous bare name = %v", err)
	}
	if choice, err := c.Resolve(text("gpt-5"), text("HIGH")); err != nil || choice.Model != "prov-bbbbbbbb/gpt-5" || choice.Effort != "high" {
		t.Errorf("a record model = %+v %v", choice, err)
	}
	if _, err := c.Resolve(text("gpt-5"), text("max")); !errors.Is(err, ErrEffortNotAllowed) {
		t.Errorf("an effort the record does not take = %v", err)
	}
}

func TestARunOnARecordTakesTheRecordsEffortDefaults(t *testing.T) {
	t.Parallel()
	c := merged()
	if got := c.RunEffort("prov-aaaaaaaa/llama", "", false); got != "low" {
		t.Errorf("run effort = %q", got)
	}
	if got := c.RunEffort("prov-aaaaaaaa/llama", "", true); got != "high" {
		t.Errorf("question effort = %q", got)
	}
	if got := c.RunEffort("prov-aaaaaaaa/llama", "high", false); got != "high" {
		t.Errorf("chosen effort = %q", got)
	}
	if got := c.RunEffort("gone", "", false); got != "medium" {
		t.Errorf("a model no longer listed falls back to the default's effort: %q", got)
	}
	if got := (Catalogue{}).RunEffort("gone", "low", false); got != "" {
		t.Errorf("an empty catalogue = %q", got)
	}
}

func TestOnlyAModelOfAProviderThatIsGoneIsLost(t *testing.T) {
	t.Parallel()
	c := merged()
	for ask, want := range map[string]bool{
		"prov-aaaaaaaa/llama":   false,
		"claude-haiku-5-5":      false,
		"llama":                 false,
		"prov-zzzzzzzz/llama":   true,
		"prov-aaaaaaaa/missing": true,
		"unknown-bare-name":     false,
		"":                      false,
	} {
		if got := c.Lost(ask); got != want {
			t.Errorf("Lost(%q) = %v, want %v", ask, got, want)
		}
	}
}

func TestACostLimitLeavesOutUnpricedFetchedModelsButNotTypedOnes(t *testing.T) {
	t.Parallel()
	in := Input{
		Provider: "anthropic", Models: []string{"claude-sonnet-5-5", "typed-unpriced"}, Efforts: anthropicEfforts, Effort: "medium", Prices: pricing.Default(),
		Fetched: fetched("claude-haiku-5-5", "claude-unpriced", "typed-unpriced"),
	}
	if got := idsOf(New(in)); got != "claude-sonnet-5-5 typed-unpriced claude-haiku-5-5 claude-unpriced" {
		t.Errorf("without a limit = %q", got)
	}
	in.PricedOnly = true
	limited := New(in)
	if got := idsOf(limited); got != "claude-sonnet-5-5 typed-unpriced claude-haiku-5-5" {
		t.Errorf("with a limit = %q", got)
	}
	if _, err := limited.Resolve(text("claude-unpriced"), nil); !errors.Is(err, ErrModelNotAllowed) {
		t.Errorf("an unpriced fetched model is accepted under a limit: %v", err)
	}
	record := New(Input{Provider: "prov-aaaaaaaa", Record: true, Efforts: []string{"low"}, Fetched: fetched("m1"), PricedOnly: true})
	if !record.Empty() {
		t.Error("a record with no prices offers a fetched model under a limit")
	}
}

func TestACostLimitRefusesAnUnpricedModelAndTakesAPriceOfZero(t *testing.T) {
	t.Parallel()
	prices, err := pricing.Parse([]byte("models:\n  free: { input: 0, output: 0, cache_read: 0, cache_write: 0 }\n  partly: { input: 1, output: 1 }\n"))
	if err != nil {
		t.Fatal(err)
	}
	in := Input{Provider: "prov-aaaaaaaa", Record: true, Models: []string{"free", "partly", "unknown"}, Prices: prices}
	for _, model := range in.Models {
		if err := New(in).CheckPriced("prov-aaaaaaaa/" + model); err != nil {
			t.Errorf("without a limit %s = %v", model, err)
		}
	}
	in.PricedOnly = true
	limited := New(in)
	if err := limited.CheckPriced("prov-aaaaaaaa/free"); err != nil {
		t.Errorf("a price of zero = %v", err)
	}
	for _, model := range []string{"partly", "unknown"} {
		err := limited.CheckPriced("prov-aaaaaaaa/" + model)
		if !errors.Is(err, ErrModelUnpriced) || !strings.Contains(err.Error(), "prov-aaaaaaaa/"+model) || !strings.Contains(err.Error(), "OBSERVEBASE_LLM_PRICES_FILE, or remove the limit") {
			t.Errorf("%s = %v", model, err)
		}
	}
}

func fetched(ids ...string) []listing.Model {
	models := make([]listing.Model, len(ids))
	for i, id := range ids {
		models[i] = listing.Model{ID: id, Label: "Label of " + id}
	}
	return models
}

func idsOf(c Catalogue) string {
	var ids []string
	for _, e := range c.View().Models {
		ids = append(ids, e.Model)
	}
	return strings.Join(ids, " ")
}

func TestFetchedModelsFollowTheTypedOnesAndLeaveOutTheHiddenOnes(t *testing.T) {
	t.Parallel()
	c := New(Input{
		Provider: "anthropic", Models: []string{"claude-sonnet-5-5"}, Efforts: anthropicEfforts, Effort: "medium", Prices: pricing.Default(),
		Fetched: fetched("claude-haiku-5-5", "claude-sonnet-5-5", "claude-old", "claude-unpriced"), Hidden: []string{"claude-old", "claude-sonnet-5-5"},
	})
	if got := idsOf(c); got != "claude-sonnet-5-5 claude-haiku-5-5 claude-unpriced" {
		t.Errorf("models = %q", got)
	}
	view := c.View()
	if *view.DefaultModel != "anthropic/claude-sonnet-5-5" {
		t.Errorf("default = %q", *view.DefaultModel)
	}
	if view.Models[0].Label != "Sonnet 5.5" || view.Models[1].Label != "Haiku 5.5" || view.Models[2].Label != "Label of claude-unpriced" {
		t.Errorf("labels = %q %q", view.Models[0].Label, view.Models[1].Label)
	}
	if !view.Models[1].Priced || view.Models[2].Priced {
		t.Errorf("priced = %v %v", view.Models[1].Priced, view.Models[2].Priced)
	}
	if _, err := c.Resolve(text("claude-unpriced"), nil); err != nil {
		t.Errorf("an unpriced fetched model is refused for a user: %v", err)
	}
	if c.Priced(text("claude-unpriced")) {
		t.Error("an unpriced fetched model reads as priced")
	}
}

func TestAProviderWithNoTypedModelDefaultsToItsFirstFetchedOne(t *testing.T) {
	t.Parallel()
	c := New(Input{Provider: "prov-aaaaaaaa", Record: true, Efforts: []string{"low"}, Fetched: fetched("m1", "m2")})
	if got := idsOf(c); got != "m1 m2" || c.DefaultModel() != "prov-aaaaaaaa/m1" {
		t.Errorf("models = %q, default = %q", got, c.DefaultModel())
	}
	if !New(Input{Provider: "prov-aaaaaaaa", Record: true, Fetched: fetched("m1"), Hidden: []string{"m1"}}).Empty() {
		t.Error("a record whose only model is hidden still offers one")
	}
}

func TestTheEnvironmentWithNothingTypedOrFetchedOffersItsProviderName(t *testing.T) {
	t.Parallel()
	if got := idsOf(New(Input{Provider: "replay"})); got != "replay" {
		t.Errorf("models = %q", got)
	}
	if got := idsOf(New(Input{Provider: "replay", Fetched: fetched("a"), Hidden: []string{"a"}})); got != "replay" {
		t.Errorf("models = %q", got)
	}
}

func recordProvider() Catalogue {
	return New(Input{Provider: "prov-abcdefgh", ProviderLabel: "vLLM", Record: true, Models: []string{"qwen", "llama"}})
}

func TestAChosenDefaultLeadsTheCatalogueAndKeepsTheOthersInOrder(t *testing.T) {
	t.Parallel()
	merged := Merge(anthropic(), recordProvider())
	cases := map[string]struct {
		chosen string
		want   []string
	}{
		"a record model":            {"prov-abcdefgh/llama", []string{"prov-abcdefgh/llama", "claude-sonnet-5-5", "claude-haiku-5-5", "claude-unpriced", "prov-abcdefgh/qwen"}},
		"an environment model":      {"claude-haiku-5-5", []string{"claude-haiku-5-5", "claude-sonnet-5-5", "claude-unpriced", "prov-abcdefgh/qwen", "prov-abcdefgh/llama"}},
		"the model already leading": {"claude-sonnet-5-5", merged.Models()},
		"a model no longer offered": {"prov-zzzzzzzz/gone", merged.Models()},
		"nothing chosen":            {"", merged.Models()},
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			got := merged.WithDefault(c.chosen)
			if !slices.Equal(got.Models(), c.want) {
				t.Errorf("Models() = %v, want %v", got.Models(), c.want)
			}
			if got.DefaultModel() != c.want[0] {
				t.Errorf("DefaultModel() = %q, want %q", got.DefaultModel(), c.want[0])
			}
		})
	}
	if !slices.Equal(merged.Models(), []string{"claude-sonnet-5-5", "claude-haiku-5-5", "claude-unpriced", "prov-abcdefgh/qwen", "prov-abcdefgh/llama"}) {
		t.Errorf("WithDefault changed the catalogue it was called on: %v", merged.Models())
	}
}

func TestTheDefaultEntryIsTheFirstAndAnEmptyCatalogueHasNone(t *testing.T) {
	t.Parallel()
	if _, ok := (Catalogue{}).Default(); ok {
		t.Error("an empty catalogue has a default entry")
	}
	entry, ok := recordProvider().Default()
	if !ok || entry.ID != "prov-abcdefgh/qwen" || entry.ProviderLabel != "vLLM" {
		t.Errorf("Default() = %+v, %v", entry, ok)
	}
}

func TestACatalogueOffersAModelOnlyInItsStoredForm(t *testing.T) {
	t.Parallel()
	merged := Merge(anthropic(), recordProvider())
	for stored, want := range map[string]bool{
		"claude-haiku-5-5": true, "prov-abcdefgh/qwen": true,
		"anthropic/claude-haiku-5-5": false, "qwen": false, "": false,
	} {
		if got := merged.Offers(stored); got != want {
			t.Errorf("Offers(%q) = %v, want %v", stored, got, want)
		}
	}
}

func TestAnEntryNamesARecordByItsLabelAndTheEnvironmentByItsProvider(t *testing.T) {
	t.Parallel()
	record := Entry{Provider: "prov-abcdefgh", ProviderLabel: "vLLM"}
	if got := record.ProviderName(); got != "vLLM" {
		t.Errorf("a record is named %q, want its label", got)
	}
	environment := Entry{Provider: "anthropic", ProviderLabel: "Anthropic", Environment: true}
	if got := environment.ProviderName(); got != "anthropic" {
		t.Errorf("the environment is named %q, want its provider", got)
	}
}
