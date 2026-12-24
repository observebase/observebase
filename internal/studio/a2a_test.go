package studio

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"sync"
	"testing"

	"github.com/jackc/pgx/v5/pgtype"

	"github.com/observebase/observebase/internal/a2a"
	"github.com/observebase/observebase/internal/a2a/a2atest"
	"github.com/observebase/observebase/internal/auth"
	"github.com/observebase/observebase/internal/db/dbsqlc"
	"github.com/observebase/observebase/internal/egress"
	"github.com/observebase/observebase/internal/egress/domains"
	"github.com/observebase/observebase/internal/egress/egresstest"
	"github.com/observebase/observebase/internal/folders"
	"github.com/observebase/observebase/internal/httpapi"
	"github.com/observebase/observebase/internal/lifecycle"
	"github.com/observebase/observebase/internal/revisions"
	"github.com/observebase/observebase/internal/sealed"
)

const testSecret = "tok-very-secret-value"

type allowHosts []string

func (a allowHosts) Allowed(context.Context) (domains.List, error) {
	var list domains.List
	for _, h := range a {
		p, err := domains.ParsePattern(h)
		if err != nil {
			return nil, err
		}
		list = append(list, p)
	}
	return list, nil
}

func (e *env) withA2A(script a2atest.Script, allow ...string) *a2atest.Agent {
	e.t.Helper()
	if allow == nil {
		allow = []string{a2atest.Host}
	}
	fake := a2atest.New(e.t, script)
	e.service.Key = sealed.Key(bytes.Repeat([]byte{7}, 32))
	e.service.Egress = fake.Serve(e.t, allowHosts(allow))
	return fake
}

func a2aInput(fake *a2atest.Agent, auth a2a.AuthKind, secret string) Input {
	in := Input{A2A: &A2AInput{CardURL: fake.CardURL(), AuthKind: string(auth), AllowPrivate: true}}
	if secret != "" {
		in.A2A.Secret = ptr(secret)
	}
	return in
}

func TestAnAdminAddsAnA2AAgentFromItsCardWithItsSecretSealed(t *testing.T) {
	e := newEnv(t)
	fake := e.withA2A(a2atest.Script{Bearer: testSecret, Binding: a2a.BindingHTTPJSON})
	got := e.create("Ada", a2aInput(fake, a2a.AuthBearer, testSecret))

	if got.Name != "Fake agent" || got.Protocol != ProtocolA2A || got.State != StateActive || got.ObservationID == "" {
		t.Fatalf("added %+v", got)
	}
	want := A2A{
		CardURL: fake.CardURL(), Binding: string(a2a.BindingHTTPJSON), EndpointURL: "https://" + a2atest.Host + a2atest.RESTPath,
		AuthKind: string(a2a.AuthBearer), SecretSet: true, Role: string(auth.RoleViewer), WriteMode: WritePropose, AllowPrivate: true,
	}
	have := *got.A2A
	have.Skills, have.CardFetchedAt = nil, want.CardFetchedAt
	if fmt.Sprint(have) != fmt.Sprint(want) {
		t.Errorf("a2a %+v, want %+v", have, want)
	}
	if len(got.A2A.Skills) != 1 || got.A2A.Skills[0].ID != "investigate" || got.A2A.CardFetchedAt.IsZero() {
		t.Errorf("skills %+v fetched %v", got.A2A.Skills, got.A2A.CardFetchedAt)
	}
	if want := []Action{ActionUpdate, ActionPause, ActionRun, ActionDelete}; fmt.Sprint(got.AllowedActions) != fmt.Sprint(want) {
		t.Errorf("an Admin may %v, want %v", got.AllowedActions, want)
	}

	row, err := e.service.store.get(t.Context(), e.id(got))
	if err != nil {
		t.Fatal(err)
	}
	if bytes.Contains(row.Secret, []byte(testSecret)) {
		t.Fatal("the secret is stored in the clear")
	}
	if _, err := e.service.Key.Open(t.Context(), sealed.PurposeA2AAgentSecret, pgtype.UUID{Bytes: [16]byte{1}, Valid: true}, row.Secret); err == nil {
		t.Error("the secret opens for another row's id")
	}
	opened, err := e.service.A2AAuth(t.Context(), row)
	if err != nil || opened != (a2a.Auth{Kind: a2a.AuthBearer, Secret: testSecret}) {
		t.Errorf("A2AAuth = %+v, %v", opened, err)
	}
	if audit := e.scalar(`SELECT coalesce(string_agg(data::text, ' '), '') FROM audit_events`); strings.Contains(audit, testSecret) {
		t.Errorf("the audit trail holds the secret: %s", audit)
	}
}

func TestOnlyAnAdminAddsChangesOrRemovesAnA2AAgent(t *testing.T) {
	e := newEnv(t)
	fake := e.withA2A(a2atest.Script{})
	for _, who := range []string{"Ed", "Vic"} {
		if _, err := e.service.Create(t.Context(), e.users[who], a2aInput(fake, "", "")); !errors.Is(err, folders.ErrForbidden) {
			t.Errorf("%s adds: %v, want forbidden", who, err)
		}
	}
	got := e.create("Ada", a2aInput(fake, "", ""))
	id := e.id(got)
	demoted := e.users["Ada"]
	demoted.Role = auth.RoleEditor
	if _, err := e.service.Update(t.Context(), demoted, id, Patch{Name: ptr("Renamed")}); !errors.Is(err, folders.ErrForbidden) {
		t.Errorf("its owner, no longer an Admin, changes it: %v", err)
	}
	if err := e.service.Delete(t.Context(), demoted, id); !errors.Is(err, folders.ErrForbidden) {
		t.Errorf("its owner, no longer an Admin, deletes it: %v", err)
	}
	if _, err := e.service.Pause(t.Context(), demoted, id); err == nil {
		t.Error("its owner, no longer an Admin, pauses it")
	}
	admin := e.users["Ada"]
	if err := e.service.Delete(t.Context(), admin, id); err != nil {
		t.Errorf("an Admin deletes it: %v", err)
	}
}

