package modelproviders

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/google/uuid"

	"github.com/observebase/observebase/internal/claims"
	"github.com/observebase/observebase/internal/config"
	"github.com/observebase/observebase/internal/datasource"
	"github.com/observebase/observebase/internal/egress/allowlist"
	"github.com/observebase/observebase/internal/egress/domains"
	"github.com/observebase/observebase/internal/llm/catalogue"
	"github.com/observebase/observebase/internal/sealed"
	"github.com/observebase/observebase/internal/workspace"
)

func fileEntry(uid, label, key string) config.ModelProvider {
	entry := config.ModelProvider{UID: uid, Kind: KindOpenAICompatible, Label: label, BaseURL: vllm, Models: []string{"llama", "qwen"}, DefaultEffort: "low"}
	if key != "" {
		entry.Key = datasource.NewSecret(key)
	}
	return entry
}

func (e *env) allowVLLM(ctx context.Context) {
	e.t.Helper()
	w, _ := workspace.From(ctx)
	e.d.Exec(e.t, `INSERT INTO outbound_domains (workspace_id, domain, created_by_name) VALUES ($1, 'vllm.internal.example.com', 'test')`, w.ID)
}

func (e *env) storedKey(id string) []byte {
	e.t.Helper()
	var stored []byte
	if err := e.d.SQLDB(e.t).QueryRowContext(e.t.Context(), `SELECT key_ciphertext FROM model_providers WHERE id = $1`, id).Scan(&stored); err != nil {
		e.t.Fatal(err)
	}
	return stored
}

func (e *env) onlyProvider() Provider {
	e.t.Helper()
	list, err := e.svc.List(e.ctx())
	if err != nil || len(list) != 1 {
		e.t.Fatalf("providers = %v %v", list, err)
	}
	return list[0]
}

func TestAProvisionedUIDIsStableAndNamesAModelOfTheCatalogue(t *testing.T) {
	t.Parallel()
	uid := ProvisionedUID("main")
	if uid != ProvisionedUID("main") || uid == ProvisionedUID("other") {
		t.Errorf("uids = %s %s %s", uid, ProvisionedUID("main"), ProvisionedUID("other"))
	}
	if got, model, ok := catalogue.RecordModel(StoredModel(uid, "llama")); !ok || got != uid || model != "llama" {
		t.Errorf("RecordModel(%s) = %s %s %v", StoredModel(uid, "llama"), got, model, ok)
	}
}

func TestAProviderFileLandsInEachWorkspaceAndSealsItsKey(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	other := e.inWorkspace(uuid.New(), "b")
	e.allowVLLM(e.ctx())
	e.allowVLLM(other)
	if err := e.svc.Provision(e.ctx(), []config.ModelProvider{fileEntry("main", "vLLM", leakyKey)}); err != nil {
		t.Fatal(err)
	}
	if err := e.svc.Provision(other, []config.ModelProvider{fileEntry("main", "vLLM", leakyKey+"-b")}); err != nil {
		t.Fatal(err)
	}
	uid := ProvisionedUID("main")
	for name, want := range map[string]string{"first": leakyKey, "second": leakyKey + "-b"} {
		ctx := e.ctx()
		if name == "second" {
			ctx = other
		}
		list, err := e.svc.List(ctx)
		if err != nil || len(list) != 1 || list[0].UID != uid || !list[0].Provisioned || !list[0].KeySet {
			t.Fatalf("%s workspace lists %+v %v", name, list, err)
		}
		settings, named, err := e.svc.ProviderSettings(ctx, claims.ModelSettings{Provider: "anthropic"}, StoredModel(uid, "llama"))
		if err != nil || !named || settings.APIKey != want || settings.BaseURL != vllm {
			t.Errorf("%s workspace settings = %+v %v %v", name, settings, named, err)
		}
	}
	stored := e.storedKey(e.onlyProvider().ID)
	if len(stored) == 0 || strings.Contains(string(stored), leakyKey) {
		t.Errorf("stored key = %q", stored)
	}
}

