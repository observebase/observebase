package objects_test

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"

	"github.com/observebase/observebase/internal/auth"
	"github.com/observebase/observebase/internal/lifecycle"
	"github.com/observebase/observebase/internal/logtest"
	"github.com/observebase/observebase/internal/objects"
)

type note struct {
	name  string
	cards map[string]objects.Card
	gone  map[string]bool
	err   error
}

func (n note) Name() string { return n.name }

func (n note) Card(_ context.Context, _ auth.Principal, ref objects.Ref, _ int) (objects.Card, error) {
	if n.err != nil {
		return objects.Card{}, n.err
	}
	card, ok := n.cards[ref.ID]
	if !ok {
		return objects.Card{}, objects.ErrNotFound
	}
	card.Ref = ref
	return card, nil
}

func (n note) State(_ context.Context, _ auth.Principal, ref objects.Ref) (lifecycle.View, error) {
	if _, ok := n.cards[ref.ID]; !ok || n.gone[ref.ID] {
		return lifecycle.View{}, objects.ErrNotFound
	}
	return lifecycle.View{State: "saved"}, nil
}

var ada = auth.Principal{Kind: auth.KindUser, ID: "ada", Role: auth.RoleViewer}

func notes() *objects.Registry {
	return objects.New(
		note{name: "note", cards: map[string]objects.Card{
			"short":  {Title: "Short", Text: "A short note.", Links: []objects.Ref{{Kind: "note", ID: "long"}}},
			"long":   {Title: "Long", Text: strings.Repeat("é", 2000), Links: []objects.Ref{{Kind: "note", ID: "a"}, {Kind: "note", ID: "b"}}},
			"secret": {Title: "Payroll", Text: "Salaries.", Folder: "f1", AdminsOnly: true},
			"mine":   {Title: "Mine", Text: "Written by the run.", Folder: "f2", AdminsOnly: true},
			"a/b":    {Title: "Slashed", Text: "An id with a slash."},
			"fading": {Title: "Fading", Text: "Deleted between its card and its state."},
		}, gone: map[string]bool{"fading": true}},
		note{name: "panel", cards: map[string]objects.Card{"p1": {Title: "Latency"}}},
		note{name: "broken", err: errors.New("database down")},
	)
}

func TestARegistryAnswersTheKindItHoldsAndRefusesOthers(t *testing.T) {
	t.Parallel()
	r := notes()
	if got := strings.Join(r.Kinds(), ","); got != "broken,note,panel" {
		t.Errorf("kinds = %s", got)
	}
	card, err := r.Card(t.Context(), ada, objects.Ref{Kind: "note", ID: "short"}, 0)
	if err != nil || card.Title != "Short" || card.Text != "A short note." || len(card.Links) != 1 {
		t.Errorf("card = %+v, %v", card, err)
	}
	if _, err := r.Card(t.Context(), ada, objects.Ref{Kind: "note", ID: "gone"}, 0); !errors.Is(err, objects.ErrNotFound) {
		t.Errorf("an unknown id = %v", err)
	}
	if _, err := r.Card(t.Context(), ada, objects.Ref{Kind: "team", ID: "x"}, 0); !errors.Is(err, objects.ErrUnknownKind) {
		t.Errorf("an unknown kind = %v", err)
	}
	if _, err := r.State(t.Context(), ada, objects.Ref{Kind: "team", ID: "x"}); !errors.Is(err, objects.ErrUnknownKind) {
		t.Errorf("the state of an unknown kind = %v", err)
	}
	if view, err := r.State(t.Context(), ada, objects.Ref{Kind: "note", ID: "short"}); err != nil || view.State != "saved" {
		t.Errorf("state = %+v, %v", view, err)
	}
	defer func() {
		if recover() == nil {
			t.Error("a kind registered twice panics")
		}
	}()
	objects.New(note{name: "note"}, note{name: "note"})
}

