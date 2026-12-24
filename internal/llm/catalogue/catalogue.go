package catalogue

import (
	"context"
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strings"

	"github.com/observebase/observebase/internal/llm/listing"
	"github.com/observebase/observebase/internal/llm/pricing"
)

const (
	CodeModelNotAllowed  = "model_not_allowed"
	CodeEffortNotAllowed = "effort_not_allowed"
	CodeModelUnpriced    = "model_unpriced"
)

const (
	UIDPrefix  = "prov-"
	UIDLetters = 8
)

var recordModel = regexp.MustCompile(`^(` + UIDPrefix + `[a-z2-7]{` + fmt.Sprint(UIDLetters) + `})/(.+)$`)

var claudeModel = regexp.MustCompile(`^claude-([a-z]+)-(\d+)(?:-(\d{1,2}))?(?:-\d{8})?$`)

func DisplayName(model string) string {
	m := claudeModel.FindStringSubmatch(model)
	if m == nil {
		return model
	}
	name := strings.ToUpper(m[1][:1]) + m[1][1:] + " " + m[2]
	if m[3] != "" {
		name += "." + m[3]
	}
	return name
}

func labelOf(model, listed string) string {
	if claudeModel.MatchString(model) {
		return DisplayName(model)
	}
	return listed
}

func RecordModel(stored string) (uid, model string, ok bool) {
	m := recordModel.FindStringSubmatch(stored)
	if m == nil {
		return "", "", false
	}
	return m[1], m[2], true
}

var (
	ErrModelNotAllowed  = errors.New("model is not one the agent may run on")
	ErrEffortNotAllowed = errors.New("effort is not one the model takes")
	ErrModelUnpriced    = errors.New("the model has no price, so the cost limit cannot hold; give it a price in OBSERVEBASE_LLM_PRICES_FILE, or remove the limit")
)

type Entry struct {
	ID            string   `json:"id"`
	Provider      string   `json:"provider"`
	ProviderLabel string   `json:"provider_label"`
	Environment   bool     `json:"environment"`
	Model         string   `json:"model"`
	Label         string   `json:"label"`
	Efforts       []string `json:"efforts"`
	DefaultEffort *string  `json:"default_effort"`
	Priced        bool     `json:"priced"`

	effort         string
	questionEffort string
	needsPrice     bool
}

func (e Entry) Stored() string {
	if e.Environment {
		return e.Model
	}
	return e.ID
}

func (e Entry) ProviderName() string {
	if e.Environment {
		return e.Provider
	}
	return e.ProviderLabel
}

type View struct {
	Models       []Entry `json:"models"`
	DefaultModel *string `json:"default_model"`
}

type Input struct {
	Provider       string
	ProviderLabel  string
	Record         bool
	Models         []string
	Fetched        []listing.Model
	Hidden         []string
	PricedOnly     bool
	Efforts        []string
	Effort         string
	QuestionEffort string
	Prices         pricing.Table
}

type Choice struct {
	Model  string
	Effort string
}

type Catalogue struct {
	entries []Entry
}

type Source interface {
	For(ctx context.Context) (Catalogue, error)
}

func (c Catalogue) For(context.Context) (Catalogue, error) { return c, nil }

func Merge(parts ...Catalogue) Catalogue {
	var merged Catalogue
	for _, part := range parts {
		merged.entries = append(merged.entries, part.entries...)
	}
	return merged
}

func (c Catalogue) WithDefault(chosen string) Catalogue {
	i := slices.IndexFunc(c.entries, func(e Entry) bool { return e.Stored() == chosen })
	if i <= 0 {
		return c
	}
	entries := make([]Entry, 0, len(c.entries))
	entries = append(entries, c.entries[i])
	entries = append(entries, c.entries[:i]...)
	return Catalogue{entries: append(entries, c.entries[i+1:]...)}
}

func (c Catalogue) Default() (Entry, bool) {
	if len(c.entries) == 0 {
		return Entry{}, false
	}
	return c.entries[0], true
}

func (c Catalogue) Offers(stored string) bool {
	return slices.ContainsFunc(c.entries, func(e Entry) bool { return e.Stored() == stored })
}

func (in Input) offered() []listing.Model {
	offered := make([]listing.Model, 0, len(in.Models)+len(in.Fetched))
	for _, model := range in.Models {
		label := model
		if i := slices.IndexFunc(in.Fetched, func(f listing.Model) bool { return f.ID == model }); i >= 0 {
			label = in.Fetched[i].Label
		}
		offered = append(offered, listing.Model{ID: model, Label: labelOf(model, label)})
	}
	for _, f := range in.Fetched {
		if slices.Contains(in.Hidden, f.ID) || slices.Contains(in.Models, f.ID) || in.PricedOnly && !in.priced(f.ID) {
			continue
		}
		offered = append(offered, listing.Model{ID: f.ID, Label: labelOf(f.ID, f.Label)})
	}
	if len(offered) == 0 && !in.Record {
		offered = append(offered, listing.Model{ID: in.Provider, Label: in.Provider})
	}
	return offered
}

