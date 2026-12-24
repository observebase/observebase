package answers_test

import (
	"encoding/json"
	"fmt"
	"math"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgtype"

	"github.com/observebase/observebase/internal/answers"
	"github.com/observebase/observebase/internal/db/dbsqlc"
)

func TestClaimsCarryTheirFiguresAndEvidence(t *testing.T) {
	t.Parallel()
	given := 0.12
	got, err := answers.CheckClaims([]answers.ClaimInput{
		{Text: " Errors reached 1,200 per minute and -3.5e2 ms ", Figures: []answers.FigureInput{{Text: "1,200", Unit: "errors/min"}, {Text: "-3.5e2", Quantity: "latency change"}}},
		{Text: "Errors were 12% of requests", Figures: []answers.FigureInput{{Text: "12%", Value: &given}}, Evidence: []string{" evidence-2 ", "evidence-2", "evidence-1"}},
	})

	if err != nil {
		t.Fatal(err)
	}
	if got[0].Text != "Errors reached 1,200 per minute and -3.5e2 ms" || got[0].Figures[0].Value != 1200 || got[0].Figures[1].Value != -350 ||
		got[0].Figures[0].Unit != "errors/min" || got[0].Figures[1].Quantity != "latency change" || !got[0].Inferred() {
		t.Errorf("first claim = %+v", got[0])
	}
	if got[1].Figures[0].Value != 0.12 || strings.Join(got[1].Evidence, ",") != "evidence-2,evidence-1" || got[1].Inferred() {
		t.Errorf("second claim = %+v", got[1])
	}
	if none, err := answers.CheckClaims(nil); err != nil || none != nil {
		t.Errorf("no claims = %v %v", none, err)
	}
}

func TestClaimsRefuseFiguresTheSentenceDoesNotWrite(t *testing.T) {
	t.Parallel()
	nan, inf := math.NaN(), math.Inf(1)
	claim := func(text string, figures ...answers.FigureInput) []answers.ClaimInput {
		return []answers.ClaimInput{{Text: text, Figures: figures}}
	}
	for _, tc := range []struct {
		name string
		in   []answers.ClaimInput
		want string
	}{
		{"too many claims", make([]answers.ClaimInput, 9), "claims takes at most 8 claims"},
		{"an empty claim", claim(" "), "claims[0].text"},
		{"a claim on two lines", claim("a\nb"), "claims[0].text"},
		{"too many figures", claim("1", make([]answers.FigureInput, 7)...), "claims[0].figures takes at most 6 figures"},
		{"too much evidence", []answers.ClaimInput{{Text: "t", Evidence: make([]string, 9)}}, "claims[0].evidence takes at most 8 evidence ids"},
		{"a bad evidence id", []answers.ClaimInput{{Text: "t", Evidence: []string{"evidence-0"}}}, "claims[0].evidence takes evidence ids such as evidence-1"},
		{"a figure with no text", claim("12", answers.FigureInput{}), "claims[0].figures[0].text is required"},
		{"a figure not in the claim", claim("Errors were 12%", answers.FigureInput{Text: "13%"}), `claims[0].figures[0].text "13%" is not in the claim's text`},
		{"a figure with no number", claim("Errors were many", answers.FigureInput{Text: "many"}), `claims[0].figures[0].value is required: the number "many" stands for`},
		{"a figure of NaN", claim("x 1", answers.FigureInput{Text: "1", Value: &nan}), "claims[0].figures[0].value is required"},
		{"a figure of infinity", claim("x 1", answers.FigureInput{Text: "1", Value: &inf}), "claims[0].figures[0].value is required"},
		{"a figure too large to parse", claim("x 1e999", answers.FigureInput{Text: "1e999"}), "claims[0].figures[0].value is required"},
		{"a long figure text", claim(strings.Repeat("1", 41), answers.FigureInput{Text: strings.Repeat("1", 41)}), "claims[0].figures[0].text takes at most 40 characters"},
		{"a long unit", claim("1", answers.FigureInput{Text: "1", Unit: strings.Repeat("u", 17)}), "claims[0].figures[0].unit takes at most 16 characters"},
		{"a long quantity", claim("1", answers.FigureInput{Text: "1", Quantity: strings.Repeat("q", 81)}), "claims[0].figures[0].quantity takes at most 80 characters"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			_, err := answers.CheckClaims(tc.in)
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Errorf("err = %v, want it to contain %q", err, tc.want)
			}
		})
	}
}

