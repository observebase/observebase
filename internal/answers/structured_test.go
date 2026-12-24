package answers_test

import (
	"math"
	"strings"
	"testing"

	"github.com/observebase/observebase/internal/answers"
)

func cause(name string) answers.CauseInput {
	return answers.CauseInput{Component: answers.ComponentInput{Kind: "service", Name: name}, Kind: "deploy", Mechanism: "A bad build shipped"}
}

func withCause(edit func(*answers.CauseInput)) answers.StructuredInput {
	c := cause("checkout")
	edit(&c)
	return answers.StructuredInput{Causes: []answers.CauseInput{c}}
}

func TestAStructuredAnswerRefusesEachMalformedField(t *testing.T) {
	t.Parallel()
	knock := func(n int) *int { return &n }
	many := func(n int, item string) []string {
		return strings.Split(strings.TrimSuffix(strings.Repeat(item+",", n), ","), ",")
	}
	for _, tc := range []struct {
		name string
		in   answers.StructuredInput
		want string
	}{
		{"a partial root cause", answers.StructuredInput{RootCause: &answers.RootCauseInput{Component: "db"}}, "root_cause needs component, kind and summary together"},
		{"a root cause of an unknown kind", answers.StructuredInput{RootCause: &answers.RootCauseInput{Component: "db", Kind: "gremlins", Summary: "s"}}, "root_cause.kind must be one of deploy, config_or_flag"},
		{"a root cause component on two lines", answers.StructuredInput{RootCause: &answers.RootCauseInput{Component: "d\nb", Kind: "deploy", Summary: "s"}}, "root_cause.component is one plain line"},
		{"a long root cause summary", answers.StructuredInput{RootCause: &answers.RootCauseInput{Component: "db", Kind: "deploy", Summary: strings.Repeat("s", 301)}}, "root_cause.summary takes at most 300 characters"},
		{"no incident with a root cause", answers.StructuredInput{NoIncident: true, RootCause: &answers.RootCauseInput{Component: "db", Kind: "deploy", Summary: "s"}}, "no_incident is true, so root_cause must be left out"},
		{"no incident with causes", answers.StructuredInput{NoIncident: true, Causes: []answers.CauseInput{cause("a")}}, "no_incident is true, so causes must be left out"},
		{"a relative onset", answers.StructuredInput{Onset: "now-5m"}, "onset must be an absolute RFC 3339 time such as 2026-11-20T10:05:00Z"},
		{"an impact on two lines", answers.StructuredInput{Impact: "a\nb"}, "impact is one plain line with no line breaks"},
		{"a long impact", answers.StructuredInput{Impact: strings.Repeat("é", 301)}, "impact takes at most 300 characters; shorten it"},
		{"an unknown confidence", answers.StructuredInput{Confidence: "sure"}, "confidence must be one of high, medium, low"},
		{"too many ruled out", answers.StructuredInput{RuledOut: many(6, "x")}, "ruled_out takes at most 5 lines"},
		{"an empty next step", answers.StructuredInput{NextSteps: []string{" "}}, "next_steps takes no empty lines"},
		{"a long next step", answers.StructuredInput{NextSteps: []string{strings.Repeat("x", 201)}}, "next_steps takes at most 200 characters"},
		{"too many causes", answers.StructuredInput{Causes: []answers.CauseInput{cause("a"), cause("b"), cause("c"), cause("d"), cause("e"), cause("f"), cause("g")}}, "causes takes at most 6 causes"},
		{"a cause with no component name", withCause(func(c *answers.CauseInput) { c.Component.Name = " " }), "causes[0].component.name is required, as the telemetry names it"},
		{"a component on two lines", withCause(func(c *answers.CauseInput) { c.Component.Namespace = "a\tb" }), "causes[0].component.namespace is one plain line"},
		{"a long component name", withCause(func(c *answers.CauseInput) { c.Component.Name = strings.Repeat("n", 121) }), "causes[0].component.name takes at most 120 characters"},
		{"a component of an unknown kind", withCause(func(c *answers.CauseInput) { c.Component.Kind = "lambda" }), "causes[0].component.kind must be one of service, pod"},
		{"a cause with no mechanism", withCause(func(c *answers.CauseInput) { c.Mechanism = "" }), "causes[0].mechanism is required: one sentence on how the component failed"},
		{"a mechanism on two lines", withCause(func(c *answers.CauseInput) { c.Mechanism = "a\nb" }), "causes[0].mechanism is one plain line"},
		{"a cause of an unknown kind", withCause(func(c *answers.CauseInput) { c.Kind = "bad luck" }), "causes[0].kind must be one of deploy"},
		{"a trigger of an unknown kind", withCause(func(c *answers.CauseInput) { c.Trigger = &answers.TriggerInput{Kind: "moon", Key: "k"} }), "causes[0].trigger.kind must be one of feature_flag"},
		{"a trigger with no key", withCause(func(c *answers.CauseInput) { c.Trigger = &answers.TriggerInput{Kind: "deploy"} }), "causes[0].trigger.key is required"},
		{"a trigger key on two lines", withCause(func(c *answers.CauseInput) { c.Trigger = &answers.TriggerInput{Kind: "deploy", Key: "a\nb"} }), "causes[0].trigger.key is one plain line"},
		{"a long trigger value", withCause(func(c *answers.CauseInput) {
			c.Trigger = &answers.TriggerInput{Kind: "deploy", Key: "k", Value: strings.Repeat("v", 201)}
		}), "causes[0].trigger.value takes at most 200 characters"},
		{"a cause with a relative onset", withCause(func(c *answers.CauseInput) { c.Onset = "yesterday" }), "causes[0].onset must be an absolute RFC 3339 time"},
		{"too many affected", withCause(func(c *answers.CauseInput) {
			c.Affected = make([]answers.ComponentInput, 9)
		}), "causes[0].affected takes at most 8 components"},
		{"an affected component of an unknown kind", withCause(func(c *answers.CauseInput) {
			c.Affected = []answers.ComponentInput{{Kind: "lambda", Name: "x"}}
		}), "causes[0].affected[0].kind must be one of"},
		{"a knock-on of itself", withCause(func(c *answers.CauseInput) { c.KnockOnOf = knock(0) }), "causes[0].knock_on_of must be the index of another listed cause, from 0 to 0, not 0"},
		{"a knock-on out of range", withCause(func(c *answers.CauseInput) { c.KnockOnOf = knock(-1) }), "causes[0].knock_on_of must be the index of another listed cause"},
		{"a knock-on of a knock-on", answers.StructuredInput{Causes: []answers.CauseInput{
			func() answers.CauseInput { c := cause("a"); c.KnockOnOf = knock(1); return c }(),
			func() answers.CauseInput { c := cause("b"); c.KnockOnOf = knock(0); return c }(),
		}}, "causes[0].knock_on_of must name a cause that is not itself a knock-on"},
		{"too many facts", withCause(func(c *answers.CauseInput) { c.Evidence.Facts = many(13, "f1") }), "causes[0].evidence.facts takes at most 12 fact ids"},
		{"too many trace ids", withCause(func(c *answers.CauseInput) { c.Evidence.TraceIDs = many(5, "0123456789abcdef") }), "causes[0].evidence.trace_ids takes at most 4 trace ids"},
		{"too many panels", withCause(func(c *answers.CauseInput) { c.Evidence.Panels = many(9, "evidence-1") }), "causes[0].evidence.panels takes at most 8 evidence ids"},
		{"a panel that is not an evidence id", withCause(func(c *answers.CauseInput) { c.Evidence.Panels = []string{"panel-1"} }), "causes[0].evidence.panels takes evidence ids such as evidence-1"},
		{"a fact that is not a fact id", withCause(func(c *answers.CauseInput) { c.Evidence.Facts = []string{"fact 3"} }), "causes[0].evidence.facts takes fact ids such as f3"},
		{"a trace id of the wrong length", withCause(func(c *answers.CauseInput) { c.Evidence.TraceIDs = []string{"abc"} }), "causes[0].evidence.trace_ids takes 16 or 32 hex digit trace ids"},
		{"an unknown estimate", withCause(func(c *answers.CauseInput) { c.Estimate = "certain" }), "causes[0].estimate must be one of high, medium, low"},
		{"a root cause that disagrees with the first cause", answers.StructuredInput{
			RootCause: &answers.RootCauseInput{Component: "payments", Kind: "deploy", Summary: "s"}, Causes: []answers.CauseInput{cause("checkout")},
		}, "root_cause must describe causes[0], with the same component and kind"},
		{"too many hypotheses", answers.StructuredInput{Hypotheses: make([]answers.HypothesisInput, 7)}, "hypotheses takes at most 6"},
		{"a hypothesis with no text", answers.StructuredInput{Hypotheses: []answers.HypothesisInput{{Status: answers.HypothesisConfirmed}}}, "hypotheses[0].text is required"},
		{"a hypothesis on two lines", answers.StructuredInput{Hypotheses: []answers.HypothesisInput{{Text: "a\nb"}}}, "hypotheses[0].text is one plain line"},
		{"a long hypothesis detail", answers.StructuredInput{Hypotheses: []answers.HypothesisInput{{Text: "t", Detail: strings.Repeat("d", 201)}}}, "hypotheses[0].detail takes at most 200 characters"},
		{"a hypothesis of an unknown status", answers.StructuredInput{Hypotheses: []answers.HypothesisInput{{Text: "t", Status: "maybe"}}}, "hypotheses[0].status must be confirmed or ruled_out"},
		{"a hypothesis citing a non-evidence id", answers.StructuredInput{Hypotheses: []answers.HypothesisInput{{Text: "t", Status: answers.HypothesisConfirmed, Evidence: []string{"e1"}}}}, "hypotheses[0].evidence takes evidence ids"},
		{"a hypothesis citing too much", answers.StructuredInput{Hypotheses: []answers.HypothesisInput{{Text: "t", Status: answers.HypothesisConfirmed, Evidence: []string{
			"evidence-1", "evidence-2", "evidence-3", "evidence-4", "evidence-5", "evidence-6", "evidence-7", "evidence-8", "evidence-9",
		}}}}, "hypotheses[0].evidence takes at most 8 evidence ids"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			_, err := tc.in.Check()
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Errorf("err = %v, want it to contain %q", err, tc.want)
			}
		})
	}
}