func TestACardIsCutToItsBudgetKeepingItsTitleThenItsText(t *testing.T) {
	t.Parallel()
	r := notes()
	card, err := r.Card(t.Context(), ada, objects.Ref{Kind: "note", ID: "long"}, objects.MinBudget)
	if err != nil {
		t.Fatal(err)
	}
	if card.Size() > objects.MinBudget || !strings.HasSuffix(card.Text, "…") || len(card.Links) != 0 || card.Title != "Long" {
		t.Errorf("cut card = %d bytes, title %q, %d links, text ends %q", card.Size(), card.Title, len(card.Links), card.Text[len(card.Text)-6:])
	}
	if !json.Valid([]byte(`"` + card.Text + `"`)) {
		t.Error("a cut never splits a character")
	}
	for budget, want := range map[int]int{-1: objects.DefaultBudget, 10: objects.MinBudget} {
		card, _ := r.Card(t.Context(), ada, objects.Ref{Kind: "note", ID: "long"}, budget)
		if card.Size() > want || card.Size() < want-8 {
			t.Errorf("budget %d gives %d bytes, want about %d", budget, card.Size(), want)
		}
	}
	if card, _ := r.Card(t.Context(), ada, objects.Ref{Kind: "note", ID: "long"}, 1<<20); card.Size() != 4000+len("Long")+len("notea")+len("noteb") {
		t.Errorf("a budget above the cap keeps a card that fits whole, got %d bytes", card.Size())
	}
	if got := objects.Cut("abcdef", 2); got != "" {
		t.Errorf("a cut shorter than its mark = %q", got)
	}
	if got := objects.Cut("abc", 3); got != "abc" {
		t.Errorf("a string that fits = %q", got)
	}
}

func TestACardWithManyLinksDropsLinksAndThenCutsItsTitle(t *testing.T) {
	t.Parallel()
	links := make([]objects.Ref, 40)
	for i := range links {
		links[i] = objects.Ref{Kind: "panel", ID: strings.Repeat("x", 10), Parent: strings.Repeat("d", 36)}
	}
	title := strings.Repeat("t", 300)
	r := objects.New(note{name: "dash", cards: map[string]objects.Card{"d": {Title: title, Text: "x", Links: links}}})
	card, _ := r.Card(t.Context(), ada, objects.Ref{Kind: "dash", ID: "d"}, objects.MinBudget)
	if card.Size() > objects.MinBudget || len(card.Links) != 0 || card.Text != "" || !strings.HasSuffix(card.Title, "…") {
		t.Errorf("card = %d bytes, %d links, text %q, title %q", card.Size(), len(card.Links), card.Text, card.Title)
	}
}

func TestTheTitleRuleFollowsTheRunsAudience(t *testing.T) {
	t.Parallel()
	everyone := objects.Reader{InRun: true, Everyone: true}
	admins := objects.Reader{InRun: true, ReadsAdmins: true}
	for _, tc := range []struct {
		reader  objects.Reader
		include bool
		want    objects.TitleRule
	}{
		{objects.Reader{}, true, objects.ListEveryTitle},
		{everyone, true, objects.RefuseRestrictedTitles},
		{everyone, false, objects.ListEveryTitle},
		{admins, true, objects.ListRestrictedTitles},
		{admins, false, objects.LeaveOutRestrictedTitles},
	} {
		if got := tc.reader.TitleRule(tc.include); got != tc.want {
			t.Errorf("%+v include %v = %v, want %v", tc.reader, tc.include, got, tc.want)
		}
	}
	for _, tc := range []struct {
		rule               objects.TitleRule
		restricted, exempt bool
		want               objects.Showing
	}{
		{objects.ListEveryTitle, true, false, objects.Shown},
		{objects.LeaveOutRestrictedTitles, false, false, objects.Shown},
		{objects.LeaveOutRestrictedTitles, true, true, objects.Shown},
		{objects.LeaveOutRestrictedTitles, true, false, objects.LeftOut},
		{objects.ListRestrictedTitles, true, false, objects.ShownRestricted},
	} {
		if got := tc.rule.Show(tc.restricted, tc.exempt); got != tc.want {
			t.Errorf("%v.Show(%v, %v) = %v, want %v", tc.rule, tc.restricted, tc.exempt, got, tc.want)
		}
	}
}

