package config

import (
	"errors"
	"fmt"
	"strings"

	"github.com/observebase/observebase/internal/datasource"
)

func ValidModelProviderUID(uid string) bool {
	return mcpSourceUIDPattern.MatchString(uid)
}

type ModelProvider struct {
	UID           string
	Kind          string
	Label         string
	BaseURL       string
	Models        []string
	DefaultEffort string
	Key           datasource.Secret
}

type modelProvidersFile struct {
	ModelProviders *[]fileModelProvider `yaml:"modelProviders"`
}

type fileModelProvider struct {
	UID           string   `yaml:"uid"`
	Kind          string   `yaml:"kind"`
	Label         string   `yaml:"label"`
	BaseURL       string   `yaml:"baseUrl"`
	Models        []string `yaml:"models"`
	DefaultEffort string   `yaml:"defaultEffort"`
	SecretEnv     string   `yaml:"secretEnv"`
	SecretFile    string   `yaml:"secretFile"`
}

func loadModelProviders(path string, lookup func(string) (string, bool)) ([]ModelProvider, error) {
	var doc modelProvidersFile
	if err := readFile("model providers", path, &doc); err != nil {
		return nil, err
	}
	return doc.convert(lookup)
}

func (doc modelProvidersFile) convert(lookup func(string) (string, bool)) ([]ModelProvider, error) {
	if doc.ModelProviders == nil {
		return nil, errors.New("invalid model providers file: modelProviders: required")
	}
	var errs []error
	seen := map[string]int{}
	out := make([]ModelProvider, 0, len(*doc.ModelProviders))
	for i, raw := range *doc.ModelProviders {
		entryPath := fmt.Sprintf("modelProviders[%d]", i)
		provider, providerErrs := convertModelProvider(entryPath, raw, lookup)
		errs = append(errs, providerErrs...)
		if first, taken := seen[provider.UID]; taken {
			errs = append(errs, fmt.Errorf("%s.uid: %q is already used by modelProviders[%d]", entryPath, provider.UID, first))
		} else if provider.UID != "" {
			seen[provider.UID] = i
		}
		out = append(out, provider)
	}
	if err := errors.Join(errs...); err != nil {
		return nil, err
	}
	return out, nil
}

func convertModelProvider(path string, raw fileModelProvider, lookup func(string) (string, bool)) (ModelProvider, []error) {
	var errs []error
	if !ValidModelProviderUID(raw.UID) {
		errs = append(errs, fmt.Errorf("%s.uid: must match %s", path, mcpSourceUIDPattern))
	}
	provider := ModelProvider{
		UID: raw.UID, Kind: raw.Kind, Label: strings.TrimSpace(raw.Label), BaseURL: strings.TrimSpace(raw.BaseURL),
		Models: raw.Models, DefaultEffort: raw.DefaultEffort,
	}
	secret, secretErrs := resolveSecret(path, "secret", raw.SecretEnv, raw.SecretFile, false, lookup)
	errs = append(errs, secretErrs...)
	provider.Key = secret
	return provider, errs
}