func TestALegacyRootCauseBecomesTheFirstCause(t *testing.T) {
	t.Parallel()
	score := 0.9
	in := answers.StructuredInput{
		RootCause:  &answers.RootCauseInput{Component: " checkout ", Kind: "resource", Summary: "Out of memory", CauseGiven: answers.CauseGiven{Score: &score}},
		Onset:      "2026-11-20T12:05:00+02:00",
		Confidence: "medium",
	}

	got, err := in.Check()

	if err != nil {
		t.Fatal(err)
	}
	if len(got.Causes) != 1 {
		t.Fatalf("causes = %+v", got.Causes)
	}
	c := got.Causes[0]
	if c.Component != (answers.Component{Kind: "other", Name: "checkout"}) || c.Mechanism != "Out of memory" || c.Estimate != "medium" || !c.Stated ||
		c.Onset == nil || c.Onset.Location().String() != "UTC" || c.Onset.Hour() != 10 {
		t.Errorf("cause = %+v", c)
	}
	if got.RootCause == nil || *got.RootCause != (answers.RootCause{Component: "checkout", Kind: "resource", Summary: "Out of memory"}) {
		t.Errorf("root cause = %+v", got.RootCause)
	}
	if inputs := in.CauseInputs(); len(inputs) != 1 || inputs[0].Score != &score {
		t.Errorf("cause inputs = %+v, want the given score carried", inputs)
	}
}

