package answers

import (
	"encoding/json"
	"fmt"
	"slices"
	"strings"

	"github.com/observebase/observebase/pkg/spec"
)

const (
	MaxHypotheses        = 6
	MaxHypothesisRunes   = 160
	MaxHypothesisDetail  = 200
	HypothesisConfirmed  = "confirmed"
	HypothesisRuledOut   = "ruled_out"
	readKeyQuery         = "q:"
	readKeyFact          = "f:"
	readKeyTrace         = "t:"
	hypothesisStatusList = HypothesisConfirmed + " or " + HypothesisRuledOut
)

type Hypothesis struct {
	Text     string   `json:"text"`
	Status   string   `json:"status"`
	Evidence []string `json:"evidence,omitempty"`
	Detail   string   `json:"detail,omitempty"`
}

type HypothesisInput struct {
	Text     string   `json:"text"`
	Status   string   `json:"status"`
	Evidence []string `json:"evidence"`
	Detail   string   `json:"detail"`
}

func checkHypotheses(in []HypothesisInput) ([]Hypothesis, error) {
	if len(in) > MaxHypotheses {
		return nil, fmt.Errorf("hypotheses takes at most %d; keep the ones that decided the answer", MaxHypotheses)
	}
	var out []Hypothesis
	for i, raw := range in {
		at := fmt.Sprintf("hypotheses[%d]", i)
		text, err := sentence(at+".text", raw.Text, MaxHypothesisRunes)
		if err != nil {
			return nil, err
		}
		detail, err := sentence(at+".detail", raw.Detail, MaxHypothesisDetail)
		if err != nil {
			return nil, err
		}
		evidence, err := evidenceRefs(at+".evidence", raw.Evidence)
		switch {
		case err != nil:
			return nil, err
		case text == "":
			return nil, fmt.Errorf("%s.text is required: the possible cause in a few words", at)
		case raw.Status != HypothesisConfirmed && raw.Status != HypothesisRuledOut:
			return nil, fmt.Errorf("%s.status must be %s", at, hypothesisStatusList)
		case len(evidence) > MaxEvidence:
			return nil, fmt.Errorf("%s.evidence takes at most %d evidence ids", at, MaxEvidence)
		}
		out = append(out, Hypothesis{Text: text, Status: raw.Status, Evidence: evidence, Detail: detail})
	}
	return out, nil
}

func ruledOutOf(hypotheses []Hypothesis) []string {
	var out []string
	for _, h := range hypotheses {
		if h.Status == HypothesisRuledOut && len(out) < MaxRuledOut {
			out = append(out, h.Text)
		}
	}
	return out
}

func (s Structured) Strength() *int {
	for _, c := range s.Causes {
		if c.Stated && c.KnockOnOf == nil {
			return c.Reads
		}
	}
	return nil
}

func (in *SaveInput) SettleReads() {
	panels := map[string]spec.Panel{}
	for _, p := range in.Evidence {
		panels[p.ID] = p
	}
	for i := range in.Structured.Causes {
		n := readsOf(in.Structured.Causes[i].Evidence, panels)
		in.Structured.Causes[i].Reads = &n
	}
}

func readsOf(e CauseEvidence, panels map[string]spec.Panel) int {
	var keys []string
	add := func(key string) {
		if !slices.Contains(keys, key) {
			keys = append(keys, key)
		}
	}
	for _, q := range e.Queries {
		add(readKeyQuery + q)
	}
	if len(e.Queries) == 0 {
		for _, id := range e.Facts {
			add(readKeyFact + id)
		}
	}
	for _, id := range e.Panels {
		for _, q := range panels[id].Queries {
			if text := strings.TrimSpace(q.Query); text != "" {
				add(readKeyQuery + clipQuery(text))
			}
		}
	}
	for _, id := range e.TraceIDs {
		add(readKeyTrace + id)
	}
	return len(keys)
}

func encodeHypotheses(hypotheses []Hypothesis) ([]byte, error) {
	if len(hypotheses) == 0 {
		return nil, nil
	}
	raw, err := json.Marshal(hypotheses)
	if err != nil {
		return nil, fmt.Errorf("encode hypotheses: %w", err)
	}
	return raw, nil
}

func hypothesesOf(raw []byte) []Hypothesis {
	var hypotheses []Hypothesis
	if len(raw) == 0 || json.Unmarshal(raw, &hypotheses) != nil {
		return nil
	}
	return hypotheses
}