func TestEvidenceIdsMustNameSavedPanels(t *testing.T) {
	t.Parallel()
	panels := evidence(t, 2)
	for _, tc := range []struct {
		name string
		in   answers.SaveInput
		want string
	}{
		{"all cited panels exist", answers.SaveInput{
			Claims:     []answers.Claim{{Evidence: []string{"evidence-1", "evidence-2"}}},
			Structured: answers.Structured{Causes: []answers.Cause{{Evidence: answers.CauseEvidence{Panels: []string{"evidence-2"}}}}, Hypotheses: []answers.Hypothesis{{Evidence: []string{"evidence-1"}}}},
		}, ""},
		{"a claim", answers.SaveInput{Claims: []answers.Claim{{}, {Evidence: []string{"evidence-3"}}}}, "claims[1].evidence names evidence-3, but the finding has no such evidence panel; cite only the panels sent in evidence, evidence-1 being the first"},
		{"a cause", answers.SaveInput{Structured: answers.Structured{Causes: []answers.Cause{{Evidence: answers.CauseEvidence{Panels: []string{"evidence-9"}}}}}}, "causes[0].evidence.panels names evidence-9"},
		{"a hypothesis", answers.SaveInput{Structured: answers.Structured{Hypotheses: []answers.Hypothesis{{Evidence: []string{"bogus"}}}}}, "hypotheses[0].evidence names bogus"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			tc.in.Evidence = panels
			got := ""
			if err := tc.in.CheckEvidenceRefs(); err != nil {
				got = err.Error()
			}
			if (tc.want == "") != (got == "") || !strings.HasPrefix(got, tc.want) {
				t.Errorf("err = %q, want %q", got, tc.want)
			}
		})
	}
}

func TestCoverageListsCheckedAndUncheckedSources(t *testing.T) {
	t.Parallel()
	got, err := answers.CheckCoverage([]string{" prom ", "prom", "loki"}, []answers.NotCheckedInput{
		{Name: "payment logs", Reason: answers.NotCheckedNoMatch, Note: " no index "},
		{Datasource: "tempo", Reason: answers.NotCheckedTimedOut},
	})
	if err != nil {
		t.Fatal(err)
	}
	if strings.Join(got.Checked, ",") != "prom,loki" || got.NotChecked[0] != (answers.NotChecked{Name: "payment logs", Reason: "no_match", Note: "no index"}) ||
		got.NotChecked[1] != (answers.NotChecked{Name: "tempo", Datasource: "tempo", Reason: "timed_out"}) {
		t.Errorf("coverage = %+v", got)
	}

	named := got.WithNames(map[string]string{"prom": "Prometheus", "tempo": "", "es": "Elastic"})
	if len(named.Names) != 1 || named.Names["prom"] != "Prometheus" {
		t.Errorf("names = %v", named.Names)
	}
	if none := got.WithNames(nil); none.Names != nil {
		t.Errorf("names = %v, want nil", none.Names)
	}

	more := got.WithUnfinished([]answers.NotChecked{
		{Datasource: "prom", Reason: "timed_out"}, {Datasource: "tempo", Reason: "unreachable"}, {Name: "es", Datasource: "es", Reason: "unreachable"},
	})
	if len(more.NotChecked) != 3 || more.NotChecked[2].Datasource != "es" || len(got.NotChecked) != 2 {
		t.Errorf("with unfinished = %+v", more.NotChecked)
	}
	full := answers.Coverage{NotChecked: make([]answers.NotChecked, answers.MaxNotChecked)}
	if got := full.WithUnfinished([]answers.NotChecked{{Datasource: "x"}}); len(got.NotChecked) != answers.MaxNotChecked {
		t.Errorf("a full list grew to %d", len(got.NotChecked))
	}
}