func TestAStructuredAnswerCleansAndSettlesItsFields(t *testing.T) {
	t.Parallel()
	first := cause("checkout")
	first.Component.Namespace = "shop"
	first.Trigger = &answers.TriggerInput{Kind: " feature_flag ", Key: " new_cart ", Value: " on "}
	first.Onset = "2026-11-20T10:05:00Z"
	first.Affected = []answers.ComponentInput{{Kind: "service", Name: "frontend"}}
	first.Evidence = answers.EvidenceInput{
		Panels: []string{" evidence-1", "evidence-1"}, Facts: []string{"f1", " f1 ", "f22"},
		TraceIDs: []string{"0123456789ABCDEF", "0123456789abcdef", strings.Repeat("a", 32)},
	}
	first.Estimate = "high"
	second := cause("db")
	knock := 0
	second.KnockOnOf = &knock
	in := answers.StructuredInput{
		RootCause:  &answers.RootCauseInput{Component: "SHOP/checkout", Kind: "deploy", Summary: "s"},
		Causes:     []answers.CauseInput{first, second},
		Impact:     "  Checkout failed  ",
		NextSteps:  []string{" Roll back "},
		Hypotheses: []answers.HypothesisInput{{Text: "Bad deploy", Status: answers.HypothesisConfirmed}, {Text: "Disk full", Status: answers.HypothesisRuledOut, Detail: "Disks at 40%"}},
	}

	got, err := in.Check()

	if err != nil {
		t.Fatal(err)
	}
	c := got.Causes[0]
	if *c.Trigger != (answers.Trigger{Kind: "feature_flag", Key: "new_cart", Value: "on"}) || len(c.Affected) != 1 || c.Estimate != "high" {
		t.Errorf("cause = %+v", c)
	}
	if strings.Join(c.Evidence.Panels, ",") != "evidence-1" || strings.Join(c.Evidence.Facts, ",") != "f1,f22" ||
		strings.Join(c.Evidence.TraceIDs, ",") != "0123456789abcdef,"+strings.Repeat("a", 32) {
		t.Errorf("evidence = %+v", c.Evidence)
	}
	if c.Relation() != answers.RelationIndependent || got.Causes[1].Relation() != answers.RelationKnockOn {
		t.Errorf("relations = %s, %s", c.Relation(), got.Causes[1].Relation())
	}
	if got.RootCause.Component != "shop/checkout" || got.Impact != "Checkout failed" || got.NextSteps[0] != "Roll back" {
		t.Errorf("structured = %+v", got)
	}
	if strings.Join(got.RuledOut, ",") != "Disk full" || got.Hypotheses[1].Detail != "Disks at 40%" {
		t.Errorf("ruled out %v hypotheses %+v", got.RuledOut, got.Hypotheses)
	}
	if !in.Provided() || got.Empty() {
		t.Error("a full answer reads as empty")
	}
}