func TestRemovingAnEntryRemovesItsProviderAndLeavesTheAppsProviders(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	byAdmin := e.add(openAICompatible("Added in the app"))
	entries := []config.ModelProvider{fileEntry("main", "From file", leakyKey), fileEntry("second", "Also from file", "")}
	if err := e.svc.Provision(e.ctx(), entries); err != nil {
		t.Fatal(err)
	}
	if list, _ := e.svc.List(e.ctx()); len(list) != 3 {
		t.Fatalf("providers = %d, want 3", len(list))
	}
	if err := e.svc.Provision(e.ctx(), entries[1:]); err != nil {
		t.Fatal(err)
	}
	list, _ := e.svc.List(e.ctx())
	var labels []string
	for _, p := range list {
		labels = append(labels, p.Label)
	}
	if len(list) != 2 || labels[0] != "Added in the app" || labels[1] != "Also from file" {
		t.Errorf("labels = %q", labels)
	}
	_, named, err := e.svc.ProviderSettings(e.ctx(), claims.ModelSettings{Provider: "anthropic"}, StoredModel(ProvisionedUID("main"), "llama"))
	var gone *claims.UnavailableError
	if !named || !errors.As(err, &gone) || gone.Reason != "the model provider this run asked for no longer exists" {
		t.Errorf("a run on the removed provider = %v %v", named, err)
	}
	if err := e.svc.Provision(e.ctx(), nil); err != nil {
		t.Fatal(err)
	}
	if list, _ := e.svc.List(e.ctx()); len(list) != 1 || list[0].ID != byAdmin {
		t.Errorf("providers after emptying the file = %+v", list)
	}
	if n := len(e.d.AuditEvents(t, "model_provider.delete")); n != 2 {
		t.Errorf("%d delete events, want 2", n)
	}
}

func TestAProviderFromTheFileCannotBeChangedOrRemovedInTheApp(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	if err := e.svc.Provision(e.ctx(), []config.ModelProvider{fileEntry("main", "From file", leakyKey)}); err != nil {
		t.Fatal(err)
	}
	id := e.onlyProvider().ID
	e.problem(e.do(http.MethodPatch, "/"+id, `{"label":"mine"}`), http.StatusConflict, "provisioned")
	e.problem(e.do(http.MethodPatch, "/"+id, `{"api_key":"sk-new"}`), http.StatusConflict, "provisioned")
	e.problem(e.do(http.MethodDelete, "/"+id, ""), http.StatusConflict, "provisioned")
	list := e.do(http.MethodGet, "", "")
	providers, _ := list.body["providers"].([]any)
	if len(providers) != 1 || providers[0].(map[string]any)["provisioned"] != true {
		t.Errorf("list = %s", list.raw)
	}
	added := e.add(openAICompatible("Added in the app"))
	if r := e.do(http.MethodDelete, "/"+added, ""); r.status != http.StatusNoContent {
		t.Errorf("remove an app provider = %d %s", r.status, r.raw)
	}
}