func TestADeletedA2AAgentDropsItsSecretAndFreesItsPlace(t *testing.T) {
	e := newEnv(t)
	fake := e.withA2A(a2atest.Script{Bearer: testSecret, Binding: a2a.BindingHTTPJSON})
	for i := range MaxA2AAgents - 1 {
		e.d.Exec(t, `INSERT INTO agents (workspace_id, name, owner_kind, owner_id, cost_cap_usd, protocol, card_url, endpoint_url, kind) VALUES ('00000000-0000-0000-0000-000000000001', $1, 'user', $2, 1, 'a2a', 'https://a.example', 'https://a.example/a2a', 'a2a')`, fmt.Sprintf("agent %d", i), e.users["Ada"].ID)
	}
	gone := e.create("Ada", a2aInput(fake, a2a.AuthBearer, testSecret))
	if err := e.service.Delete(t.Context(), e.users["Ada"], e.id(gone)); err != nil {
		t.Fatal(err)
	}
	if got := e.scalar(`SELECT concat_ws('|', name, (secret IS NULL)::text, (deleted_at IS NOT NULL)::text) FROM agents WHERE id = $1::uuid`, gone.ID); got != "Fake agent|true|true" {
		t.Errorf("the deleted A2A agent's row = %s, want its name with no secret, marked deleted", got)
	}
	read, err := e.service.Get(t.Context(), e.users["Ada"], e.id(gone))
	if err != nil || read.DeletedAt == nil || read.A2A == nil || read.A2A.SecretSet || len(read.AllowedActions) != 0 {
		t.Errorf("an Admin reads the deleted A2A agent as %+v, %v, want it deleted with no secret and nothing allowed", read, err)
	}
	if may, err := e.service.MayRunA2A(t.Context(), e.users["Ada"], e.id(gone)); err != nil || may {
		t.Errorf("MayRunA2A on the deleted agent = %v, %v, want false", may, err)
	}
	again := e.create("Ada", a2aInput(fake, a2a.AuthBearer, testSecret))
	if again.Name != "Fake agent" {
		t.Errorf("the agent added again is named %q", again.Name)
	}
}

func TestTheTwentyFirstA2AAgentIsRefused(t *testing.T) {
	e := newEnv(t)
	fake := e.withA2A(a2atest.Script{})
	for i := range MaxA2AAgents {
		e.d.Exec(t, `INSERT INTO agents (workspace_id, name, owner_kind, owner_id, cost_cap_usd, protocol, card_url, endpoint_url, kind) VALUES ('00000000-0000-0000-0000-000000000001', $1, 'user', $2, 1, 'a2a', 'https://a.example', 'https://a.example/a2a', 'a2a')`, fmt.Sprintf("agent %d", i), e.users["Ada"].ID)
	}
	_, err := e.service.Create(t.Context(), e.users["Ada"], a2aInput(fake, "", ""))
	wantInvalid(t, err, CodeA2ALimit)
	if n := e.scalar(`SELECT count(*)::text FROM observations`); n != "0" {
		t.Errorf("a refused add left %s observations", n)
	}
}

func TestACardTheServerCannotUseIsRefusedWithACode(t *testing.T) {
	cards := map[string]string{
		"/grpc.json":    `{"name":"G","supportedInterfaces":[{"url":"https://agent.example/grpc","protocolBinding":"GRPC","protocolVersion":"1.0"}]}`,
		"/invalid.json": `{"name":`,
	}
	handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		card, ok := cards[r.URL.Path]
		if !ok {
			http.Error(w, "down", http.StatusBadGateway)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(card))
	})
	cases := []struct {
		name string
		in   A2AInput
		code string
	}{
		{"gRPC only", A2AInput{CardURL: "https://agent.example/grpc.json", AllowPrivate: true}, CodeA2ANoBinding},
		{"not JSON", A2AInput{CardURL: "https://agent.example/invalid.json", AllowPrivate: true}, CodeA2ACardInvalid},
		{"server error", A2AInput{CardURL: "https://agent.example/missing.json", AllowPrivate: true}, CodeA2ACardUnreachable},
		{"off the allowlist", A2AInput{CardURL: "https://elsewhere.example/card.json", AllowPrivate: true}, CodeA2ACardRefused},
		{"plain http", A2AInput{CardURL: "http://agent.example/grpc.json"}, CodeA2ACardRefused},
		{"a private address", A2AInput{CardURL: "https://agent.example/grpc.json"}, CodeA2ACardRefused},
	}
	e := newEnv(t)
	e.service.Key = sealed.Key(bytes.Repeat([]byte{7}, 32))
	e.service.Egress = egresstest.NewClient(t, allowHosts{"agent.example"}, handler, "agent.example", "elsewhere.example")
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			_, err := e.service.Create(t.Context(), e.users["Ada"], Input{A2A: &c.in})
			wantInvalid(t, err, c.code)
		})
	}

	fake := e.withA2A(a2atest.Script{})
	_, err := e.service.Create(t.Context(), e.users["Ada"], a2aInput(fake, a2a.AuthAPIKey, testSecret))
	wantInvalid(t, err, CodeA2AAuthNotOffered)
	var refused *InvalidInputError
	if errors.As(err, &refused) && strings.Contains(refused.Message, testSecret) {
		t.Errorf("the refusal echoes the secret: %s", refused.Message)
	}
}

func TestAnA2AAgentRefusesWhatOnlyTheObserverUses(t *testing.T) {
	e := newEnv(t)
	fake := e.withA2A(a2atest.Script{})
	for name, change := range map[string]func(*Input){
		"instructions": func(in *Input) { in.Instructions = "Watch checkout" },
		"tools":        func(in *Input) { in.Tools = []string{"query_range"} },
		"model":        func(in *Input) { in.Model = ptr("m") },
		"budget":       func(in *Input) { in.MonthlyCapUSD = ptr(5.0) },
	} {
		in := a2aInput(fake, "", "")
		change(&in)
		_, err := e.service.Create(t.Context(), e.users["Ada"], in)
		if wantCode := CodeInvalid; !isInvalid(err, wantCode) {
			t.Errorf("%s: %v, want %s", name, err, wantCode)
		}
	}
	got := e.create("Ada", a2aInput(fake, "", ""))
	if _, err := e.service.Update(t.Context(), e.users["Ada"], e.id(got), Patch{Instructions: ptr("x")}); !isInvalid(err, CodeInvalid) {
		t.Errorf("patching instructions: %v", err)
	}
	saved := e.create("Ed", basic("Checkout"))
	if _, err := e.service.Update(t.Context(), e.users["Ed"], e.id(saved), Patch{A2A: &A2APatch{Role: ptr("editor")}}); !isInvalid(err, CodeInvalid) {
		t.Errorf("an A2A field on a custom agent: %v", err)
	}
}

