package modelproviders

import (
	"errors"
	"net/http"
	"strings"
	"testing"

	"github.com/observebase/observebase/internal/claims"
	"github.com/observebase/observebase/internal/config"
	"github.com/observebase/observebase/internal/datasource"
	"github.com/observebase/observebase/internal/egress/allowlist"
	"github.com/observebase/observebase/internal/egress/domains"
	"github.com/observebase/observebase/internal/llm/listing"
)

func lockedTo(t *testing.T, hosts ...string) func(*options) {
	t.Helper()
	var list domains.List
	for _, host := range hosts {
		pattern, err := domains.ParsePattern(host)
		if err != nil {
			t.Fatal(err)
		}
		list = append(list, pattern)
	}
	return func(o *options) { o.lock = allowlist.Lock{Locked: true, Domains: list} }
}

const defaultAnthropic = `{"kind":"anthropic","label":"Claude","api_key":"` + leakyKey + `","models":["claude-sonnet-5-5"]}`

func TestALockedAllowlistAlsoDecidesAboutAProvidersDefaultAddress(t *testing.T) {
	t.Parallel()
	for kind, host := range map[string]string{KindAnthropic: "api.anthropic.com", KindOpenAI: "api.openai.com"} {
		t.Run(kind, func(t *testing.T) {
			t.Parallel()
			body := strings.Replace(defaultAnthropic, `"kind":"anthropic"`, `"kind":"`+kind+`"`, 1)
			none := newEnv(t, lockedTo(t))
			refused := none.do(http.MethodPost, "", body)
			none.problem(refused, http.StatusForbidden, "outbound_domain_not_allowed")
			if message, _ := refused.body["error"].(string); message != host+" is not on the outbound allowlist." {
				t.Errorf("the refusal says %q", message)
			}
			if list, _ := none.svc.List(none.ctx()); len(list) != 0 {
				t.Errorf("%d providers were stored", len(list))
			}
			listed := newEnv(t, lockedTo(t, host))
			listed.add(body)
		})
	}
	t.Run("an open allowlist needs no entry for it", func(t *testing.T) {
		t.Parallel()
		e := newEnv(t)
		id := e.add(defaultAnthropic)
		if _, _, err := e.svc.ProviderSettings(e.ctx(), claims.ModelSettings{}, StoredModel(uidOf(e, id), "claude-sonnet-5-5")); err != nil {
			t.Errorf("a run on it = %v", err)
		}
	})
}

func TestAnEditToTheDefaultAddressIsCheckedAgainstALockedAllowlist(t *testing.T) {
	t.Parallel()
	e := newEnv(t, lockedTo(t, "gateway.example.com"))
	id := e.add(strings.Replace(defaultAnthropic, `"label"`, `"base_url":"https://gateway.example.com","label"`, 1))
	e.problem(e.do(http.MethodPatch, "/"+id, `{"base_url":""}`), http.StatusForbidden, "outbound_domain_not_allowed")
	if p := e.onlyProvider(); p.BaseURL != "https://gateway.example.com" {
		t.Errorf("the address became %q", p.BaseURL)
	}
	if r := e.do(http.MethodPatch, "/"+id, `{"label":"Renamed"}`); r.status != http.StatusOK {
		t.Errorf("rename = %d %s", r.status, r.raw)
	}
}

func TestAnAppProviderWithItsDefaultAddressIsNotCalledOnceTheAllowlistIsLockedWithoutIt(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	id := e.add(defaultAnthropic)
	stored := StoredModel(uidOf(e, id), "claude-sonnet-5-5")
	e.domains = allowlist.New(e.d.DB, allowlist.Lock{Locked: true}, e.logger)
	e.svc.domains, e.svc.outboundLocked, e.svc.env.Provider = e.domains, true, ""

	refused := func(what string, err error) {
		t.Helper()
		var gone *claims.UnavailableError
		if !errors.As(err, &gone) || !strings.Contains(gone.Reason, "api.anthropic.com is not on the outbound allowlist") {
			t.Errorf("%s = %v", what, err)
		}
	}
	_, _, err := e.svc.ProviderSettings(e.ctx(), claims.ModelSettings{}, stored)
	refused("a run on its model", err)
	_, _, err = e.svc.ProviderSettings(e.ctx(), claims.ModelSettings{}, "")
	refused("a run on the workspace default", err)
	_, _, err = e.svc.DefaultSettings(e.ctx(), claims.ModelSettings{})
	refused("a draft", err)

	row, err := e.d.Queries().GetModelProviderByUID(e.ctx(), uidOf(e, id))
	if err != nil {
		t.Fatal(err)
	}
	var failure *listing.Failure
	if _, err := e.svc.requestOf(e.ctx(), row); !errors.As(err, &failure) || failure.Code != listing.FailureRefused {
		t.Errorf("listing its models = %v", err)
	}
}

func TestAProviderFromTheFileKeepsItsDefaultAddressUnderALockedAllowlist(t *testing.T) {
	t.Parallel()
	e := newEnv(t, lockedTo(t))
	entry := config.ModelProvider{UID: "main", Kind: KindAnthropic, Label: "Claude", Models: []string{"claude-sonnet-5-5"}, Key: datasource.NewSecret(leakyKey)}
	if err := e.svc.Provision(e.ctx(), []config.ModelProvider{entry}); err != nil {
		t.Fatal(err)
	}
	if _, _, err := e.svc.ProviderSettings(e.ctx(), claims.ModelSettings{}, StoredModel(ProvisionedUID("main"), "claude-sonnet-5-5")); err != nil {
		t.Errorf("a run on it = %v", err)
	}
}

func TestAFileProviderWhoseDomainIsNotAllowedYetIsNamedAtTheStart(t *testing.T) {
	t.Parallel()
	for _, allowed := range []bool{false, true} {
		e := newEnv(t)
		if allowed {
			e.allowVLLM(e.ctx())
		}
		if err := e.svc.Provision(e.ctx(), []config.ModelProvider{fileEntry("main", "From file", "")}); err != nil {
			t.Fatal(err)
		}
		warned := strings.Contains(e.logs.String(), "a model provider from the file cannot be called until an Admin allows its domain")
		if warned == allowed || !allowed && !strings.Contains(e.logs.String(), "vllm.internal.example.com") {
			t.Errorf("with the domain allowed %v the start logs %s", allowed, e.logs)
		}
	}
}