func TestProvisioningAgainChangesOnlyWhatChanged(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	e.allowVLLM(e.ctx())
	entry := fileEntry("main", "From file", leakyKey)
	if err := e.svc.Provision(e.ctx(), []config.ModelProvider{entry}); err != nil {
		t.Fatal(err)
	}
	first := e.onlyProvider()
	sealedFirst := e.storedKey(first.ID)
	if err := e.svc.Provision(e.ctx(), []config.ModelProvider{entry}); err != nil {
		t.Fatal(err)
	}
	again := e.onlyProvider()
	if !again.UpdatedAt.Equal(first.UpdatedAt) || !bytes.Equal(sealedFirst, e.storedKey(first.ID)) || len(e.d.AuditEvents(t, "model_provider.update")) != 0 {
		t.Error("the same file changed the provider")
	}

	entry.Label, entry.Models = "Renamed", []string{"llama"}
	if err := e.svc.Provision(e.ctx(), []config.ModelProvider{entry}); err != nil {
		t.Fatal(err)
	}
	renamed := e.onlyProvider()
	if renamed.ID != first.ID || renamed.Label != "Renamed" || len(renamed.Models) != 1 || !bytes.Equal(sealedFirst, e.storedKey(first.ID)) {
		t.Errorf("after a rename = %+v", renamed)
	}

	entry.Key = datasource.NewSecret(leakyKey + "-rotated")
	if err := e.svc.Provision(e.ctx(), []config.ModelProvider{entry}); err != nil {
		t.Fatal(err)
	}
	settings, _, err := e.svc.ProviderSettings(e.ctx(), claims.ModelSettings{Provider: "anthropic"}, StoredModel(ProvisionedUID("main"), "llama"))
	if err != nil || settings.APIKey != leakyKey+"-rotated" || bytes.Equal(sealedFirst, e.storedKey(first.ID)) {
		t.Errorf("after a new key: %+v %v", settings, err)
	}

	entry.Key = datasource.Secret{}
	entry.Kind, entry.BaseURL = KindOpenAICompatible, "http://other.example.com/v1"
	if err := e.svc.Provision(e.ctx(), []config.ModelProvider{entry}); err != nil {
		t.Fatal(err)
	}
	if p := e.onlyProvider(); p.KeySet || p.BaseURL != "http://other.example.com/v1" {
		t.Errorf("after dropping the key = %+v", p)
	}
}

func TestAKeyThatCannotBeReadWithTheCurrentSecretKeyIsSealedAgain(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	e.allowVLLM(e.ctx())
	entry := fileEntry("main", "From file", leakyKey)
	if err := e.svc.Provision(e.ctx(), []config.ModelProvider{entry}); err != nil {
		t.Fatal(err)
	}
	e.svc.key = sealed.Key([]byte(otherKey))
	if err := e.svc.Provision(e.ctx(), []config.ModelProvider{entry}); err != nil {
		t.Fatal(err)
	}
	settings, _, err := e.svc.ProviderSettings(e.ctx(), claims.ModelSettings{Provider: "anthropic"}, StoredModel(ProvisionedUID("main"), "llama"))
	if err != nil || settings.APIKey != leakyKey {
		t.Errorf("settings = %+v %v", settings, err)
	}
}

func TestABadEntryIsRefusedByNameWithoutItsKey(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	e.add(openAICompatible("Taken"))
	good := fileEntry("good", "Good", leakyKey)
	cases := []struct {
		name  string
		entry config.ModelProvider
		want  string
	}{
		{"kind", config.ModelProvider{UID: "bad", Kind: "gemini", Label: "L", Models: []string{"m"}, Key: datasource.NewSecret(leakyKey)}, "kind: must be one of"},
		{"label", config.ModelProvider{UID: "bad", Kind: KindOpenAI, Label: " ", Models: []string{"m"}, Key: datasource.NewSecret(leakyKey)}, "label: must be 1 to 60 characters"},
		{"address", config.ModelProvider{UID: "bad", Kind: KindOpenAICompatible, Label: "L", Models: []string{"m"}}, "baseUrl: is required"},
		{"effort", config.ModelProvider{UID: "bad", Kind: KindOpenAI, Label: "L", Models: []string{"m"}, DefaultEffort: "turbo", Key: datasource.NewSecret(leakyKey)}, "defaultEffort: must be one of"},
		{"models", config.ModelProvider{UID: "bad", Kind: KindOpenAI, Label: "L", Models: numberedModels(51), Key: datasource.NewSecret(leakyKey)}, "models: must list at most 50 models"},
		{"missing key", config.ModelProvider{UID: "bad", Kind: KindAnthropic, Label: "L", Models: []string{"m"}}, "secretEnv or secretFile: is required for this kind of provider"},
		{"key with a newline", config.ModelProvider{UID: "bad", Kind: KindOpenAI, Label: "L", Models: []string{"m"}, Key: datasource.NewSecret("a\n" + leakyKey)}, "secretEnv or secretFile: must be 1 to 4096 characters on one line"},
		{"label of an app provider", fileEntry("bad", "taken", ""), `label: "taken" is already used`},
	}
	for _, tc := range cases {
		err := e.svc.Provision(e.ctx(), []config.ModelProvider{good, tc.entry})
		if err == nil || !strings.Contains(err.Error(), `model provider "bad": `) || !strings.Contains(err.Error(), tc.want) || strings.Contains(err.Error(), leakyKey) {
			t.Errorf("%s: err = %v, want %q", tc.name, err, tc.want)
		}
	}
	if list, _ := e.svc.List(e.ctx()); len(list) != 1 {
		t.Errorf("a refused file left %d providers, want only the app's", len(list))
	}
}