func TestARestrictedCardIsLeftOutWhereTheRuleLeavesItsTitleOut(t *testing.T) {
	t.Parallel()
	r := notes()
	ctx := objects.WithTitles(t.Context(), objects.Titles{Rule: objects.LeaveOutRestrictedTitles, Exempt: func(folder string, _ objects.Ref) bool { return folder == "f2" }})
	card, err := r.Card(ctx, ada, objects.Ref{Kind: "note", ID: "secret"}, 0)
	if err != nil || card.Title != "" || strings.Contains(card.Text, "Salaries") || !strings.HasPrefix(card.Text, "Left out: only Admins can read this note") || !card.AdminsOnly {
		t.Errorf("withheld card = %+v, %v", card, err)
	}
	if card, _ := r.Card(ctx, ada, objects.Ref{Kind: "note", ID: "mine"}, 0); card.Title != "Mine" {
		t.Errorf("an exempt card = %+v", card)
	}
	if card, _ := r.Card(ctx, ada, objects.Ref{Kind: "note", ID: "short"}, 0); card.Title != "Short" {
		t.Errorf("an open card = %+v", card)
	}
	listed := objects.WithTitles(t.Context(), objects.Titles{Rule: objects.ListRestrictedTitles})
	if card, _ := r.Card(listed, ada, objects.Ref{Kind: "note", ID: "secret"}, 0); card.Title != "Payroll" {
		t.Errorf("a listed restricted card = %+v", card)
	}
	if card, _ := r.Card(t.Context(), ada, objects.Ref{Kind: "note", ID: "secret"}, 0); card.Title != "Payroll" {
		t.Errorf("outside a run = %+v", card)
	}
}

func serve(t *testing.T, path string) (int, map[string]any) {
	t.Helper()
	gin.SetMode(gin.TestMode)
	logger, _ := logtest.New()
	engine := gin.New()
	g := engine.Group("/api/v1", func(c *gin.Context) {
		c.Request = c.Request.WithContext(auth.WithPrincipal(c.Request.Context(), ada))
	})
	objects.NewHandler(notes(), logger).Register(auth.NewRoutes(g))
	rec := httptest.NewRecorder()
	engine.ServeHTTP(rec, httptest.NewRequestWithContext(t.Context(), http.MethodGet, "/api/v1"+path, nil))
	var body map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("%s: %v %s", path, err, rec.Body.String())
	}
	return rec.Code, body
}

func TestTheCardRouteAnswersACardWithItsState(t *testing.T) {
	t.Parallel()
	code, body := serve(t, "/objects/note/card?id=short")
	links, _ := body["links"].([]any)
	state, _ := body["state"].(map[string]any)
	if code != http.StatusOK || body["kind"] != "note" || body["id"] != "short" || body["parent_id"] != nil || body["title"] != "Short" || len(links) != 1 || state["name"] != "saved" {
		t.Errorf("card = %d %v", code, body)
	}
	if actions, ok := state["allowed_actions"].([]any); !ok || len(actions) != 0 {
		t.Errorf("a state with no actions lists none: %v", state)
	}
	code, body = serve(t, "/objects/panel/card?id=p1&dashboard_id=d1&budget=300")
	if code != http.StatusOK || body["parent_id"] != "d1" || body["title"] != "Latency" {
		t.Errorf("panel = %d %v", code, body)
	}
	for path, want := range map[string]string{
		"/objects/team/card?id=x":                     "kind must be one of broken, note, panel",
		"/objects/panel/card?id=p1":                   "a panel needs its dashboard_id",
		"/objects/note/card?id=short&dashboard_id=d1": "dashboard_id is only for a panel",
		"/objects/note/card?id=short&budget=10":       "budget must be between 200 and 16000",
		"/objects/note/card?id=short&budget=lots":     "budget must be a whole number",
		"/objects/note/card?id=%20":                   "id is required",
		"/objects/note/card":                          "id is required",
	} {
		if code, body := serve(t, path); code != http.StatusBadRequest || body["code"] != "invalid_request" || body["error"] != want {
			t.Errorf("%s = %d %v", path, code, body)
		}
	}
	if _, err := notes().Check("panel", "p1", nil, nil); err == nil || err.Error() != "a panel needs its dashboard_id" {
		t.Errorf("a panel without its dashboard = %v", err)
	}
	if code, body := serve(t, "/objects/note/card?id=gone"); code != http.StatusNotFound || body["code"] != "not_found" || body["error"] != "note not found" {
		t.Errorf("unknown id = %d %v", code, body)
	}
	if code, body := serve(t, "/objects/broken/card?id=x"); code != http.StatusInternalServerError || body["code"] != "internal" {
		t.Errorf("a failing kind = %d %v", code, body)
	}
}

