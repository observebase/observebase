package cli

import (
	"bytes"
	"cmp"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net/url"
	"os"
	"path"
	"path/filepath"
	"runtime"
	"strings"

	"github.com/observebase/observebase/internal/workspacepath"
)

const (
	envServer    = "OBSERVEBASE_SERVER"
	envToken     = "OBSERVEBASE_TOKEN"
	envWorkspace = "OBSERVEBASE_WORKSPACE"

	msgSignIn = "not signed in, or the key is invalid; run observebase login"

	msgUserSignIn = "not signed in as a user, or that sign-in has ended; run observebase login --browser"
)

type fileConfig struct {
	Server    string
	Workspace string
	Token     string
	User      *userToken

	extra map[string]json.RawMessage
}

type userToken struct {
	Server    string `json:"server"`
	Token     string `json:"token"`
	ID        string `json:"id"`
	ExpiresAt string `json:"expires_at"`
	Name      string `json:"name"`
	Workspace string `json:"workspace,omitempty"`
	Unplaced  bool   `json:"needs_workspace,omitempty"`
}

func (p *userToken) savedFor(server *url.URL) bool {
	return p != nil && savedServerIs(p.Server, server)
}

func savedServerIs(saved string, server *url.URL) bool {
	parsed, err := normalizeServer(saved)
	return err == nil && sameServer(parsed, server)
}

type settings struct {
	server         string
	workspace      string
	token          string
	keyWorkspace   string
	loginWorkspace string
	unplaced       bool
	givenToken     bool
}

type address struct {
	root      *url.URL
	workspace string
}

func (a address) base() *url.URL {
	if a.workspace == "" {
		return a.root
	}
	return a.root.JoinPath(workspacepath.Base(a.workspace)) //nolint:gosec // the path goes to the server the user configured, with their own access
}

func configPath() (string, error) {
	base := os.Getenv("XDG_CONFIG_HOME")
	if base == "" || !filepath.IsAbs(base) {
		home, err := os.UserHomeDir()
		if err != nil {
			return "", fmt.Errorf("find the config directory: %w", err)
		}
		base = filepath.Join(home, ".config")
	}
	return filepath.Join(base, "observebase", "cli.json"), nil
}

func loadFileConfig(path string) (fileConfig, error) {
	var cfg fileConfig
	data, err := os.ReadFile(path) //nolint:gosec // the path is the user's CLI config location
	if errors.Is(err, fs.ErrNotExist) {
		return cfg, nil
	}
	if err != nil {
		return cfg, fmt.Errorf("read %s: %w", path, err)
	}
	fields, err := decodeFields(data)
	if err != nil {
		return fileConfig{}, fmt.Errorf("%s is not a valid CLI config (fix or delete it): %w", path, err)
	}
	for _, field := range fields {
		var target *string
		switch {
		case strings.EqualFold(field.name, "server"):
			target = &cfg.Server
		case strings.EqualFold(field.name, "token"):
			target = &cfg.Token
		case strings.EqualFold(field.name, "workspace"):
			target = &cfg.Workspace
		case strings.EqualFold(field.name, "user"):
			cfg.User = nil
			if err := json.Unmarshal(field.value, &cfg.User); err != nil {
				return fileConfig{}, fmt.Errorf("%s is not a valid CLI config (fix or delete it): field %q: %w", path, field.name, err)
			}
			continue
		default:
			if cfg.extra == nil {
				cfg.extra = make(map[string]json.RawMessage)
			}
			cfg.extra[field.name] = field.value
			continue
		}
		*target = ""
		if err := json.Unmarshal(field.value, target); err != nil {
			return fileConfig{}, fmt.Errorf("%s is not a valid CLI config (fix or delete it): field %q: %w", path, field.name, err)
		}
	}
	return cfg, nil
}

type rawField struct {
	name  string
	value json.RawMessage
}

func decodeFields(data []byte) ([]rawField, error) {
	decoder := json.NewDecoder(bytes.NewReader(data))
	first, err := decoder.Token()
	if err != nil {
		return nil, err
	}
	if first == nil {
		return nil, expectEnd(decoder)
	}
	if delim, ok := first.(json.Delim); !ok || delim != '{' {
		return nil, errors.New("the top level must be an object")
	}
	var fields []rawField
	for decoder.More() {
		key, err := decoder.Token()
		if err != nil {
			return nil, err
		}
		var value json.RawMessage
		if err := decoder.Decode(&value); err != nil {
			return nil, err
		}
		name, _ := key.(string)
		fields = append(fields, rawField{name: name, value: value})
	}
	if _, err := decoder.Token(); err != nil {
		return nil, err
	}
	return fields, expectEnd(decoder)
}