func isInvalid(err error, code string) bool {
	var invalid *InvalidInputError
	return errors.As(err, &invalid) && invalid.Code == code
}

func TestAnAdminChangesAnA2AAgentAndItsCredentialIsSealedAgain(t *testing.T) {
	e := newEnv(t)
	fake := e.withA2A(a2atest.Script{OAuth: &a2atest.OAuth{ClientID: "client", Secret: testSecret, Token: "t"}})
	added := e.create("Ada", a2aInput(fake, a2a.AuthNone, ""))
	id := e.id(added)

	if _, err := e.service.Update(t.Context(), e.users["Ada"], id, Patch{A2A: &A2APatch{AuthKind: ptr(string(a2a.AuthOAuth2ClientCredentials)), Secret: ptr(testSecret)}}); !isInvalid(err, CodeInvalid) {
		t.Errorf("OAuth without a client id: %v", err)
	}
	got, err := e.service.Update(t.Context(), e.users["Ada"], id, Patch{
		Name: ptr("Triage"),
		A2A:  &A2APatch{AuthKind: ptr(string(a2a.AuthOAuth2ClientCredentials)), Secret: ptr(testSecret), ClientID: ptr("client"), Role: ptr("editor"), WriteMode: ptr(WriteDirect)},
	})
	if err != nil {
		t.Fatal(err)
	}
	if got.Name != "Triage" || got.A2A.AuthKind != string(a2a.AuthOAuth2ClientCredentials) || !got.A2A.SecretSet || got.A2A.Role != "editor" || got.A2A.WriteMode != WriteDirect {
		t.Errorf("changed %+v %+v", got, got.A2A)
	}
	row, err := e.service.store.get(t.Context(), id)
	if err != nil {
		t.Fatal(err)
	}
	if opened, err := e.service.A2AAuth(t.Context(), row); err != nil || opened != (a2a.Auth{Kind: a2a.AuthOAuth2ClientCredentials, Secret: testSecret, ClientID: "client"}) {
		t.Errorf("A2AAuth = %+v, %v", opened, err)
	}
	changed := e.scalar(`SELECT data->>'changed' FROM audit_events WHERE action = 'custom_agent.update' ORDER BY seq DESC LIMIT 1`)
	for _, f := range []string{"name", "auth_kind", "secret", "role", "write_mode", "card"} {
		if !strings.Contains(changed, `"`+f+`"`) {
			t.Errorf("the update records %s, missing %s", changed, f)
		}
	}
	if strings.Contains(e.scalar(`SELECT string_agg(data::text, ' ') FROM audit_events`), testSecret) {
		t.Error("the audit trail holds the secret")
	}

	same, err := e.service.Update(t.Context(), e.users["Ada"], id, Patch{Name: ptr("Triage")})
	if err != nil || !same.UpdatedAt.Equal(got.UpdatedAt) {
		t.Errorf("an unchanged patch wrote: %v", err)
	}
	refreshed, err := e.service.Update(t.Context(), e.users["Ada"], id, Patch{A2A: &A2APatch{RefreshCard: true}})
	if err != nil || !refreshed.A2A.CardFetchedAt.After(got.A2A.CardFetchedAt) {
		t.Errorf("refresh_card: %v fetched %v after %v", err, refreshed.A2A.CardFetchedAt, got.A2A.CardFetchedAt)
	}
	cleared, err := e.service.Update(t.Context(), e.users["Ada"], id, Patch{A2A: &A2APatch{AuthKind: ptr("")}})
	if err != nil || cleared.A2A.AuthKind != "" || cleared.A2A.SecretSet {
		t.Errorf("clearing the credential: %+v %v", cleared.A2A, err)
	}
}

func TestAnA2AAgentMovesToAndFromUnreachable(t *testing.T) {
	e := newEnv(t)
	fake := e.withA2A(a2atest.Script{})
	id := e.id(e.create("Ada", a2aInput(fake, "", "")))
	state := func() State {
		t.Helper()
		row, err := e.service.store.get(t.Context(), id)
		if err != nil {
			t.Fatal(err)
		}
		return State(row.State)
	}

	if err := e.service.SetReachable(t.Context(), id, false); err != nil || state() != StateUnreachable {
		t.Fatalf("unreachable: %v, state %s", err, state())
	}
	_, err := e.service.RunNow(t.Context(), e.users["Ada"], id)
	var refusal *lifecycle.Refusal
	if !errors.As(err, &refusal) || refusal.State != string(StateUnreachable) {
		t.Errorf("Run now on an unreachable agent: %v", err)
	}
	if err := e.service.SetReachable(t.Context(), id, true); err != nil || state() != StateActive {
		t.Fatalf("reachable: %v, state %s", err, state())
	}
	if _, err := e.service.Pause(t.Context(), e.users["Ada"], id); err != nil {
		t.Fatal(err)
	}
	if err := e.service.SetReachable(t.Context(), id, false); err != nil || state() != StatePaused {
		t.Errorf("a paused agent that stops answering: %v, state %s", err, state())
	}
	if err := e.service.SetReachable(t.Context(), id, true); err != nil || state() != StatePaused {
		t.Errorf("a paused agent that answers: %v, state %s", err, state())
	}

	saved := e.id(e.create("Ed", basic("Checkout")))
	if err := e.service.SetReachable(t.Context(), saved, false); !errors.Is(err, ErrNotFound) {
		t.Errorf("a custom agent made unreachable: %v", err)
	}
	if moved := e.scalar(`SELECT string_agg(action, ',' ORDER BY seq) FROM audit_events WHERE action IN ('custom_agent.unreachable', 'custom_agent.reachable')`); moved != "custom_agent.unreachable,custom_agent.reachable" {
		t.Errorf("audited moves %s", moved)
	}
}

