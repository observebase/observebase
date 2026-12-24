package digest

import (
	"encoding/json"
	"fmt"
	"reflect"
	"strings"
	"testing"
	"unicode/utf8"
)

func TestBuildCutsTheRootOnARuneBoundary(t *testing.T) {
	root := strings.Repeat("é", 150)
	d := Build(Facts{Root: root})
	if len(d.Root) > MaxText {
		t.Fatalf("root is %d bytes, want at most %d", len(d.Root), MaxText)
	}
	if !utf8.ValidString(d.Root) {
		t.Fatalf("root %q is not valid UTF-8", d.Root)
	}
	if !strings.HasSuffix(d.Root, "…") {
		t.Fatalf("root %q has no cut mark", d.Root)
	}
}

func TestBuildKeepsAShortRoot(t *testing.T) {
	if got := Build(Facts{Root: "why is checkout slow"}).Root; got != "why is checkout slow" {
		t.Fatalf("root = %q", got)
	}
}

func TestBuildRuns(t *testing.T) {
	tests := []struct {
		name string
		run  *Run
	}{
		{"failed", &Run{ID: "r1", State: "failed", ResultKind: "none"}},
		{"canceled", &Run{ID: "r2", State: "canceled", ResultKind: "none"}},
		{"succeeded", &Run{ID: "r3", State: "succeeded", ResultKind: "answer"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			d := Build(Facts{Root: "ask", Run: tt.run})
			if d.Run == nil || *d.Run != *tt.run {
				t.Fatalf("run = %+v, want %+v", d.Run, tt.run)
			}
			if d.Answer != nil || d.Proposal != nil {
				t.Fatalf("a run with no saved result carries answer %+v proposal %+v", d.Answer, d.Proposal)
			}
		})
	}
}

func TestBuildCopiesTheRun(t *testing.T) {
	run := &Run{ID: "r", State: "failed", ResultKind: "none"}
	d := Build(Facts{Run: run})
	run.State = "succeeded"
	if d.Run.State != "failed" {
		t.Fatal("the digest shares the caller's run")
	}
}

func TestBuildWithoutARun(t *testing.T) {
	d := Build(Facts{Root: "resolved by hand", Resolved: true})
	if d.Run != nil || d.Answer != nil || d.Proposal != nil {
		t.Fatalf("digest = %+v", d)
	}
	if !d.Resolved || d.V != Version {
		t.Fatalf("digest = %+v", d)
	}
}

func TestBuildAnswerVersusProposal(t *testing.T) {
	answer := Build(Facts{Answer: &AnswerFacts{Title: "Checkout latency", LeadingCause: "Redis failover"}})
	if answer.Answer == nil || answer.Answer.Title != "Checkout latency" || answer.Answer.LeadingCause != "Redis failover" || answer.Proposal != nil {
		t.Fatalf("answer digest = %+v", answer)
	}
	proposal := Build(Facts{Proposal: &Proposal{Title: "Add a latency panel"}})
	if proposal.Proposal == nil || proposal.Proposal.Title != "Add a latency panel" || proposal.Answer != nil {
		t.Fatalf("proposal digest = %+v", proposal)
	}
	both := Build(Facts{Answer: &AnswerFacts{Title: "a"}, Proposal: &Proposal{Title: "p"}})
	if both.Answer == nil || both.Proposal != nil {
		t.Fatalf("an answer and a proposal give %+v", both)
	}
}

func TestBuildCutsAnswerAndProposalText(t *testing.T) {
	long := strings.Repeat("x", 500)
	answer := Build(Facts{Answer: &AnswerFacts{Title: long, LeadingCause: long}})
	if len(answer.Answer.Title) > MaxText || len(answer.Answer.LeadingCause) > MaxText {
		t.Fatalf("answer text is %d and %d bytes", len(answer.Answer.Title), len(answer.Answer.LeadingCause))
	}
	proposal := Build(Facts{Proposal: &Proposal{Title: long}})
	if len(proposal.Proposal.Title) > MaxText {
		t.Fatalf("proposal title is %d bytes", len(proposal.Proposal.Title))
	}
}

func TestBuildHidesARestrictedAnswer(t *testing.T) {
	d := Build(Facts{
		Run:    &Run{ID: "r", State: "succeeded", ResultKind: "answer"},
		Answer: &AnswerFacts{Title: "Audit trail shows a break-in", LeadingCause: "stolen key", Restricted: true},
	})
	if d.Answer == nil {
		t.Fatal("a restricted answer still says there is an answer")
	}
	raw, err := json.Marshal(d)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(raw), "break-in") || strings.Contains(string(raw), "stolen") {
		t.Fatalf("digest leaks a restricted answer: %s", raw)
	}
}

