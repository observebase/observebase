package modelproviders

import (
	"errors"
	"fmt"
	"net/netip"
	"net/url"
	"slices"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/observebase/observebase/internal/config"
	"github.com/observebase/observebase/internal/db/dbsqlc"
	"github.com/observebase/observebase/internal/egress"
	"github.com/observebase/observebase/internal/egress/domains"
	"github.com/observebase/observebase/internal/llm/catalogue"
)

const (
	KindAnthropic        = "anthropic"
	KindOpenAI           = "openai"
	KindOpenAICompatible = "openai_compatible"

	MaxProviders    = 20
	maxModels       = 50
	maxLabelRunes   = 60
	maxModelRunes   = 100
	maxBaseURLBytes = 2000
	maxAPIKeyBytes  = 4096
)

var Kinds = []string{KindAnthropic, KindOpenAI, KindOpenAICompatible}

var (
	ErrNotFound       = errors.New("model provider not found")
	ErrNoSecretKey    = errors.New("OBSERVEBASE_SECRET_KEY must be set to store a provider key")
	ErrTooMany        = errors.New("too many model providers")
	ErrLabelTaken     = errors.New("a model provider with this label already exists")
	ErrProvisioned    = errors.New("this model provider is defined in the model providers file on the server and cannot be changed here")
	ErrKeyRequired    = errors.New("this kind of provider needs a key")
	ErrAddressRefused = errors.New("the outbound allowlist is set by configuration and cannot list an address like this; use a domain name that is on the list")
	ErrAllowlistFull  = errors.New("the outbound allowlist is full")
)

type InvalidError struct {
	Fields []config.FieldError
}

func (e *InvalidError) Error() string {
	messages := make([]string, len(e.Fields))
	for i, f := range e.Fields {
		messages[i] = f.Error()
	}
	return strings.Join(messages, "; ")
}

type InUseError struct {
	Label string
	Model string
}

func (e *InUseError) Error() string {
	if e.Model != "" {
		return fmt.Sprintf("model %q of provider %q is named by a custom agent, a queued run or a queued chat turn; change those to another model first", e.Model, e.Label)
	}
	return fmt.Sprintf("model provider %q is named by a custom agent, a queued run or a queued chat turn; change those to another model first", e.Label)
}

type Provider struct {
	ID            string
	UID           string
	Kind          string
	Label         string
	BaseURL       string
	KeySet        bool
	Models        []string
	DefaultEffort string
	Provisioned   bool
	CreatedAt     time.Time
	UpdatedAt     time.Time
	List          ModelList
}

type Input struct {
	Kind          string
	Label         string
	BaseURL       string
	APIKey        string
	Models        []string
	DefaultEffort string
}

type Patch struct {
	Label         *string
	BaseURL       *string
	APIKey        *string
	Models        *[]string
	DefaultEffort *string
}

func providerOf(row dbsqlc.ModelProvider) Provider {
	return Provider{
		ID: row.ID.String(), UID: row.Uid, Kind: row.Kind, Label: row.Label,
		BaseURL: row.BaseUrl.String, KeySet: len(row.KeyCiphertext) > 0, Models: slices.Clone(row.Models),
		DefaultEffort: row.DefaultEffort.String, Provisioned: row.Provisioned, CreatedAt: row.CreatedAt.Time, UpdatedAt: row.UpdatedAt.Time,
	}
}

func StoredModel(uid, model string) string { return uid + "/" + model }

func parseStored(stored string) (uid, model string, ok bool) { return catalogue.RecordModel(stored) }

func harnessProvider(kind string) string {
	if kind == KindAnthropic {
		return config.LLMProviderAnthropic
	}
	return config.LLMProviderOpenAI
}

func effortsOf(kind string) []string { return config.LLMEfforts(harnessProvider(kind)) }

type endpoint struct {
	host string
}

var defaultHosts = map[string]string{KindAnthropic: "api.anthropic.com", KindOpenAI: "api.openai.com"}

func (e endpoint) domain() (domains.Pattern, bool) {
	pattern, err := domains.ParsePattern(e.host)
	return pattern, err == nil
}

