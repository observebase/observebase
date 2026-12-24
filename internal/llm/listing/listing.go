package listing

import (
	"errors"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"
)

const (
	MaxModels    = 500
	MaxModelRune = 100
	MaxLabelRune = 100
)

const (
	FailureUnauthorized = "unauthorized"
	FailureForbidden    = "forbidden"
	FailureRateLimited  = "rate_limited"
	FailureNotFound     = "not_found"
	FailureUnreachable  = "unreachable"
	FailureTimeout      = "timeout"
	FailureBadResponse  = "bad_response"
	FailureError        = "error"
	FailureRefused      = "address_refused"
	FailureKey          = "key_unreadable"
	FailureEmpty        = "empty_list"
)

var Failures = []string{
	FailureUnauthorized, FailureForbidden, FailureRateLimited, FailureNotFound,
	FailureUnreachable, FailureTimeout, FailureBadResponse, FailureError,
}

var failureTexts = map[string]string{
	FailureUnauthorized: "the provider refused the key",
	FailureForbidden:    "the key is not allowed to list models",
	FailureRateLimited:  "the provider is rate limiting; try again later",
	FailureNotFound:     "the provider has no model list at this address",
	FailureUnreachable:  "the provider could not be reached",
	FailureTimeout:      "the provider did not answer in time",
	FailureBadResponse:  "the provider's answer was not a model list",
	FailureError:        "the model list could not be fetched",
	FailureRefused:      "the address of this provider cannot be called; check the outbound allowlist",
	FailureKey:          "the stored key cannot be read; enter it again",
	FailureEmpty:        "the provider listed no models, so the last list is kept",
}

var ErrUnavailable = errors.New("the built-in agent is not running, so models cannot be listed")

type Model struct {
	ID    string `json:"id"`
	Label string `json:"label"`
}

type Request struct {
	Provider        string
	BaseURL         string
	APIKey          string
	PrivateNetworks []string
}

type Failure struct{ Code string }

func (f *Failure) Error() string {
	if text, ok := failureTexts[f.Code]; ok {
		return text
	}
	return failureTexts[FailureError]
}

func clean(s string, limit int) string {
	s = strings.TrimSpace(s)
	if utf8.RuneCountInString(s) > limit || strings.ContainsFunc(s, unicode.IsControl) {
		return ""
	}
	return s
}

func usableID(id string) bool {
	return id != "" && !strings.ContainsFunc(id, unicode.IsSpace)
}

func Clean(models []Model) []Model {
	out := make([]Model, 0, min(len(models), MaxModels))
	for _, m := range models {
		id := clean(m.ID, MaxModelRune)
		if !usableID(id) || slices.ContainsFunc(out, func(o Model) bool { return o.ID == id }) {
			continue
		}
		label := clean(m.Label, MaxLabelRune)
		if label == "" {
			label = id
		}
		out = append(out, Model{ID: id, Label: label})
		if len(out) == MaxModels {
			break
		}
	}
	return out
}