func numberedModels(n int) []string {
	models := make([]string, n)
	for i := range models {
		models[i] = "model-" + strconv.Itoa(i)
	}
	return models
}

func TestAnEntryNeedsTheSecretKeyAndRoomButNoEnvironmentProvider(t *testing.T) {
	t.Parallel()
	t.Run("no environment provider", func(t *testing.T) {
		t.Parallel()
		e := newEnv(t, func(o *options) { o.env = catalogue.Input{} })
		e.allowVLLM(e.ctx())
		if err := e.svc.Provision(e.ctx(), []config.ModelProvider{fileEntry("main", "L", "")}); err != nil {
			t.Fatalf("err = %v", err)
		}
		offered, err := e.svc.For(e.ctx())
		if want := StoredModel(ProvisionedUID("main"), "llama"); err != nil || offered.DefaultModel() != want {
			t.Errorf("default model = %q %v, want %q", offered.DefaultModel(), err, want)
		}
	})
	t.Run("secret key", func(t *testing.T) {
		t.Parallel()
		e := newEnv(t, func(o *options) { o.key = sealed.Key(nil) })
		if err := e.svc.Provision(e.ctx(), []config.ModelProvider{fileEntry("main", "L", leakyKey)}); !errors.Is(err, ErrNoSecretKey) {
			t.Errorf("err = %v", err)
		}
	})
	t.Run("room", func(t *testing.T) {
		t.Parallel()
		e := newEnv(t)
		var entries []config.ModelProvider
		for i := range MaxProviders + 1 {
			entries = append(entries, fileEntry("p"+strings.Repeat("x", i), "label "+strings.Repeat("x", i), ""))
		}
		if err := e.svc.Provision(e.ctx(), entries); !errors.Is(err, ErrTooMany) {
			t.Errorf("err = %v", err)
		}
	})
}

func TestAFileUIDThatAnAppProviderAlreadyHoldsIsRefused(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	e.d.Exec(t, `INSERT INTO model_providers (id, workspace_id, uid, kind, label, base_url, models) VALUES (gen_random_uuid(), $1, $2, 'openai_compatible', 'raw', $3, ARRAY['llama'])`, serverWS.ID, ProvisionedUID("main"), vllm)
	err := e.svc.Provision(e.ctx(), []config.ModelProvider{fileEntry("main", "L", "")})
	if err == nil || !strings.Contains(err.Error(), `model provider "main": uid: is already used by a model provider added in the app`) {
		t.Errorf("err = %v", err)
	}
}

func TestAProvisionedKeyNeverLeavesTheServer(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	rotated, refused := leakyKey+"-rotated", leakyKey+"-bad"
	var errs []string
	provision := func(entries ...config.ModelProvider) {
		if err := e.svc.Provision(e.ctx(), entries); err != nil {
			errs = append(errs, err.Error())
		}
	}
	provision(fileEntry("main", "From file", leakyKey))
	provision(fileEntry("main", "From file", rotated), config.ModelProvider{UID: "bad", Kind: KindOpenAI, Label: " ", Models: []string{"m"}, Key: datasource.NewSecret(refused)})
	provision(fileEntry("main", "From file", rotated))
	id := e.onlyProvider().ID
	e.do(http.MethodGet, "", "")
	e.do(http.MethodPatch, "/"+id, `{"api_key":"`+leakyKey+`-edit"}`)
	e.do(http.MethodDelete, "/"+id, "")
	provision()

	var audited strings.Builder
	for _, action := range []string{"model_provider.create", "model_provider.update", "model_provider.delete"} {
		for _, ev := range e.d.AuditEvents(t, action) {
			raw, _ := json.Marshal(ev)
			audited.Write(raw)
		}
	}
	surfaces := map[string]string{"responses": strings.Join(e.seen, "\n"), "logs": e.logs.String(), "audit": audited.String(), "errors": strings.Join(errs, "\n")}
	for name, text := range surfaces {
		for _, secret := range []string{leakyKey, rotated, refused} {
			if strings.Contains(text, secret) {
				t.Errorf("%s contain %q", name, secret)
			}
		}
	}
	if surfaces["audit"] == "" || surfaces["responses"] == "" || surfaces["errors"] == "" {
		t.Error("the leak check read nothing")
	}
}

