package config

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"

	"github.com/observebase/observebase/internal/specfiles"
)

const (
	WorkspaceDatasourcesFile     = "datasources.yaml"
	WorkspaceServiceAccountsFile = "service-accounts.yaml"
	WorkspaceMCPSourcesFile      = "mcp-sources.yaml"
	WorkspaceModelProvidersFile  = "model-providers.yaml"
)

type WorkspaceFiles struct {
	Dir                string
	Datasources        []Datasource
	ServiceAccounts    []ServiceAccount
	MCPSources         []MCPSource
	ModelProviders     []ModelProvider
	ModelProvidersFile string
}

func LoadWorkspaceFiles(lookup func(string) (string, bool), provisionDir, slug string) (WorkspaceFiles, error) {
	if provisionDir == "" {
		return WorkspaceFiles{}, nil
	}
	dir, err := specfiles.WorkspaceDir(provisionDir, slug)
	if err != nil {
		return WorkspaceFiles{}, err
	}
	if _, err := os.Stat(provisionDir); err != nil {
		return WorkspaceFiles{}, fmt.Errorf("%s: %w", envProvisionDir, err)
	}
	out := WorkspaceFiles{Dir: dir, ModelProvidersFile: filepath.Join(dir, WorkspaceModelProvidersFile)}
	var errs []error
	read := func(name string, load func(path string) error) {
		path := filepath.Join(dir, name)
		if _, err := os.Lstat(path); errors.Is(err, fs.ErrNotExist) {
			return
		}
		if err := load(path); err != nil {
			errs = append(errs, fmt.Errorf("%s: %w", path, err))
		}
	}
	read(WorkspaceDatasourcesFile, func(path string) (err error) {
		out.Datasources, err = loadDatasources(path, lookup)
		return err
	})
	read(WorkspaceServiceAccountsFile, func(path string) (err error) {
		out.ServiceAccounts, err = loadServiceAccounts(path, lookup)
		return err
	})
	read(WorkspaceMCPSourcesFile, func(path string) (err error) {
		out.MCPSources, err = loadMCPSources(path, lookup)
		return err
	})
	read(WorkspaceModelProvidersFile, func(path string) (err error) {
		out.ModelProviders, err = loadModelProviders(path, lookup)
		return err
	})
	return out, errors.Join(errs...)
}
