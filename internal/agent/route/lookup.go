package route

import (
	"encoding/json"
	"slices"
	"strings"
	"unicode"

	wordlist "github.com/observebase/observebase/spec/route"
)

const maxLookupWords = 30

type Message struct {
	Text        string
	OnDashboard bool
	SourceTypes []string
}

var words = mustReadWords(wordlist.Words)

type wordLists struct {
	Write            []string `json:"write"`
	WritePhrases     []string `json:"writePhrases"`
	Incident         []string `json:"incident"`
	IncidentPhrases  []string `json:"incidentPhrases"`
	Change           []string `json:"change"`
	Explain          []string `json:"explain"`
	ExplainPhrases   []string `json:"explainPhrases"`
	OtherWork        []string `json:"otherWork"`
	OtherWorkPhrases []string `json:"otherWorkPhrases"`
	AskLeads         []string `json:"askLeads"`
	QuestionWords    []string `json:"questionWords"`

	SearchWords   []string `json:"searchWords"`
	SearchPhrases []string `json:"searchPhrases"`
	SearchWhich   []string `json:"searchWhich"`
	RefinePhrases []string `json:"refinePhrases"`
	RecordsOf     []string `json:"recordsOf"`
	RecordWords   []string `json:"recordWords"`
	RecordPhrases []string `json:"recordPhrases"`

	Log            []string `json:"log"`
	LogTypes       []string `json:"logTypes"`
	Trace          []string `json:"trace"`
	TracePhrases   []string `json:"tracePhrases"`
	TraceTypes     []string `json:"traceTypes"`
	Measure        []string `json:"measure"`
	MeasurePhrases []string `json:"measurePhrases"`
}

func mustReadWords(raw []byte) wordLists {
	var lists wordLists
	if err := json.Unmarshal(raw, &lists); err != nil {
		panic("route: the shared word lists do not parse: " + err.Error())
	}
	return lists
}

func IsLookup(m Message) bool {
	s := sentenceOf(m.Text)
	if len(m.SourceTypes) == 0 || len(s.words) > maxLookupWords || s.asksForOtherWork() {
		return false
	}
	if m.OnDashboard && !s.namesRecords() {
		return false
	}
	logs, traces := s.any(words.Log), s.any(words.Trace) || s.phrase(words.TracePhrases)
	if logs || traces {
		held := logs && holdsAny(m.SourceTypes, words.LogTypes) || traces && holdsAny(m.SourceTypes, words.TraceTypes)
		return held && s.asksToFind(m.OnDashboard)
	}
	return (s.any(words.Measure) || s.phrase(words.MeasurePhrases)) && s.asksToFind(false)
}

type sentence struct {
	words  []string
	joined string
}

func sentenceOf(text string) sentence {
	var s sentence
	for _, word := range strings.FieldsFunc(strings.ToLower(text), func(r rune) bool {
		return !unicode.IsLetter(r) && !unicode.Is(unicode.Nd, r) && r != '\''
	}) {
		s.words = append(s.words, strings.Trim(word, "'"))
	}
	s.joined = " " + strings.Join(s.words, " ") + " "
	return s
}

func (s sentence) any(of ...[]string) bool {
	return slices.ContainsFunc(s.words, func(word string) bool {
		return slices.ContainsFunc(of, func(list []string) bool { return slices.Contains(list, word) })
	})
}

func (s sentence) phrase(of ...[]string) bool {
	return slices.ContainsFunc(slices.Concat(of...), func(phrase string) bool { return strings.Contains(s.joined, " "+phrase+" ") })
}

func (s sentence) asksForOtherWork() bool {
	return s.any(words.Write, words.Incident, words.Change, words.Explain, words.OtherWork, words.AskLeads) ||
		s.phrase(words.WritePhrases, words.IncidentPhrases, words.ExplainPhrases, words.OtherWorkPhrases)
}

func (s sentence) namesRecords() bool {
	return s.any(words.RecordWords) || s.phrase(words.RecordPhrases, words.RecordsOf)
}

func (s sentence) asksToFind(onDashboard bool) bool {
	return !onDashboard && s.phrase(words.RefinePhrases) ||
		s.any(words.SearchWords) || s.phrase(words.SearchPhrases) ||
		s.any([]string{"which"}) && s.any(words.SearchWhich) ||
		s.phrase(words.RecordsOf) && !s.any(words.QuestionWords)
}

func holdsAny(types, of []string) bool {
	return slices.ContainsFunc(types, func(t string) bool { return slices.Contains(of, t) })
}