func TestCoverageRefusesWhatIsNotADatasourceOrReason(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name       string
		checked    []string
		notChecked []answers.NotCheckedInput
		want       string
	}{
		{"too many checked", make([]string, 21), nil, "checked takes at most 20 datasources"},
		{"too many not checked", nil, make([]answers.NotCheckedInput, 9), "not_checked takes at most 8 items"},
		{"a checked name", []string{"my prom"}, nil, "checked[0] must be a datasource uid from list_datasources"},
		{"a not checked uid", nil, []answers.NotCheckedInput{{Datasource: "-x", Reason: "no_access"}}, "not_checked[0].datasource must be a datasource uid"},
		{"nothing named", nil, []answers.NotCheckedInput{{Reason: "no_access"}}, "not_checked[0].name is required"},
		{"an unknown reason", nil, []answers.NotCheckedInput{{Name: "logs", Reason: "lazy"}}, "not_checked[0].reason must be one of unreachable, no_access"},
		{"a long name", nil, []answers.NotCheckedInput{{Name: strings.Repeat("n", 81), Reason: "no_access"}}, "not_checked[0].name takes at most 80 characters"},
		{"a note on two lines", nil, []answers.NotCheckedInput{{Name: "n", Reason: "no_access", Note: "a\nb"}}, "not_checked[0].note is one plain line"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			_, err := answers.CheckCoverage(tc.checked, tc.notChecked)
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Errorf("err = %v, want it to contain %q", err, tc.want)
			}
		})
	}
}

func TestCausesRenderAsEscapedMarkdownSections(t *testing.T) {
	t.Parallel()
	score, onset, knock := 0.85, time.Date(2026, 11, 20, 12, 0, 0, 0, time.FixedZone("x", 7200)), 0
	causes := []answers.Cause{
		{
			Component: answers.Component{Kind: "pod", Name: "checkout", Namespace: "shop"}, Mechanism: "ran *out* of memory", Band: "high", Score: &score, Stated: true,
			Trigger: &answers.Trigger{Kind: "feature_flag", Key: "new_cart", Value: "on"}, Onset: &onset,
		},
		{Component: answers.Component{Kind: "other", Name: "db"}, KnockOnOf: &knock, Estimate: "low", Mechanism: "Slow queries!"},
		{Component: answers.Component{Name: "<cache>"}, Mechanism: "Evicted", Trigger: &answers.Trigger{Kind: "deploy", Key: "v2"}},
	}
	want := "### Causes\n\n1. **shop/checkout** · pod · high confidence (0.85): ran \\*out\\* of memory. Trigger: feature flag new\\_cart = on. Started 2026-11-20 10:00 UTC.\n\n" +
		"### Unconfirmed causes\n\n- **db** · knock-on of shop/checkout · estimated low, not scored: Slow queries!\n- **\\<cache\\>**: Evicted. Trigger: deploy v2."

	if got := answers.CausesMarkdown(causes); got != want {
		t.Errorf("markdown =\n%s\nwant\n%s", got, want)
	}
	if got := answers.WithCauses("Answer.", causes[:1]); !strings.HasPrefix(got, "Answer.\n\n### Causes\n\n1. ") || strings.Contains(got, "Unconfirmed") {
		t.Errorf("with causes = %q", got)
	}
	if got := answers.WithCauses("Answer.", nil); got != "Answer." {
		t.Errorf("without causes = %q", got)
	}
}

func TestTitlesAndLeadsComeFromTheAnswerText(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct{ name, got, want string }{
		{"a title", answers.Title("Checkout errors"), "Checkout errors"},
		{"a short title", answers.Title("ab"), "Finding"},
		{"an investigation with no title", answers.TitleFrom("", "Why is checkout slow?", true), "Finding"},
		{"a question with no title takes the question", answers.TitleFrom(" ", "@observer Why is checkout slow?", false), "Why is checkout slow?"},
		{"a question with no title or words", answers.TitleFrom(" ", " ", false), "Answer"},
		{"a given title wins over the question", answers.TitleFrom("Checkout latency", "Why is checkout slow?", false), "Checkout latency"},
		{"a mention is dropped", answers.TitleFrom("@observer why is checkout slow", "", false), "why is checkout slow"},
		{"the first line without markers", answers.FirstLine("\n\n## > Pods ran out of memory\nmore"), "Pods ran out of memory"},
		{"only markers", answers.FirstLine("###"), "###"},
		{"nothing", answers.FirstLine(""), "Finding"},
		{"a long line", answers.FirstLine(strings.Repeat("a", 199) + "  b" + strings.Repeat("c", 50)), strings.Repeat("a", 199)},
	} {
		if tc.got != tc.want {
			t.Errorf("%s: got %q, want %q", tc.name, tc.got, tc.want)
		}
	}
	if got := answers.Words("| a | b |\n|---|:-:|\n| c | d |\n\nfive  six"); got != 6 {
		t.Errorf("words = %d, want 6", got)
	}
}

