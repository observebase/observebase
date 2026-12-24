package answers

import (
	"encoding/json"
	"fmt"
	"math"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"github.com/observebase/observebase/internal/usertext"
)

const (
	MaxClaims          = 8
	MaxClaimRunes      = 300
	MaxClaimFigures    = 6
	MaxFigureTextRunes = 40
	MaxFigureUnitRunes = 16
	MaxQuantityRunes   = 80
)

var (
	evidenceRef  = regexp.MustCompile(`^evidence-([1-9][0-9]?)$`)
	leadingValue = regexp.MustCompile(`[-+]?[0-9][0-9,]*(?:\.[0-9]+)?(?:[eE][-+]?[0-9]+)?`)
)

type Figure struct {
	Text     string  `json:"text"`
	Value    float64 `json:"value"`
	Unit     string  `json:"unit,omitempty"`
	Quantity string  `json:"quantity,omitempty"`
}

type Claim struct {
	Text     string   `json:"text"`
	Figures  []Figure `json:"figures,omitempty"`
	Evidence []string `json:"evidence,omitempty"`
}

func (c Claim) Inferred() bool {
	return len(c.Evidence) == 0
}

type FigureInput struct {
	Text     string   `json:"text"`
	Value    *float64 `json:"value"`
	Unit     string   `json:"unit"`
	Quantity string   `json:"quantity"`
}

type ClaimInput struct {
	Text     string        `json:"text"`
	Figures  []FigureInput `json:"figures"`
	Evidence []string      `json:"evidence"`
}

func CheckClaims(in []ClaimInput) ([]Claim, error) {
	if len(in) > MaxClaims {
		return nil, fmt.Errorf("claims takes at most %d claims; merge the minor ones", MaxClaims)
	}
	var out []Claim
	for i, raw := range in {
		claim, err := checkClaim(fmt.Sprintf("claims[%d]", i), raw)
		if err != nil {
			return nil, err
		}
		out = append(out, claim)
	}
	return out, nil
}

func checkClaim(at string, in ClaimInput) (Claim, error) {
	text, err := usertext.Clean(at+".text", in.Text, usertext.Line(MaxClaimRunes))
	switch {
	case err != nil:
		return Claim{}, err
	case len(in.Figures) > MaxClaimFigures:
		return Claim{}, fmt.Errorf("%s.figures takes at most %d figures", at, MaxClaimFigures)
	case len(in.Evidence) > MaxEvidence:
		return Claim{}, fmt.Errorf("%s.evidence takes at most %d evidence ids", at, MaxEvidence)
	}
	out := Claim{Text: text}
	for j, f := range in.Figures {
		figure, err := checkFigure(fmt.Sprintf("%s.figures[%d]", at, j), f, text)
		if err != nil {
			return Claim{}, err
		}
		out.Figures = append(out.Figures, figure)
	}
	if out.Evidence, err = evidenceRefs(at+".evidence", in.Evidence); err != nil {
		return Claim{}, err
	}
	return out, nil
}

func checkFigure(at string, in FigureInput, claim string) (Figure, error) {
	text, err := sentence(at+".text", in.Text, MaxFigureTextRunes)
	if err != nil {
		return Figure{}, err
	}
	unit, err := sentence(at+".unit", in.Unit, MaxFigureUnitRunes)
	if err != nil {
		return Figure{}, err
	}
	quantity, err := sentence(at+".quantity", in.Quantity, MaxQuantityRunes)
	if err != nil {
		return Figure{}, err
	}
	switch {
	case text == "":
		return Figure{}, fmt.Errorf("%s.text is required: the number as the sentence writes it", at)
	case !strings.Contains(claim, text):
		return Figure{}, fmt.Errorf("%s.text %q is not in the claim's text; give the number exactly as the sentence writes it", at, text)
	}
	value, ok := figureValue(in.Value, text)
	if !ok {
		return Figure{}, fmt.Errorf("%s.value is required: the number %q stands for, as a plain number", at, text)
	}
	return Figure{Text: text, Value: value, Unit: unit, Quantity: quantity}, nil
}

func figureValue(given *float64, text string) (float64, bool) {
	if given != nil {
		return *given, !math.IsNaN(*given) && !math.IsInf(*given, 0)
	}
	found := leadingValue.FindString(text)
	if found == "" {
		return 0, false
	}
	v, err := strconv.ParseFloat(strings.ReplaceAll(found, ",", ""), 64)
	return v, err == nil && !math.IsInf(v, 0)
}

func evidenceRefs(at string, raw []string) ([]string, error) {
	var out []string
	for _, id := range raw {
		id = strings.TrimSpace(id)
		if !evidenceRef.MatchString(id) {
			return nil, fmt.Errorf("%s takes evidence ids such as evidence-1, the first evidence panel of this finding", at)
		}
		if !slices.Contains(out, id) {
			out = append(out, id)
		}
	}
	return out, nil
}

func evidenceIndex(id string) int {
	m := evidenceRef.FindStringSubmatch(id)
	if m == nil {
		return 0
	}
	n, _ := strconv.Atoi(m[1])
	return n
}

type refError struct{ at, id string }

func (e refError) Error() string {
	return fmt.Sprintf("%s names %s, but the finding has no such evidence panel; cite only the panels sent in evidence, evidence-1 being the first", e.at, e.id)
}

func checkRefs(at string, ids []string, panels int) error {
	for _, id := range ids {
		if n := evidenceIndex(id); n < 1 || n > panels {
			return refError{at: at, id: id}
		}
	}
	return nil
}

func (in SaveInput) CheckEvidenceRefs() error {
	for i, c := range in.Claims {
		if err := checkRefs(fmt.Sprintf("claims[%d].evidence", i), c.Evidence, len(in.Evidence)); err != nil {
			return err
		}
	}
	for i, c := range in.Structured.Causes {
		if err := checkRefs(fmt.Sprintf("causes[%d].evidence.panels", i), c.Evidence.Panels, len(in.Evidence)); err != nil {
			return err
		}
	}
	for i, h := range in.Structured.Hypotheses {
		if err := checkRefs(fmt.Sprintf("hypotheses[%d].evidence", i), h.Evidence, len(in.Evidence)); err != nil {
			return err
		}
	}
	return nil
}

func encodeClaims(claims []Claim) ([]byte, error) {
	if len(claims) == 0 {
		return nil, nil
	}
	raw, err := json.Marshal(claims)
	if err != nil {
		return nil, fmt.Errorf("encode claims: %w", err)
	}
	return raw, nil
}

func claimsOf(raw []byte) []Claim {
	var claims []Claim
	if len(raw) == 0 || json.Unmarshal(raw, &claims) != nil {
		return nil
	}
	return claims
}