func TestAnA2AAgentRunsWithoutAPriceOrABudget(t *testing.T) {
	e := newEnv(t)
	fake := e.withA2A(a2atest.Script{})
	agent := e.create("Ada", a2aInput(fake, "", ""))
	id := e.id(agent)
	if !contains(agent.AllowedActions, ActionRun) {
		t.Errorf("an Admin is not offered Run now on an A2A agent: %v", agent.AllowedActions)
	}
	e.unpriced = true
	e.d.Exec(t, `UPDATE agents SET monthly_cap_usd = 0.01 WHERE id = $1`, id)
	if _, err := e.service.RunNow(t.Context(), e.users["Ada"], id); err != nil {
		t.Fatalf("run now: %v", err)
	}
	if len(e.runs.started) != 1 || !e.runs.scopes[0].A2A || e.runs.started[0].Model != nil || *e.runs.started[0].Prompt != "Run now" {
		t.Errorf("started %v with scope %+v", e.runs.started, e.runs.scopes)
	}
	if err := e.service.Admit(t.Context(), agent.ID); err != nil {
		t.Errorf("admit: %v", err)
	}
	if err := e.service.SetReachable(t.Context(), id, false); err != nil {
		t.Fatal(err)
	}
	var refused *revisions.CustomAgentRefusal
	if err := e.service.Admit(t.Context(), agent.ID); !errors.As(err, &refused) {
		t.Errorf("admit of an unreachable agent: %v, want a refusal", err)
	}
}

func TestCleanConnectionChecksTheCredential(t *testing.T) {
	cases := []struct {
		name string
		in   A2AInput
		ok   bool
	}{
		{"none", A2AInput{CardURL: "https://a.example"}, true},
		{"bearer", A2AInput{CardURL: "https://a.example", AuthKind: "bearer", Secret: ptr("t")}, true},
		{"bearer without a secret", A2AInput{CardURL: "https://a.example", AuthKind: "bearer"}, false},
		{"a secret with no kind", A2AInput{CardURL: "https://a.example", Secret: ptr("t")}, false},
		{"a two-line secret", A2AInput{CardURL: "https://a.example", AuthKind: "bearer", Secret: ptr("a\nb")}, false},
		{"a client id for an API key", A2AInput{CardURL: "https://a.example", AuthKind: "api_key", Secret: ptr("t"), ClientID: ptr("c")}, false},
		{"an unknown kind", A2AInput{CardURL: "https://a.example", AuthKind: "basic", Secret: ptr("t")}, false},
		{"an unknown role", A2AInput{CardURL: "https://a.example", Role: "owner"}, false},
		{"an unknown write mode", A2AInput{CardURL: "https://a.example", WriteMode: "maybe"}, false},
		{"no card", A2AInput{}, false},
		{"a secret too long", A2AInput{CardURL: "https://a.example", AuthKind: "bearer", Secret: ptr(strings.Repeat("x", maxSecretBytes+1))}, false},
	}
	for _, c := range cases {
		_, err := cleanConnection(c.in)
		if (err == nil) != c.ok {
			t.Errorf("%s: %v", c.name, err)
		}
		if err != nil && strings.Contains(err.Error(), "a\nb") {
			t.Errorf("%s echoes the secret", c.name)
		}
	}
}

func TestTheAPIAddsAnA2AAgentAndNeverReturnsItsSecret(t *testing.T) {
	e := newEnv(t)
	fake := e.withA2A(a2atest.Script{Bearer: testSecret})
	body := fmt.Sprintf(`{"protocol":"a2a","card_url":%q,"auth_kind":"bearer","secret":%q,"role":"editor","name":"Triage","allow_private":true}`, fake.CardURL(), testSecret)
	rec := e.do("Ada", http.MethodPost, "/custom-agents", body)
	if strings.Contains(rec.Body.String(), testSecret) {
		t.Fatalf("the response holds the secret: %s", rec.Body)
	}
	created := decodeBody(t, rec, http.StatusCreated)
	a2aBody, _ := created["a2a"].(map[string]any)
	if created["protocol"] != ProtocolA2A || a2aBody["secret_set"] != true || a2aBody["role"] != "editor" || a2aBody["binding"] != "JSONRPC" {
		t.Errorf("created %v", created)
	}
	listed := e.do("Ada", http.MethodGet, "/custom-agents", "")
	if strings.Contains(listed.Body.String(), testSecret) {
		t.Errorf("the list holds the secret")
	}
	decodeBody(t, e.do("Ed", http.MethodPost, "/custom-agents", body), http.StatusForbidden)
	decodeBody(t, e.do("Ada", http.MethodPost, "/custom-agents", `{"protocol":"smtp","card_url":"https://a.example"}`), http.StatusBadRequest)
	decodeBody(t, e.do("Ada", http.MethodPost, "/custom-agents", `{"protocol":"a2a"}`), http.StatusBadRequest)
	decodeBody(t, e.do("Ed", http.MethodPost, "/custom-agents", `{"name":"x","instructions":"y","card_url":"https://a.example"}`), http.StatusBadRequest)
	refused := decodeBody(t, e.do("Ada", http.MethodPost, "/custom-agents", `{"protocol":"a2a","card_url":"https://elsewhere.example","allow_private":true}`), http.StatusUnprocessableEntity)
	if refused["code"] != CodeA2ACardRefused {
		t.Errorf("refused %v", refused)
	}
	patched := decodeBody(t, e.do("Ada", http.MethodPatch, "/custom-agents/"+created["id"].(string), `{"write_mode":"direct","refresh_card":true}`), http.StatusOK)
	if patched["a2a"].(map[string]any)["write_mode"] != WriteDirect {
		t.Errorf("patched %v", patched)
	}
	saved := decodeBody(t, e.do("Ed", http.MethodPost, "/custom-agents", `{"name":"Checkout","instructions":"Watch it"}`), http.StatusCreated)
	if saved["protocol"] != ProtocolMCP || saved["a2a"] != nil {
		t.Errorf("a custom agent reads %v %v", saved["protocol"], saved["a2a"])
	}
}