func TestEvidencePanelsAreNumberedAndLaidOutInTwoColumns(t *testing.T) {
	t.Parallel()
	got := evidence(t, 3)
	var layout []string
	for _, p := range got {
		layout = append(layout, fmt.Sprintf("%s@%d,%d", p.ID, p.GridPos.X/12, p.GridPos.Y/8))
	}
	if strings.Join(layout, " ") != "evidence-1@0,0 evidence-2@1,0 evidence-3@0,1" || got[0].GridPos.W != 12 || got[0].GridPos.H != 8 {
		t.Errorf("layout = %v", layout)
	}
	if _, err := answers.EvidenceSpecWith("e", from, to, []json.RawMessage{json.RawMessage(`{"type":"text","content":"x"}`), json.RawMessage(`[]`)}, nil); err == nil ||
		err.Error() != "evidence[1] must be a JSON object" {
		t.Errorf("err = %v", err)
	}
	if _, err := answers.EvidenceSpecWith("e", from, to, []json.RawMessage{json.RawMessage(`{"type":"nope"}`)}, nil); err == nil {
		t.Error("an invalid panel was accepted")
	}

	d := answers.Answer{Title: "T", Markdown: "Lead\nrest", From: from, To: to, Evidence: got}.Spec()
	if d.Title != "T" || d.Description != "Lead" || d.Time.From != "2026-11-20T10:00:00Z" || d.Time.To != "2026-11-20T11:00:00Z" || len(d.Panels) != 3 {
		t.Errorf("spec = %+v", d)
	}
	if r := (answers.Window{From: from, To: to}).Range(); r.From != "2026-11-20T10:00:00Z" {
		t.Errorf("range = %+v", r)
	}
	c := answers.Conclusion{From: from, To: to, Windows: map[string]answers.Window{"evidence-1": {From: to, To: to}}}
	if !c.WindowOf("evidence-1").From.Equal(to) || !c.WindowOf("evidence-2").From.Equal(from) {
		t.Error("conclusion windows")
	}
}