func TestACardKeepsItsTextBeforeItsLinksAndCapsLinksPerKind(t *testing.T) {
	t.Parallel()
	text := strings.Repeat("A panel line. ", 40)
	var links []objects.Ref
	for range 45 {
		links = append(links, objects.Ref{Kind: "panel", ID: strings.Repeat("p", 10), Parent: strings.Repeat("d", 36)})
	}
	for range 3 {
		links = append(links, objects.Ref{Kind: "dashboard", ID: strings.Repeat("d", 36)})
	}
	r := objects.New(note{name: "dash", cards: map[string]objects.Card{"d": {Title: "Checkout", Text: text, Links: links}}})
	card, err := r.Card(t.Context(), ada, objects.Ref{Kind: "dash", ID: "d"}, 0)
	if err != nil || card.Text != text || card.Size() > objects.DefaultBudget {
		t.Fatalf("a dashboard with 45 panels keeps its text whole: %d bytes, text %d of %d bytes, %v", card.Size(), len(card.Text), len(text), err)
	}
	if len(card.Links) == 0 || card.Links[0].Kind != "panel" {
		t.Errorf("links fill what the text leaves: %d", len(card.Links))
	}
	card, _ = r.Card(t.Context(), ada, objects.Ref{Kind: "dash", ID: "d"}, objects.MaxBudget)
	kinds := map[string]int{}
	for _, l := range card.Links {
		kinds[l.Kind]++
	}
	if kinds["panel"] != objects.MaxLinksPerKind || kinds["dashboard"] != 3 {
		t.Errorf("links per kind = %v, want %d panels and 3 dashboards", kinds, objects.MaxLinksPerKind)
	}
}

func TestTheCardRouteTakesAnIDWithASlashAndAnswersAStateGoneAsNotFound(t *testing.T) {
	t.Parallel()
	if code, body := serve(t, "/objects/note/card?id=a%2Fb"); code != http.StatusOK || body["id"] != "a/b" || body["title"] != "Slashed" {
		t.Errorf("an id with a slash = %d %v", code, body)
	}
	if code, body := serve(t, "/objects/note/card?id=fading"); code != http.StatusNotFound || body["code"] != "not_found" {
		t.Errorf("a state gone after its card = %d %v", code, body)
	}
}

func TestAServiceTakesItsDatasourceAsAnOptionalParent(t *testing.T) {
	t.Parallel()
	r := objects.New(note{name: "service"}, note{name: "note"})
	if req, err := r.Check("service", "cart", map[string]string{"datasource_uid": "prom"}, nil); err != nil || req.Ref != (objects.Ref{Kind: "service", ID: "cart", Parent: "prom"}) {
		t.Errorf("a service on a datasource = %+v, %v", req, err)
	}
	if req, err := r.Check("service", "cart", nil, nil); err != nil || req.Ref.Parent != "" {
		t.Errorf("a service on no datasource = %+v, %v", req, err)
	}
	if _, err := r.Check("note", "n", map[string]string{"datasource_uid": "prom"}, nil); err == nil || err.Error() != "datasource_uid is only for a service" {
		t.Errorf("a datasource on a note = %v", err)
	}
}