func TestOnlyAnAdminServiceAccountKeyAddsAnA2AAgent(t *testing.T) {
	e := newEnv(t)
	fake := e.withA2A(a2atest.Script{})
	for _, role := range []auth.Role{auth.RoleEditor, auth.RoleAdmin} {
		id := e.scalar(`INSERT INTO service_accounts (name, role, workspace_id) VALUES ('ci-' || $1, $1, '00000000-0000-0000-0000-000000000001') RETURNING id::text`, string(role))
		key := auth.Principal{Kind: auth.KindServiceAccount, ID: id, Name: "ci-" + string(role), Role: role}
		in := a2aInput(fake, "", "")
		in.Name = "Triage as " + string(role)
		got, err := e.service.Create(t.Context(), key, in)
		switch role {
		case auth.RoleEditor:
			if !errors.Is(err, folders.ErrForbidden) {
				t.Errorf("an Editor key adds: %v", err)
			}
		default:
			if err != nil || got.Owner.Kind != auth.KindServiceAccount {
				t.Errorf("an Admin key adds: %+v, %v", got.Owner, err)
			}
		}
	}
}

type movingCard struct {
	mu       sync.Mutex
	endpoint string
	issuer   string
}

func (m *movingCard) set(endpoint, issuer string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.endpoint, m.issuer = endpoint, issuer
}

func (m *movingCard) ServeHTTP(w http.ResponseWriter, _ *http.Request) {
	m.mu.Lock()
	defer m.mu.Unlock()
	w.Header().Set("Content-Type", "application/json")
	_, _ = fmt.Fprintf(w, `{"name":"Moving","supportedInterfaces":[{"url":%q,"protocolBinding":"JSONRPC","protocolVersion":"1.0"}],"securitySchemes":{"oauth":{"oauth2SecurityScheme":{"flows":{"clientCredentials":{"tokenUrl":%q,"scopes":{}}}}}}}`, m.endpoint, m.issuer)
}

func movingEnv(t *testing.T) (*env, *movingCard) {
	e := newEnv(t)
	card := &movingCard{endpoint: "https://agent.example/a2a", issuer: "https://agent.example/token"}
	e.service.Key = sealed.Key(bytes.Repeat([]byte{7}, 32))
	e.service.Egress = egresstest.NewClient(t, allowHosts{"agent.example", "other.example"}, card, "agent.example", "other.example")
	return e, card
}

func (e *env) addMoving(kind a2a.AuthKind) (pgtype.UUID, dbsqlc.Agent) {
	e.t.Helper()
	in := A2AInput{CardURL: "https://agent.example/card.json", AuthKind: string(kind), Secret: ptr(testSecret), AllowPrivate: true}
	if kind == a2a.AuthOAuth2ClientCredentials {
		in.ClientID = ptr("client")
	}
	id := e.id(e.create("Ada", Input{A2A: &in}))
	row, err := e.service.store.get(e.t.Context(), id)
	if err != nil {
		e.t.Fatal(err)
	}
	return id, row
}

func (e *env) wantUnchanged(id pgtype.UUID, before dbsqlc.Agent) {
	e.t.Helper()
	after, err := e.service.store.get(e.t.Context(), id)
	if err != nil {
		e.t.Fatal(err)
	}
	if after.CardUrl != before.CardUrl || after.EndpointUrl != before.EndpointUrl || !bytes.Equal(after.Card, before.Card) || !after.UpdatedAt.Time.Equal(before.UpdatedAt.Time) {
		e.t.Errorf("a refused change wrote the row: %s %s", after.CardUrl.String, after.EndpointUrl.String)
	}
}

func TestANewCardURLWhoseEndpointMovesHostNeedsTheSecretAgain(t *testing.T) {
	e, card := movingEnv(t)
	id, before := e.addMoving(a2a.AuthBearer)
	card.set("https://other.example/a2a", "https://agent.example/token")

	_, err := e.service.Update(t.Context(), e.users["Ada"], id, Patch{A2A: &A2APatch{CardURL: ptr("https://other.example/card.json")}})
	wantInvalid(t, err, CodeA2ASecretNeeded)
	e.wantUnchanged(id, before)

	got, err := e.service.Update(t.Context(), e.users["Ada"], id, Patch{A2A: &A2APatch{CardURL: ptr("https://other.example/card.json"), Secret: ptr("tok-for-other")}})
	if err != nil || got.A2A.EndpointURL != "https://other.example/a2a" {
		t.Fatalf("with the secret again: %+v %v", got.A2A, err)
	}
}

func TestARefreshedCardWhoseEndpointMovesHostNeedsTheSecretAgain(t *testing.T) {
	e, card := movingEnv(t)
	id, before := e.addMoving(a2a.AuthBearer)
	card.set("https://other.example/a2a", "https://agent.example/token")

	_, err := e.service.Update(t.Context(), e.users["Ada"], id, Patch{A2A: &A2APatch{RefreshCard: true}})
	wantInvalid(t, err, CodeA2ASecretNeeded)
	e.wantUnchanged(id, before)

	got, err := e.service.Update(t.Context(), e.users["Ada"], id, Patch{A2A: &A2APatch{RefreshCard: true, AuthKind: ptr("")}})
	if err != nil || got.A2A.SecretSet || got.A2A.EndpointURL != "https://other.example/a2a" {
		t.Fatalf("clearing the credential: %+v %v", got.A2A, err)
	}
}

func TestARefreshedCardWhoseTokenURLMovesHostNeedsTheOAuthSecretAgain(t *testing.T) {
	e, card := movingEnv(t)
	id, before := e.addMoving(a2a.AuthOAuth2ClientCredentials)
	card.set("https://agent.example/a2a", "https://other.example/token")

	_, err := e.service.Update(t.Context(), e.users["Ada"], id, Patch{A2A: &A2APatch{RefreshCard: true}})
	wantInvalid(t, err, CodeA2ASecretNeeded)
	e.wantUnchanged(id, before)
}