func TestBuildRefsAndLinks(t *testing.T) {
	refs := []Ref{{Kind: "dashboard", ID: "d1"}, {Kind: "panel", ID: "p1", Parent: "d1"}}
	links := []Ref{{Kind: "observation", ID: "o1"}}
	d := Build(Facts{Refs: refs, Links: links})
	if !reflect.DeepEqual(d.Refs, refs) || !reflect.DeepEqual(d.Links, links) {
		t.Fatalf("refs %+v links %+v", d.Refs, d.Links)
	}
	refs[0].ID = "changed"
	if d.Refs[0].ID != "d1" {
		t.Fatal("the digest shares the caller's refs")
	}
	if got := Build(Facts{}); got.Refs != nil || got.Links != nil {
		t.Fatalf("empty facts give refs %+v links %+v", got.Refs, got.Links)
	}
}

func TestBuildCapsRefsAndLinks(t *testing.T) {
	many := make([]Ref, MaxRefs+10)
	for i := range many {
		many[i] = Ref{Kind: "dashboard", ID: fmt.Sprint(i)}
	}
	d := Build(Facts{Refs: many, Links: many})
	if len(d.Refs) != MaxRefs || len(d.Links) != MaxRefs {
		t.Fatalf("refs %d links %d, want %d", len(d.Refs), len(d.Links), MaxRefs)
	}
}

func TestDigestRoundTripsThroughJSON(t *testing.T) {
	want := Build(Facts{
		Root:     "why is checkout slow",
		Run:      &Run{ID: "r", State: "succeeded", ResultKind: "answer"},
		Answer:   &AnswerFacts{Title: "Checkout latency", LeadingCause: "Redis failover"},
		Refs:     []Ref{{Kind: "panel", ID: "p", Parent: "d"}},
		Links:    []Ref{{Kind: "observation", ID: "o"}},
		Resolved: true,
	})
	raw, err := json.Marshal(want)
	if err != nil {
		t.Fatal(err)
	}
	var got Digest
	if err := json.Unmarshal(raw, &got); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("round trip gave %+v, want %+v", got, want)
	}
	for _, key := range []string{`"v":1`, `"root"`, `"run"`, `"result_kind"`, `"leading_cause"`, `"resolved":true`} {
		if !strings.Contains(string(raw), key) {
			t.Fatalf("%s is missing from %s", key, raw)
		}
	}
}

func TestDigestStaysSmall(t *testing.T) {
	long := strings.Repeat("é", 500)
	refs := make([]Ref, MaxRefs*2)
	for i := range refs {
		refs[i] = Ref{Kind: "dashboard", ID: "7f0c1f1e-3a52-4d8e-9a33-0d2f6a8b9c10", Parent: "7f0c1f1e-3a52-4d8e-9a33-0d2f6a8b9c11"}
	}
	d := Build(Facts{
		Root:   long,
		Run:    &Run{ID: "7f0c1f1e-3a52-4d8e-9a33-0d2f6a8b9c12", State: "succeeded", ResultKind: "answer"},
		Answer: &AnswerFacts{Title: long, LeadingCause: long},
		Refs:   refs,
		Links:  refs,
	})
	raw, err := json.Marshal(d)
	if err != nil {
		t.Fatal(err)
	}
	const bound = 6 * 1024
	if len(raw) > bound {
		t.Fatalf("digest is %d bytes, want at most %d", len(raw), bound)
	}
}

func TestLineSaysWhatTheThreadHoldsOnOneLine(t *testing.T) {
	d := Build(Facts{
		Root:     "Why is checkout slow?",
		Run:      &Run{ID: "r1", State: "succeeded", ResultKind: "answer"},
		Answer:   &AnswerFacts{Title: "Cache misses", LeadingCause: "cold cache"},
		Resolved: true,
	})
	want := "Why is checkout slow?; run succeeded, answer; answer: Cache misses, leading cause: cold cache; resolved"
	if got := d.Line(); got != want {
		t.Errorf("Line = %q, want %q", got, want)
	}
	if got := Build(Facts{Root: "Look", Run: &Run{ID: "r", State: "failed", ResultKind: "none"}, Proposal: &Proposal{Title: "Drop panel"}}).Line(); got != "Look; run failed; proposal: Drop panel" {
		t.Errorf("Line = %q", got)
	}
	if got := Build(Facts{Root: "Restricted", Answer: &AnswerFacts{Title: "secret", Restricted: true}}).Line(); got != "Restricted" {
		t.Errorf("a restricted answer showed in %q", got)
	}
}