func expectEnd(decoder *json.Decoder) error {
	if _, err := decoder.Token(); !errors.Is(err, io.EOF) {
		return errors.New("unexpected data after the config object")
	}
	return nil
}

func saveFileConfig(path string, cfg fileConfig) error {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return fmt.Errorf("create %s: %w", dir, err)
	}
	if runtime.GOOS != "windows" {
		if err := os.Chmod(dir, 0o700); err != nil { //nolint:gosec // a directory needs the owner execute bit
			return fmt.Errorf("restrict %s: %w", dir, err)
		}
	}
	data, err := encodeConfig(cfg)
	if err != nil {
		return fmt.Errorf("encode the config: %w", err)
	}
	tmp, err := os.CreateTemp(dir, ".cli-*.tmp")
	if err != nil {
		return fmt.Errorf("write %s: %w", path, err)
	}
	defer func() { _ = os.Remove(tmp.Name()) }()
	if err := tmp.Chmod(0o600); err != nil {
		_ = tmp.Close()
		return fmt.Errorf("write %s: %w", path, err)
	}
	if _, err := tmp.Write(append(data, '\n')); err != nil {
		_ = tmp.Close()
		return fmt.Errorf("write %s: %w", path, err)
	}
	if err := tmp.Sync(); err != nil {
		_ = tmp.Close()
		return fmt.Errorf("write %s: %w", path, err)
	}
	if err := tmp.Close(); err != nil {
		return fmt.Errorf("write %s: %w", path, err)
	}
	if err := os.Rename(tmp.Name(), path); err != nil {
		return fmt.Errorf("write %s: %w", path, err)
	}
	syncDir(dir)
	return nil
}

func encodeConfig(cfg fileConfig) ([]byte, error) {
	fields := make(map[string]json.RawMessage, len(cfg.extra)+4)
	for name, raw := range cfg.extra {
		fields[name] = raw
	}
	values := map[string]any{}
	if cfg.Server != "" {
		values["server"] = cfg.Server
	}
	if cfg.Workspace != "" {
		values["workspace"] = cfg.Workspace
	}
	if cfg.Token != "" {
		values["token"] = cfg.Token
	}
	if cfg.User != nil {
		values["user"] = cfg.User
	}
	for name, value := range values {
		raw, err := json.Marshal(value)
		if err != nil {
			return nil, err
		}
		fields[name] = raw
	}
	return json.MarshalIndent(fields, "", "  ")
}

func syncDir(dir string) {
	if runtime.GOOS == "windows" {
		return
	}
	handle, err := os.Open(dir) //nolint:gosec // the directory is the user's CLI config location
	if err != nil {
		return
	}
	_ = handle.Sync()
	_ = handle.Close()
}

func (a *app) resolve() (settings, error) {
	return a.resolveWith(func(s *settings, saved fileConfig) error {
		if saved.Token == "" {
			return s.useLogin(saved.User)
		}
		if err := savedKeyApplies(s.server, saved.Server); err != nil {
			return err
		}
		s.token, s.keyWorkspace = saved.Token, saved.Workspace
		return nil
	})
}

func (a *app) resolveLogin() (settings, error) {
	return a.resolveWith(func(s *settings, saved fileConfig) error { return s.useLogin(saved.User) })
}

func (s *settings) useLogin(login *userToken) error {
	if login == nil {
		return nil
	}
	root, err := normalizeServer(s.server)
	if err != nil {
		return err
	}
	if login.savedFor(root) {
		s.token, s.loginWorkspace, s.unplaced = login.Token, login.Workspace, login.Unplaced
	}
	return nil
}

func (a *app) resolveWith(useSaved func(*settings, fileConfig) error) (settings, error) {
	resolved := settings{
		server:    cmp.Or(a.server, os.Getenv(envServer)),
		workspace: cmp.Or(a.workspace, os.Getenv(envWorkspace)),
		token:     cmp.Or(a.token, os.Getenv(envToken)),
	}
	resolved.givenToken = resolved.token != ""
	if resolved.server == "" || resolved.token == "" {
		path, err := configPath()
		if err != nil {
			return settings{}, err
		}
		saved, err := loadFileConfig(path)
		if err != nil {
			return settings{}, err
		}
		if resolved.server == "" {
			resolved.server = saved.Server
		}
		if resolved.token == "" {
			if err := useSaved(&resolved, saved); err != nil {
				return settings{}, err
			}
		}
	}
	resolved.token = strings.TrimSpace(resolved.token)
	return resolved, nil
}