func TestARefreshedCardOnTheSameHostsKeepsTheSecret(t *testing.T) {
	e, card := movingEnv(t)
	id, _ := e.addMoving(a2a.AuthBearer)
	card.set("https://agent.example/a2a/v2", "https://agent.example/token")
	got, err := e.service.Update(t.Context(), e.users["Ada"], id, Patch{A2A: &A2APatch{RefreshCard: true}})
	if err != nil || !got.A2A.SecretSet || got.A2A.EndpointURL != "https://agent.example/a2a/v2" {
		t.Fatalf("refresh on the same host: %+v %v", got.A2A, err)
	}
}

func TestRotatingOnlyTheOAuthSecretKeepsTheClientID(t *testing.T) {
	e, _ := movingEnv(t)
	id, _ := e.addMoving(a2a.AuthOAuth2ClientCredentials)
	if _, err := e.service.Update(t.Context(), e.users["Ada"], id, Patch{A2A: &A2APatch{Secret: ptr("rotated")}}); err != nil {
		t.Fatal(err)
	}
	row, err := e.service.store.get(t.Context(), id)
	if err != nil {
		t.Fatal(err)
	}
	if opened, err := e.service.A2AAuth(t.Context(), row); err != nil || opened != (a2a.Auth{Kind: a2a.AuthOAuth2ClientCredentials, Secret: "rotated", ClientID: "client"}) {
		t.Errorf("A2AAuth = %+v, %v", opened, err)
	}
}

func (e *env) a2aVersion(id pgtype.UUID) int {
	e.t.Helper()
	got, err := e.service.Get(e.t.Context(), e.users["Ada"], id)
	if err != nil {
		e.t.Fatal(err)
	}
	return got.Version
}

func TestEachA2AChangeIsAVersionThatNeverHoldsTheSecret(t *testing.T) {
	e, card := movingEnv(t)
	id, _ := e.addMoving(a2a.AuthBearer)
	ada := e.users["Ada"]
	update := func(p Patch) {
		t.Helper()
		if _, err := e.service.Update(t.Context(), ada, id, p); err != nil {
			t.Fatal(err)
		}
	}

	update(Patch{Name: ptr("Renamed")})
	update(Patch{A2A: &A2APatch{Secret: ptr("rotated-secret")}})
	card.set("https://agent.example/a2a/v2", "https://agent.example/token")
	update(Patch{A2A: &A2APatch{RefreshCard: true}})
	update(Patch{Name: ptr("Renamed")})
	if got := e.a2aVersion(id); got != 4 {
		t.Fatalf("version %d, want 4", got)
	}

	listing, err := e.service.Versions(t.Context(), ada, id, httpapi.PageRequest{Limit: 10})
	if err != nil {
		t.Fatal(err)
	}
	if listing.Total != 4 {
		t.Fatalf("%d versions, want 4", listing.Total)
	}
	refresh, rotation := listing.Versions[0], listing.Versions[1]
	if refresh.Version != 4 || !slices.Contains(refresh.Changed, "card") ||
		refresh.Before.A2A.EndpointURL != "https://agent.example/a2a" || refresh.After.A2A.EndpointURL != "https://agent.example/a2a/v2" {
		t.Errorf("refresh = %+v, before %+v, after %+v", refresh, refresh.Before.A2A, refresh.After.A2A)
	}
	if !slices.Contains(rotation.Changed, "secret") || !rotation.Before.A2A.SecretSet || !rotation.After.A2A.SecretSet {
		t.Errorf("rotation = %+v, after %+v", rotation, rotation.After.A2A)
	}
	if n := e.scalar(`SELECT count(*) FROM audit_events WHERE data::text LIKE '%' || $1 || '%' OR data::text LIKE '%rotated-secret%'`, testSecret); n != "0" {
		t.Errorf("%s audit events hold the secret", n)
	}
}

func TestTwoA2AChangesAtOnceBothApplyAsTwoVersions(t *testing.T) {
	e, _ := movingEnv(t)
	id, _ := e.addMoving(a2a.AuthBearer)
	patches := []Patch{{Name: ptr("Renamed")}, {A2A: &A2APatch{Role: ptr("editor")}}}
	start := make(chan struct{})
	var wg sync.WaitGroup
	errs := make([]error, len(patches))
	for i, p := range patches {
		wg.Go(func() {
			<-start
			_, errs[i] = e.service.Update(t.Context(), e.users["Ada"], id, p)
		})
	}
	close(start)
	wg.Wait()
	if err := errors.Join(errs...); err != nil {
		t.Fatal(err)
	}
	got, err := e.service.Get(t.Context(), e.users["Ada"], id)
	if err != nil {
		t.Fatal(err)
	}
	if got.Name != "Renamed" || got.A2A.Role != "editor" || got.Version != 3 {
		t.Errorf("name %q, role %q, version %d", got.Name, got.A2A.Role, got.Version)
	}
}

type cancelledTasks struct {
	mu    sync.Mutex
	agent dbsqlc.Agent
	runs  []revisions.Run
}

func (c *cancelledTasks) CancelTasks(_ context.Context, agent dbsqlc.Agent, runs []revisions.Run) {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.agent, c.runs = agent, append(c.runs, runs...)
}