func TestAnAddressTheAppWouldRefuseStopsTheStart(t *testing.T) {
	t.Parallel()
	pattern, err := domains.ParsePattern("*.internal.example.com")
	if err != nil {
		t.Fatal(err)
	}
	e := newEnv(t, func(o *options) { o.lock = allowlist.Lock{Locked: true, Domains: domains.List{pattern}} })
	entry := fileEntry("main", "From file", "")
	entry.BaseURL = "http://stranger.example.org/v1"
	if err := e.svc.Provision(e.ctx(), []config.ModelProvider{entry}); !isInvalidIn(err, "baseUrl") {
		t.Errorf("a host that is not on the list = %v", err)
	}
	entry.BaseURL = "http://10.0.0.5:8000/v1"
	if err := e.svc.Provision(e.ctx(), []config.ModelProvider{entry}); !isInvalidIn(err, "baseUrl") {
		t.Errorf("an address with no domain name = %v", err)
	}
	if list, _ := e.svc.List(e.ctx()); len(list) != 0 {
		t.Errorf("%d providers were stored", len(list))
	}
	entry.BaseURL = vllm
	if err := e.svc.Provision(e.ctx(), []config.ModelProvider{entry}); err != nil {
		t.Fatal(err)
	}
	entry.BaseURL = "http://stranger.example.org/v1"
	if err := e.svc.Provision(e.ctx(), []config.ModelProvider{entry}); !isInvalidIn(err, "baseUrl") {
		t.Errorf("a changed address = %v", err)
	}
	if p := e.onlyProvider(); p.BaseURL != vllm {
		t.Errorf("the address became %s", p.BaseURL)
	}
}

func isInvalidIn(err error, field string) bool {
	var invalid *InvalidError
	if !errors.As(err, &invalid) {
		return false
	}
	for _, f := range invalid.Fields {
		if f.Field == field {
			return true
		}
	}
	return false
}

func (e *env) labels() map[string]string {
	e.t.Helper()
	list, err := e.svc.List(e.ctx())
	if err != nil {
		e.t.Fatal(err)
	}
	out := make(map[string]string, len(list))
	for _, p := range list {
		out[p.UID] = p.Label
	}
	return out
}

func TestEntriesThatSwapOrChainLabelsStartTogether(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	a, b, c := ProvisionedUID("a"), ProvisionedUID("b"), ProvisionedUID("c")
	if err := e.svc.Provision(e.ctx(), []config.ModelProvider{fileEntry("a", "Prod", ""), fileEntry("b", "Staging", "")}); err != nil {
		t.Fatal(err)
	}
	if err := e.svc.Provision(e.ctx(), []config.ModelProvider{fileEntry("a", "Staging", ""), fileEntry("b", "Prod", "")}); err != nil {
		t.Fatalf("a swap = %v", err)
	}
	if got := e.labels(); got[a] != "Staging" || got[b] != "Prod" {
		t.Errorf("after a swap = %v", got)
	}
	if err := e.svc.Provision(e.ctx(), []config.ModelProvider{fileEntry("a", "Prod", ""), fileEntry("b", "Other", ""), fileEntry("c", "Staging", "")}); err != nil {
		t.Fatalf("a chain = %v", err)
	}
	if got := e.labels(); got[a] != "Prod" || got[b] != "Other" || got[c] != "Staging" {
		t.Errorf("after a chain = %v", got)
	}
	if err := e.svc.Provision(e.ctx(), []config.ModelProvider{fileEntry("a", "prod", ""), fileEntry("b", "OTHER", ""), fileEntry("c", "Staging", "")}); err != nil {
		t.Fatalf("a change of case = %v", err)
	}
	if got := e.labels(); got[a] != "prod" || got[b] != "OTHER" {
		t.Errorf("after a change of case = %v", got)
	}
}