func TestAnEmptyStructuredAnswerIsNotProvided(t *testing.T) {
	t.Parallel()
	got, err := answers.StructuredInput{}.Check()
	if err != nil || !got.Empty() || (answers.StructuredInput{}).Provided() || got.Causes != nil || got.RuledOut != nil {
		t.Errorf("got %+v %v", got, err)
	}
	for _, in := range []answers.StructuredInput{{Impact: "x"}, {NoIncident: true}, {RuledOut: []string{"x"}}} {
		if !in.Provided() {
			t.Errorf("%+v is not provided", in)
		}
	}
}

func TestEvidenceScoresByKindsOfSignalAndWhatTheyPin(t *testing.T) {
	t.Parallel()
	all := []string{answers.SignalMetrics, answers.SignalLogs, answers.SignalTraces}
	for _, tc := range []struct {
		name  string
		in    answers.Signals
		score float64
		band  string
	}{
		{"nothing", answers.Signals{}, 0, answers.BandLow},
		{"one kind", answers.Signals{Kinds: []string{answers.SignalMetrics}}, 0.25, answers.BandLow},
		{"an unknown kind counts for nothing", answers.Signals{Kinds: []string{"profiles"}}, 0, answers.BandLow},
		{"three kinds", answers.Signals{Kinds: all}, 0.55, answers.BandMedium},
		{"an onset read", answers.Signals{Kinds: []string{answers.SignalLogs}, OnsetRead: true}, 0.3, answers.BandLow},
		{"an onset fact outweighs a read", answers.Signals{Kinds: []string{answers.SignalLogs}, OnsetRead: true, OnsetFact: true}, 0.4, answers.BandMedium},
		{"the high edge", answers.Signals{Kinds: []string{answers.SignalMetrics}, Component: true, OnsetFact: true, TriggerRead: true}, 0.7, answers.BandHigh},
		{"everything caps at one", answers.Signals{Kinds: all, Component: true, OnsetFact: true, TriggerRead: true, RuledOut: true}, 1, answers.BandHigh},
		{"no evidence caps the rest", answers.Signals{Component: true, OnsetFact: true, TriggerRead: true, RuledOut: true}, 0.3, answers.BandLow},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			score := answers.Score(tc.in)
			if score != tc.score || answers.BandOf(score) != tc.band {
				t.Errorf("score %v band %s, want %v %s", score, answers.BandOf(score), tc.score, tc.band)
			}
		})
	}
}

func TestGivenSignalsKeepOnlyKnownKinds(t *testing.T) {
	t.Parallel()
	got := answers.GivenSignals{Kinds: []string{"logs", "profiles", "traces"}, Component: true, OnsetRead: true, OnsetFact: true, TriggerRead: true, RuledOut: true}.Signals()
	if strings.Join(got.Kinds, ",") != "logs,traces" || !got.Component || !got.OnsetRead || !got.OnsetFact || !got.TriggerRead || !got.RuledOut {
		t.Errorf("signals = %+v", got)
	}
}