func TestDeletingAnA2AAgentEndsItsUnfinishedRunsInsteadOfHandingThemToTheBuiltInAgent(t *testing.T) {
	e := newEnv(t)
	fake := e.withA2A(a2atest.Script{})
	tasks := &cancelledTasks{}
	e.service.A2ATasks = tasks
	id := e.id(e.create("Ada", a2aInput(fake, "", "")))
	run := func(state string) string {
		runID := e.scalar(`INSERT INTO runs (workspace_id, kind, intent, requested_by_kind, requested_by_id, requested_by_name, origin, agent_id, input)
			VALUES ('00000000-0000-0000-0000-000000000001', 'ask', 'ask', 'user', $1, 'Ada', 'agent', $2::uuid, '{"prompt": "Why is checkout slow?"}')
			RETURNING id::text`, e.users["Ada"].ID, id)
		switch state {
		case "running":
			e.d.Exec(t, `UPDATE runs SET state = 'running', attempt = 1, claim_epoch = 1, started_at = clock_timestamp(), lease_until = clock_timestamp() + interval '1 minute' WHERE id = $1::uuid`, runID)
		case "canceling":
			e.d.Exec(t, `UPDATE runs SET state = 'canceling', attempt = 1, claim_epoch = 1, started_at = clock_timestamp(), lease_until = clock_timestamp() + interval '1 minute', cancel_requested_at = clock_timestamp() WHERE id = $1::uuid`, runID)
		}
		return runID
	}
	queued, running, canceling := run("queued"), run("running"), run("canceling")
	e.d.Exec(t, `UPDATE runs SET state = 'succeeded', finished_at = clock_timestamp() WHERE id = $1::uuid`, run("queued"))

	if err := e.service.Delete(t.Context(), e.users["Ada"], id); err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct {
		id      string
		state   string
		failure string
	}{{queued, "failed", "agent_deleted"}, {running, "failed", "agent_deleted"}, {canceling, "canceled", "canceled"}} {
		var state, failure string
		if err := e.d.SQLDB(t).QueryRowContext(t.Context(), `SELECT state, coalesce(failure_code, '') FROM runs WHERE id = $1::uuid`, c.id).Scan(&state, &failure); err != nil {
			t.Fatal(err)
		}
		if state != c.state || failure != c.failure {
			t.Errorf("run %v is %s %q after its agent was deleted, want %s %q", c.id, state, failure, c.state, c.failure)
		}
	}
	if tasks.agent.ID != id || len(tasks.runs) != 3 {
		t.Errorf("asked to cancel the tasks of %v for %d runs", tasks.agent.ID, len(tasks.runs))
	}
	if left := e.scalar(`SELECT count(*)::text FROM runs WHERE agent_id IS NULL AND state IN ('queued', 'running', 'canceling')`); left != "0" {
		t.Errorf("%s unfinished runs became the built-in agent's", left)
	}
}

func TestOnlyWhoMayRunAnA2AAgentNowMayRetryItsRuns(t *testing.T) {
	e := newEnv(t)
	fake := e.withA2A(a2atest.Script{})
	id := e.id(e.create("Ada", a2aInput(fake, "", "")))
	builtIn := e.id(e.create("Ed", basic("Checkout watcher")))
	demoted := e.users["Ada"]
	demoted.Role = auth.RoleEditor
	for _, c := range []struct {
		who   string
		by    auth.Principal
		agent pgtype.UUID
		want  bool
	}{
		{"an Admin", e.users["Ada"], id, true},
		{"its owner, no longer an Admin", demoted, id, false},
		{"an Editor", e.users["Ed"], id, false},
		{"the owner of a built-in agent", e.users["Ed"], builtIn, false},
		{"an Admin, for an agent that is gone", e.users["Ada"], pgtype.UUID{Bytes: [16]byte{1}, Valid: true}, false},
	} {
		if got, err := e.service.MayRunA2A(t.Context(), c.by, c.agent); err != nil || got != c.want {
			t.Errorf("%s may run it: %v, %v; want %v", c.who, got, err, c.want)
		}
	}
	e.d.Exec(t, `UPDATE agents SET state = 'paused' WHERE id = $1`, id)
	if got, err := e.service.MayRunA2A(t.Context(), e.users["Ada"], id); err != nil || !got {
		t.Errorf("an Admin may not retry a paused agent's run: %v, %v; its admission refuses it instead", got, err)
	}
}

func TestAMentionRunsAnA2AAgentOnlyWhereTheRunMoveAllowsItAndCarriesItsScope(t *testing.T) {
	e := newEnv(t)
	fake := e.withA2A(a2atest.Script{})
	id := e.id(e.create("Ada", a2aInput(fake, "", "")))
	builtIn := e.id(e.create("Ed", basic("Checkout watcher")))
	gone := pgtype.UUID{Bytes: [16]byte{1}, Valid: true}
	for _, c := range []struct {
		who   string
		by    auth.Principal
		agent pgtype.UUID
		want  bool
	}{
		{"an Admin", e.users["Ada"], id, true},
		{"an Editor", e.users["Ed"], id, false},
		{"an Admin, for a custom agent that speaks MCP", e.users["Ada"], builtIn, false},
		{"an Admin, for an agent that is gone", e.users["Ada"], gone, false},
	} {
		scope, got, err := e.service.A2ARunScope(t.Context(), c.by, c.agent)
		if err != nil || got != c.want || got && (scope.ID != c.agent.String() || !scope.A2A) {
			t.Errorf("%s: scope %+v, allowed %v, %v; want allowed %v", c.who, scope, got, err, c.want)
		}
	}
	e.d.Exec(t, `UPDATE agents SET state = 'paused' WHERE id = $1`, id)
	if _, got, err := e.service.A2ARunScope(t.Context(), e.users["Ada"], id); err != nil || got {
		t.Errorf("a paused agent's scope was allowed: %v, %v", got, err)
	}
}

func TestAnAdminReadsACardWithoutAddingTheAgent(t *testing.T) {
	e := newEnv(t)
	fake := e.withA2A(a2atest.Script{Binding: a2a.BindingHTTPJSON})
	before := e.scalar(`SELECT count(*)::text FROM agents WHERE protocol = 'a2a'`)

	got, err := e.service.PreviewA2ACard(t.Context(), e.users["Ada"], fake.CardURL(), true)
	if err != nil {
		t.Fatal(err)
	}
	if got.Name != "Fake agent" || got.Binding != string(a2a.BindingHTTPJSON) || got.EndpointURL != "https://"+a2atest.Host+a2atest.RESTPath {
		t.Errorf("card %+v", got)
	}
	if len(got.Skills) != 1 || got.Skills[0].ID != "investigate" {
		t.Errorf("skills %+v", got.Skills)
	}
	if after := e.scalar(`SELECT count(*)::text FROM agents WHERE protocol = 'a2a'`); after != before {
		t.Errorf("reading a card left %s A2A agents, had %s", after, before)
	}
}