func TestAFindingRendersEveryFieldForTheAPI(t *testing.T) {
	t.Parallel()
	score, reads, onset, knock := 0.5, 3, from, 0
	f := answers.Answer{
		ID: "f", Title: "T", Markdown: "M", From: from, To: to, CreatedAt: to, AskOnID: "d", AskOnTitle: "Board",
		Evidence: evidence(t, 1), Windows: map[string]answers.Window{"evidence-1": {From: from.Add(-time.Hour), To: to}},
		Claims: []answers.Claim{{Text: "12 errors", Figures: []answers.Figure{{Text: "12", Value: 12, Unit: "errors"}}}},
		Structured: answers.Structured{
			RootCause: &answers.RootCause{Component: "c", Kind: "deploy", Summary: "s"}, Onset: &onset, Impact: "i", Confidence: "low",
			Causes: []answers.Cause{
				{Component: answers.Component{Kind: "pod", Name: "c", Namespace: "n"}, Kind: "deploy", Mechanism: "m", Trigger: &answers.Trigger{Kind: "deploy", Key: "v2"},
					Affected: []answers.Component{{Kind: "service", Name: "a"}}, Evidence: answers.CauseEvidence{Facts: []string{"f1"}}, Score: &score, Band: "medium", Stated: true, Reads: &reads},
				{Component: answers.Component{Kind: "pod", Name: "d"}, KnockOnOf: &knock, Estimate: "low"},
			},
			Hypotheses: []answers.Hypothesis{{Text: "h", Status: answers.HypothesisRuledOut, Detail: "d"}},
		},
	}

	raw, err := json.Marshal(answers.JSONOf(f, "https://x/o/f"))
	if err != nil {
		t.Fatal(err)
	}
	var got map[string]any
	if err := json.Unmarshal(raw, &got); err != nil {
		t.Fatal(err)
	}
	causes := got["causes"].([]any)
	first, second := causes[0].(map[string]any), causes[1].(map[string]any)
	if first["relation"] != "independent" || first["confidence"] != 0.5 || first["reads"] != 3.0 || first["trigger"].(map[string]any)["value"] != nil ||
		first["component"].(map[string]any)["namespace"] != "n" || len(first["affected"].([]any)) != 1 || len(first["evidence"].(map[string]any)["panels"].([]any)) != 0 {
		t.Errorf("first cause = %v", first)
	}
	if second["relation"] != "knock_on" || second["knock_on_of"] != 0.0 || second["band"] != nil || second["estimate"] != "low" || second["trigger"] != nil {
		t.Errorf("second cause = %v", second)
	}
	if got["strength"] != 3.0 || got["root_cause"].(map[string]any)["component"] != "c" || got["onset"] != "2026-11-20T10:00:00Z" || got["impact"] != "i" {
		t.Errorf("structured = %v", got)
	}
	if h := got["hypotheses"].([]any)[0].(map[string]any); h["detail"] != "d" || len(h["evidence"].([]any)) != 0 {
		t.Errorf("hypothesis = %v", h)
	}
	if c := got["claims"].([]any)[0].(map[string]any); c["inferred"] != true || c["figures"].([]any)[0].(map[string]any)["unit"] != "errors" {
		t.Errorf("claim = %v", c)
	}
	if w := got["evidence_windows"].([]any)[0].(map[string]any); w["own"] != true || w["from"] != "2026-11-20T09:00:00Z" {
		t.Errorf("window = %v", w)
	}
	if got["ask_on"].(map[string]any)["title"] != "Board" || got["url"] != "https://x/o/f" || got["unverified"] == nil || got["checked"] == nil {
		t.Errorf("finding = %v", got)
	}

	empty := answers.JSONOf(answers.Answer{}, "")
	if empty.Evidence == nil || empty.URL != nil || empty.AskOn != nil || empty.Causes == nil || empty.Unverified == nil {
		t.Errorf("empty = %+v", empty)
	}
}

func TestStoredColumnsReadBackAsStructuredFields(t *testing.T) {
	t.Parallel()
	text := func(s string) pgtype.Text { return pgtype.Text{String: s, Valid: true} }
	row := dbsqlc.Answer{
		RootCauseComponent: text("db"), RootCauseKind: text("resource"), RootCauseSummary: text("Full disk"),
		Onset: pgtype.Timestamptz{Time: from, Valid: true}, Confidence: text("high"), Causes: []byte(`[{"component":{"kind":"other","name":"db"},"estimate":"high","stated":true}]`), Hypotheses: []byte(`{}`),
	}

	got := answers.StructuredOf(row)

	if len(got.Causes) != 1 || got.Causes[0].Component.Name != "db" || got.Causes[0].Estimate != "high" || got.RootCause == nil || got.RootCause.Summary != "Full disk" || !got.Onset.Equal(from) || got.Hypotheses != nil {
		t.Errorf("structured = %+v", got)
	}
	if unreadable := answers.StructuredOf(dbsqlc.Answer{Causes: []byte(`not json`)}); unreadable.Causes != nil {
		t.Errorf("unreadable causes = %+v", unreadable.Causes)
	}
	if none := answers.StructuredOf(dbsqlc.Answer{}); none.Causes != nil || none.RootCause != nil {
		t.Errorf("empty = %+v", none)
	}
	for _, raw := range [][]byte{nil, []byte(`{`)} {
		if got := answers.UnverifiedOf(raw); got == nil || len(got) != 0 {
			t.Errorf("unverified of %q = %v", raw, got)
		}
	}
}