func TestScoringRanksCausesByBandAndNotesDisagreements(t *testing.T) {
	t.Parallel()
	knock := 0
	s := answers.Structured{Causes: []answers.Cause{
		{Component: answers.Component{Name: "a"}, Estimate: "high"},
		{Component: answers.Component{Name: "b", Namespace: "ns"}, KnockOnOf: &knock},
		{Component: answers.Component{Name: "c"}},
	}}
	given := 0.5
	notes := s.ScoreGiven([]answers.Signals{
		{},
		{Kinds: []string{"metrics", "logs", "traces"}, TriggerRead: true, Component: true},
	}, []answers.GivenScore{{}, {}, {Score: &given, Band: answers.BandMedium}})

	var order []string
	for _, c := range s.Causes {
		order = append(order, c.Component.Text()+":"+c.Band)
	}
	if strings.Join(order, ",") != "ns/b:high,c:medium,a:low" {
		t.Errorf("order = %v", order)
	}
	if s.Causes[0].KnockOnOf == nil || *s.Causes[0].KnockOnOf != 2 || *s.Causes[0].Score != 0.85 || !s.Causes[0].Stated || s.Causes[2].Stated {
		t.Errorf("causes = %+v", s.Causes)
	}
	if s.RootCause == nil || s.RootCause.Component != "c" {
		t.Errorf("root cause = %+v, want the first stated independent cause", s.RootCause)
	}
	want := "Confidence comes from the evidence, not the estimate: causes[0] (a): you estimated high, the evidence scores low (0.00); " +
		"causes[0] (a) scored 0.00, under 0.40, and is listed as unconfirmed."
	if got := answers.ScoreNote(notes); got != want {
		t.Errorf("note = %q\nwant %q", got, want)
	}
	if answers.ScoreNote(nil) != "" {
		t.Error("no notes gave a note")
	}
}

func TestAGivenScoreIsClampedAndABadOneIgnored(t *testing.T) {
	t.Parallel()
	high, nan := 1.7, math.NaN()
	s := answers.Structured{Causes: []answers.Cause{{Component: answers.Component{Name: "a"}}, {Component: answers.Component{Name: "b"}}}}

	s.ScoreGiven([]answers.Signals{{Kinds: []string{"logs"}}}, []answers.GivenScore{{Score: &nan}, {Score: &high, Band: "great"}})

	if *s.Causes[0].Score != 1 || s.Causes[0].Band != answers.BandHigh || s.Causes[0].Component.Name != "b" {
		t.Errorf("first = %+v", s.Causes[0])
	}
	if *s.Causes[1].Score != 0.25 || s.Causes[1].Band != answers.BandLow {
		t.Errorf("second = %+v", s.Causes[1])
	}
	plain := answers.Structured{Causes: []answers.Cause{{Component: answers.Component{Name: "a"}}}}
	if notes := plain.Score(nil); len(notes) != 1 || plain.RootCause != nil {
		t.Errorf("notes %v root %+v, want one unconfirmed note and no root cause", notes, plain.RootCause)
	}
}

func TestReadsCountEachQueryFactOrTraceOnce(t *testing.T) {
	t.Parallel()
	in := answers.SaveInput{
		Evidence: evidence(t, 2),
		Structured: answers.Structured{Causes: []answers.Cause{
			{Stated: true, Evidence: answers.CauseEvidence{Facts: []string{"f1", "f2"}, Panels: []string{"evidence-1", "evidence-2"}, TraceIDs: []string{"t1"}}},
			{Stated: true, Evidence: answers.CauseEvidence{Panels: []string{"evidence-1", "evidence-9"}}},
		}},
	}
	in.SettleReads()
	if got := *in.Structured.Causes[0].Reads; got != 5 {
		t.Errorf("reads = %d, want 2 facts, 2 panel queries and a trace", got)
	}
	if got := in.Structured.Strength(); got == nil || *got != 5 {
		t.Errorf("strength = %v", got)
	}

	in.Structured.GiveQueries(0, []string{"vector(1)", " vector(1) ", "", "rate(x[5m])"})
	in.Structured.GiveQueries(7, []string{"ignored"})
	in.SettleReads()
	if got := *in.Structured.Causes[0].Reads; got != 4 {
		t.Errorf("reads with queries = %d, want 2 queries, the second panel's query and a trace", got)
	}
	if got := *in.Structured.Causes[1].Reads; got != 1 {
		t.Errorf("second reads = %d, want one panel query", got)
	}
	if (answers.Structured{}).Strength() != nil {
		t.Error("no causes have a strength")
	}
}

func TestGivenQueriesAreTrimmedCappedAndClippedOnARuneBoundary(t *testing.T) {
	t.Parallel()
	long := "a" + strings.Repeat("é", 250)
	s := answers.Structured{Causes: []answers.Cause{{}}}

	s.GiveQueries(0, []string{long, "q1", "q2", "q3", "q4", "q5", "q6"})

	got := s.Causes[0].Evidence.Queries
	if len(got) != answers.MaxCauseQueries || got[0] != "a"+strings.Repeat("é", 199) || got[5] != "q5" {
		t.Errorf("queries = %d, first %d bytes", len(got), len(got[0]))
	}
}