func TestOnlyAnAdminReadsACard(t *testing.T) {
	e := newEnv(t)
	fake := e.withA2A(a2atest.Script{})
	for _, who := range []string{"Ed", "Vic"} {
		if _, err := e.service.PreviewA2ACard(t.Context(), e.users[who], fake.CardURL(), true); !errors.Is(err, folders.ErrForbidden) {
			t.Errorf("%s reads a card: %v, want forbidden", who, err)
		}
	}
}

func TestACardTheServerCannotUseIsNotPreviewed(t *testing.T) {
	handler := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch r.URL.Path {
		case "/invalid.json":
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"name":`))
		case "/ok.json":
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"name":"Okay","supportedInterfaces":[{"url":"https://agent.example/a2a","protocolBinding":"JSONRPC","protocolVersion":"1.0"}]}`))
		default:
			http.Error(w, "down", http.StatusBadGateway)
		}
	})
	cases := []struct {
		name         string
		url          string
		allowPrivate bool
		code         string
	}{
		{"not JSON", "https://agent.example/invalid.json", true, CodeA2ACardInvalid},
		{"server error", "https://agent.example/missing.json", true, CodeA2ACardUnreachable},
		{"off the allowlist", "https://elsewhere.example/card.json", true, CodeA2ACardRefused},
		{"plain http", "http://agent.example/ok.json", false, CodeA2ACardRefused},
		{"a private address", "https://agent.example/ok.json", false, CodeA2ACardRefused},
	}
	e := newEnv(t)
	e.service.Key = sealed.Key(bytes.Repeat([]byte{7}, 32))
	e.service.Egress = egresstest.NewClient(t, allowHosts{"agent.example"}, handler, "agent.example", "elsewhere.example")
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			_, err := e.service.PreviewA2ACard(t.Context(), e.users["Ada"], c.url, c.allowPrivate)
			wantInvalid(t, err, c.code)
		})
	}
	if got, err := e.service.PreviewA2ACard(t.Context(), e.users["Ada"], "https://agent.example/ok.json", true); err != nil || got.Name != "Okay" {
		t.Errorf("a private address the Admin allowed: %+v, %v", got, err)
	}
}

func TestARefusedA2AAddressSaysWhyItWasRefused(t *testing.T) {
	cases := []struct {
		name string
		c    connection
		err  error
		want string
	}{
		{"an IP address", connection{cardURL: "https://127.0.0.1:9", allowPrivate: true}, &egress.HostError{Host: "127.0.0.1", Err: egress.ErrInvalidURL}, "IP address"},
		{"a bare host name", connection{cardURL: "https://localhost:8443", allowPrivate: true}, &egress.HostError{Host: "localhost", Err: egress.ErrInvalidURL}, "full domain name"},
		{"a port other than 443", connection{cardURL: "https://agent.example:9"}, &egress.HostError{Host: "agent.example", Err: egress.ErrInvalidURL}, "port 443"},
		{"plain http", connection{cardURL: "http://agent.example"}, egress.ErrInvalidURL, "https URLs, or http with allow_private"},
		{"an agent endpoint over http", connection{cardURL: "https://agent.example"}, a2a.ErrInsecureURL, "https URLs, or http with allow_private"},
		{"off the allowlist", connection{cardURL: "https://elsewhere.example", allowPrivate: true}, &egress.HostError{Host: "elsewhere.example", Err: egress.ErrNotAllowed}, "outbound domain allowlist"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			got := cardRefusal(c.err, c.c)
			if got.Code != CodeA2ACardRefused || !strings.Contains(got.Message, c.want) {
				t.Errorf("refusal = %s %q, want %s naming %q", got.Code, got.Message, CodeA2ACardRefused, c.want)
			}
		})
	}
}

func TestOnAServerWithSeveralWorkspacesOnlyASuperuserAddsAPrivateA2AAgent(t *testing.T) {
	e := newEnv(t)
	fake := e.withA2A(a2atest.Script{})
	e.service.Egress = egresstest.NewLimitedClient(t, allowHosts{a2atest.Host}, egress.PrivateTargets{Limited: true}, fake, a2atest.Host)
	admin, superuser := e.users["Ada"], e.users["Ada"]
	superuser.Role = auth.RoleSuperuser
	refused := func(what string, err error) {
		t.Helper()
		var invalid *InvalidInputError
		if !errors.As(err, &invalid) || invalid.Code != CodeA2ACardRefused || !errors.Is(err, egress.ErrPrivateAddress) {
			t.Errorf("%s = %v, want a private address refused", what, err)
		}
	}
	_, err := e.service.Create(t.Context(), admin, a2aInput(fake, "", ""))
	refused("an Admin adds", err)
	_, err = e.service.PreviewA2ACard(t.Context(), admin, fake.CardURL(), true)
	refused("an Admin previews", err)
	if _, err := e.service.PreviewA2ACard(t.Context(), superuser, fake.CardURL(), true); err != nil {
		t.Errorf("a Superuser previews: %v", err)
	}

	got, err := e.service.Create(t.Context(), superuser, a2aInput(fake, "", ""))
	if err != nil {
		t.Fatalf("a Superuser adds: %v", err)
	}
	id := e.id(got)
	if _, err := e.service.Update(t.Context(), admin, id, Patch{A2A: &A2APatch{RefreshCard: true}}); err != nil {
		t.Errorf("an Admin refreshes the card of an agent a Superuser added: %v", err)
	}
	_, err = e.service.Update(t.Context(), admin, id, Patch{A2A: &A2APatch{CardURL: ptr(fake.CardURL() + "?moved")}})
	refused("an Admin moves it", err)

	e.d.Exec(t, `UPDATE agents SET private_granted = false WHERE id = $1`, got.ID)
	_, err = e.service.Update(t.Context(), admin, id, Patch{A2A: &A2APatch{RefreshCard: true, AllowPrivate: ptr(true)}})
	refused("an Admin allows a private address again", err)
	if _, err := e.service.Update(t.Context(), superuser, id, Patch{A2A: &A2APatch{AllowPrivate: ptr(true)}}); err != nil {
		t.Errorf("a Superuser allows it again: %v", err)
	}
	if granted := e.scalar(`SELECT private_granted::text FROM agents WHERE id = $1`, got.ID); granted != "true" {
		t.Errorf("private_granted = %s", granted)
	}
}