func TestTwoEntriesCannotShareALabelAndAnAppProviderKeepsItsOwn(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	e.add(openAICompatible("Added in the app"))
	if err := e.svc.Provision(e.ctx(), []config.ModelProvider{fileEntry("a", "One", ""), fileEntry("b", "Two", "")}); err != nil {
		t.Fatal(err)
	}
	for name, entries := range map[string][]config.ModelProvider{
		"two entries":         {fileEntry("a", "One", ""), fileEntry("b", "one", "")},
		"an app provider":     {fileEntry("a", "added in the app", ""), fileEntry("b", "Two", "")},
		"a swap and a repeat": {fileEntry("a", "Two", ""), fileEntry("b", "Two", "")},
	} {
		err := e.svc.Provision(e.ctx(), entries)
		if err == nil || !strings.Contains(err.Error(), "is already used by another model provider") {
			t.Errorf("%s: err = %v", name, err)
		}
	}
	got := e.labels()
	if got[ProvisionedUID("a")] != "One" || got[ProvisionedUID("b")] != "Two" || len(got) != 3 {
		t.Errorf("a refused file changed %v", got)
	}
}

func TestAModelDroppedFromTheFileIsRemovedAndWarnedOfWhileAgentsNameIt(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	entry := fileEntry("main", "From file", leakyKey)
	if err := e.svc.Provision(e.ctx(), []config.ModelProvider{entry}); err != nil {
		t.Fatal(err)
	}
	uid := ProvisionedUID("main")
	agent := e.oneID(`INSERT INTO agents (workspace_id, name, owner_kind, owner_id, instructions, cost_cap_usd, model, kind) VALUES ($1, 'Watcher', 'user', $2, 'watch', 5, $3, 'custom') RETURNING id`, serverWS.ID, e.admin.ID, StoredModel(uid, "qwen"))
	e.d.Exec(t, `INSERT INTO agent_triggers (workspace_id, agent_id, kind, filter) VALUES ($1, $2, 'event', '{}')`, serverWS.ID, agent)
	chat := e.oneID(`INSERT INTO conversations (workspace_id, subject_kind, visibility, owner_kind, owner_id) VALUES ($1, 'home', 'private', 'user', $2) RETURNING id`, serverWS.ID, e.admin.ID)
	e.d.Exec(t, `INSERT INTO messages (workspace_id, conversation_id, state, author_kind, author_id, author_name, body, refs, model) SELECT $1, $2, 'queued', 'user', owner_id, 'Ada', 'why', '{"run_kind":"ask"}', $3 FROM conversations WHERE id = $2`, serverWS.ID, chat, StoredModel(uid, "qwen"))

	entry.Models = []string{"llama"}
	if err := e.svc.Provision(e.ctx(), []config.ModelProvider{entry}); err != nil {
		t.Fatalf("dropping a model that something names = %v", err)
	}
	if p := e.onlyProvider(); !slices.Equal(p.Models, []string{"llama"}) {
		t.Errorf("models = %v", p.Models)
	}
	record := e.logs.Find(t, "provisioned model dropped while custom agents name it")
	if record["level"] != "WARN" || record["uid"] != uid || record["model"] != "qwen" || record["agents"] != float64(1) || record["triggers"] != float64(1) {
		t.Errorf("warning = %v", record)
	}
	e.logs.AssertAbsent(t, leakyKey)
}