func endpointOf(raw string) (endpoint, *config.FieldError) {
	field := func(message string) (endpoint, *config.FieldError) {
		return endpoint{}, &config.FieldError{Field: "base_url", Message: message}
	}
	if len(raw) > maxBaseURLBytes {
		return field("is too long")
	}
	u, err := url.Parse(raw)
	switch {
	case err != nil || u.Hostname() == "":
		return field("must be an http or https URL such as http://vllm:8000/v1")
	case u.Scheme != "http" && u.Scheme != "https":
		return field("must start with http:// or https://")
	case u.User != nil:
		return field("must not contain a login; use the key field")
	case u.RawQuery != "" || u.Fragment != "":
		return field("must not contain a query or a fragment")
	}
	host := strings.TrimSuffix(strings.ToLower(u.Hostname()), ".")
	if addr, err := netip.ParseAddr(strings.SplitN(host, "%", 2)[0]); err == nil {
		if egress.MetadataOrLinkLocal(addr) {
			return field("must not be a link-local, cloud metadata, unspecified or multicast address")
		}
	}
	return endpoint{host: host}, nil
}

type checked struct {
	kind          string
	label         string
	baseURL       string
	models        []string
	defaultEffort string
	host          *endpoint
}

func checkFields(kind, label, baseURL string, models []string, defaultEffort string) (checked, error) {
	var problems []config.FieldError
	out := checked{kind: kind, label: strings.TrimSpace(label), baseURL: strings.TrimSpace(baseURL), defaultEffort: strings.ToLower(strings.TrimSpace(defaultEffort))}
	if !slices.Contains(Kinds, kind) {
		problems = append(problems, config.FieldError{Field: "kind", Message: "must be one of " + strings.Join(Kinds, ", ")})
	}
	if n := utf8.RuneCountInString(out.label); n == 0 || n > maxLabelRunes || strings.ContainsFunc(out.label, unicode.IsControl) {
		problems = append(problems, config.FieldError{Field: "label", Message: fmt.Sprintf("must be 1 to %d characters without control characters", maxLabelRunes)})
	}
	switch {
	case out.baseURL != "":
		host, problem := endpointOf(out.baseURL)
		if problem != nil {
			problems = append(problems, *problem)
		} else {
			out.host = &host
		}
	case kind == KindOpenAICompatible:
		problems = append(problems, config.FieldError{Field: "base_url", Message: "is required for an openai_compatible provider"})
	}
	var modelProblem string
	out.models, modelProblem = cleanModels(models)
	if modelProblem != "" {
		problems = append(problems, config.FieldError{Field: "models", Message: modelProblem})
	}
	if out.defaultEffort != "" && slices.Contains(Kinds, kind) && !slices.Contains(effortsOf(kind), out.defaultEffort) {
		problems = append(problems, config.FieldError{Field: "default_effort", Message: "must be one of " + strings.Join(effortsOf(kind), ", ")})
	}
	if len(problems) > 0 {
		return checked{}, &InvalidError{Fields: problems}
	}
	return out, nil
}

func cleanModels(models []string) ([]string, string) {
	cleaned := make([]string, 0, len(models))
	for _, m := range models {
		m = strings.TrimSpace(m)
		switch {
		case m == "" || utf8.RuneCountInString(m) > maxModelRunes || strings.ContainsFunc(m, func(r rune) bool { return unicode.IsSpace(r) || unicode.IsControl(r) }):
			return nil, fmt.Sprintf("each model must be 1 to %d characters without spaces", maxModelRunes)
		case slices.Contains(cleaned, m):
			return nil, fmt.Sprintf("lists %q twice", m)
		}
		cleaned = append(cleaned, m)
	}
	if len(cleaned) > maxModels {
		return nil, fmt.Sprintf("must list at most %d models", maxModels)
	}
	return cleaned, ""
}

func checkKey(key string) *config.FieldError {
	if key == "" || len(key) > maxAPIKeyBytes || strings.ContainsFunc(key, unicode.IsControl) {
		return &config.FieldError{Field: "api_key", Message: fmt.Sprintf("must be 1 to %d characters on one line", maxAPIKeyBytes)}
	}
	return nil
}