func (s settings) address() (address, error) {
	addr, err := parseServer(s.server)
	if err != nil {
		return address{}, err
	}
	chosen, err := chosenWorkspace(addr.workspace, strings.TrimSpace(s.workspace))
	if err != nil {
		return address{}, err
	}
	if s.keyWorkspace != "" && chosen != "" && chosen != s.keyWorkspace {
		return address{}, fmt.Errorf("the saved key belongs to workspace %s; pass --token, or run observebase login --workspace %s", s.keyWorkspace, chosen)
	}
	addr.workspace = cmp.Or(chosen, s.keyWorkspace, s.loginWorkspace)
	return addr, nil
}

func chosenWorkspace(inServer, given string) (string, error) {
	if given == "" {
		return inServer, nil
	}
	if !workspacepath.ValidSlug(given) {
		return "", usagef("%q is not a workspace slug: lowercase letters, digits and single hyphens", text(given))
	}
	if inServer != "" && inServer != given {
		return "", usagef("the server address names workspace %s and --workspace or %s names %s; give one", inServer, envWorkspace, given)
	}
	return given, nil
}

func savedKeyApplies(server, savedServer string) error {
	current, err := normalizeServer(server)
	if err != nil {
		return err
	}
	owner := "another server"
	saved, err := normalizeServer(savedServer)
	if err == nil {
		if sameServer(current, saved) {
			return nil
		}
		owner = saved.String()
	}
	return fmt.Errorf("the saved key belongs to %s; pass --token or run observebase login --server %s", owner, current.String())
}

func sameServer(a, b *url.URL) bool {
	return strings.EqualFold(a.Scheme, b.Scheme) && strings.EqualFold(a.Host, b.Host) && a.Path == b.Path
}

func normalizeServer(raw string) (*url.URL, error) {
	addr, err := parseServer(raw)
	return addr.root, err
}

func parseServer(raw string) (address, error) {
	u, err := cleanServer(raw)
	if err != nil {
		return address{}, err
	}
	prefix, slug, found := strings.Cut(u.Path, workspacepath.Prefix)
	if !found || strings.Contains(slug, "/") {
		return address{root: u}, nil
	}
	if !workspacepath.ValidSlug(slug) {
		return address{}, fmt.Errorf("%q in the server address is not a workspace slug", text(slug))
	}
	u.Path = prefix
	return address{root: u, workspace: slug}, nil
}

func cleanServer(raw string) (*url.URL, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return nil, errNoServer
	}
	u, err := url.Parse(raw)
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Hostname() == "" || u.Opaque != "" {
		return nil, errors.New("the server must be an absolute http or https URL such as https://observebase.example.com")
	}
	if u.User != nil {
		return nil, errors.New("the server URL must not contain credentials")
	}
	if u.RawQuery != "" || u.Fragment != "" || u.ForceQuery {
		return nil, errors.New("the server URL must not contain a query or fragment")
	}
	if u.Scheme == "http" && !isLoopback(u.Hostname()) {
		return nil, fmt.Errorf("refusing plain http to %s: use https, or a loopback address for local stacks", u.Hostname())
	}
	dropDefaultPort(u)
	u.Path = strings.TrimRight(cleanPath(u.Path), "/")
	u.RawPath = ""
	return u, nil
}

func dropDefaultPort(u *url.URL) {
	if (u.Scheme != "https" || u.Port() != "443") && (u.Scheme != "http" || u.Port() != "80") {
		return
	}
	host := u.Hostname()
	if strings.Contains(host, ":") {
		host = "[" + host + "]"
	}
	u.Host = host
}

func cleanPath(p string) string {
	if p == "" {
		return p
	}
	return path.Clean(p)
}

func isLoopback(host string) bool {
	switch strings.ToLower(host) {
	case "localhost", "127.0.0.1", "::1":
		return true
	}
	return false
}

func validToken(token string) bool {
	if token == "" {
		return false
	}
	for _, r := range token {
		if r <= ' ' || r > '~' {
			return false
		}
	}
	return true
}