func (in Input) priced(model string) bool {
	price, found := in.Prices.Lookup(model)
	return found && price.Complete()
}

func New(in Input) Catalogue {
	var c Catalogue
	if in.Provider == "" {
		return c
	}
	for _, model := range in.offered() {
		efforts := modelEfforts(model.ID, in.Efforts)
		effort, questionEffort := takenOrNone(efforts, in.Effort), takenOrNone(efforts, in.QuestionEffort)
		c.entries = append(c.entries, Entry{
			ID:             in.Provider + "/" + model.ID,
			Provider:       in.Provider,
			ProviderLabel:  in.ProviderLabel,
			Environment:    !in.Record,
			Model:          model.ID,
			Label:          model.Label,
			Efforts:        efforts,
			DefaultEffort:  textOrNil(effort),
			Priced:         in.priced(model.ID),
			effort:         effort,
			questionEffort: questionEffort,
			needsPrice:     in.PricedOnly,
		})
	}
	return c
}

func textOrNil(s string) *string {
	if s == "" {
		return nil
	}
	return &s
}

func (c Catalogue) Empty() bool { return len(c.entries) == 0 }

func (c Catalogue) View() View {
	v := View{Models: make([]Entry, 0, len(c.entries))}
	for _, e := range c.entries {
		e.Efforts = slices.Clone(e.Efforts)
		v.Models = append(v.Models, e)
	}
	if len(c.entries) > 0 {
		id := c.entries[0].ID
		v.DefaultModel = &id
	}
	return v
}

func (c Catalogue) Models() []string {
	names := make([]string, 0, len(c.entries))
	for _, e := range c.entries {
		names = append(names, e.Stored())
	}
	return names
}

func (c Catalogue) DefaultModel() string {
	if len(c.entries) == 0 {
		return ""
	}
	return c.entries[0].Stored()
}

func (c Catalogue) entry(requested string) (Entry, bool) {
	if i := slices.IndexFunc(c.entries, func(e Entry) bool { return e.ID == requested }); i >= 0 {
		return c.entries[i], true
	}
	if i := slices.IndexFunc(c.entries, func(e Entry) bool { return e.Environment && e.Model == requested }); i >= 0 {
		return c.entries[i], true
	}
	var matches []Entry
	for _, e := range c.entries {
		if !e.Environment && e.Model == requested {
			matches = append(matches, e)
		}
	}
	if len(matches) == 1 {
		return matches[0], true
	}
	return Entry{}, false
}

func (c Catalogue) Priced(model *string) bool {
	if c.Empty() {
		return true
	}
	chosen := c.entries[0]
	if model != nil {
		found, ok := c.entry(*model)
		if !ok {
			return false
		}
		chosen = found
	}
	return chosen.Priced
}

func (c Catalogue) CheckPriced(stored string) error {
	if e, ok := c.entry(stored); ok && e.needsPrice && !e.Priced {
		return fmt.Errorf("%s: %w", e.ID, ErrModelUnpriced)
	}
	return nil
}

func (c Catalogue) Resolve(model, effort *string) (Choice, error) {
	if c.Empty() {
		return Choice{}, fmt.Errorf("%w; no model is configured", ErrModelNotAllowed)
	}
	chosen := c.entries[0]
	var choice Choice
	if model != nil {
		found, ok := c.entry(*model)
		if !ok {
			ids := make([]string, 0, len(c.entries))
			for _, e := range c.entries {
				ids = append(ids, e.ID)
			}
			return Choice{}, fmt.Errorf("%w; pick one of %s", ErrModelNotAllowed, strings.Join(ids, ", "))
		}
		chosen, choice.Model = found, found.Stored()
	}
	if effort != nil {
		level := strings.ToLower(strings.TrimSpace(*effort))
		if !slices.Contains(chosen.Efforts, level) {
			return Choice{}, fmt.Errorf("%w; %s takes %s", ErrEffortNotAllowed, chosen.ID, listOf(chosen.Efforts))
		}
		choice.Effort = level
	}
	return choice, nil
}

func listOf(efforts []string) string {
	if len(efforts) == 0 {
		return "no effort"
	}
	return strings.Join(efforts, ", ")
}

func (c Catalogue) RunModel(chosen string) string {
	if e, ok := c.entry(chosen); ok {
		return e.Stored()
	}
	return c.DefaultModel()
}

func (c Catalogue) Lost(chosen string) bool {
	if _, found := c.entry(chosen); found {
		return false
	}
	_, _, record := RecordModel(chosen)
	return record
}

func (c Catalogue) Takes(model, effort string) bool {
	e, ok := c.entry(model)
	return ok && slices.Contains(e.Efforts, effort)
}

func (c Catalogue) RunEffort(model, chosen string, investigates bool) string {
	e, ok := c.entry(model)
	if !ok {
		if c.Empty() {
			return ""
		}
		e = c.entries[0]
	}
	if slices.Contains(e.Efforts, chosen) {
		return chosen
	}
	if investigates {
		return e.questionEffort
	}
	return e.effort
}
