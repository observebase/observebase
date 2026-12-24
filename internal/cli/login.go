package cli

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"strings"

	"github.com/spf13/cobra"
	"golang.org/x/term"
)

const (
	maxKeyBytes  = 4096
	keysPagePath = "keys"
)

type principal struct {
	Name string `json:"name"`
}

func (a *app) loginCommand() *cobra.Command {
	cmd := &cobra.Command{
		Use:   "login",
		Short: "Save a service-account key and the server it belongs to, or sign in as a user",
		Long: "login checks a service-account key against the server and saves both to the CLI config file.\nCreate a key on the server's API keys page (<server>/" + keysPagePath + ").\n" +
			"With --browser it signs you in as yourself through your browser instead, with your role of the moment, and keeps the saved key.\nThat sign-in only reads; with --write it may also make changes, but never create keys, approve agents, or change credentials or security settings.\nA saved key stays first for every command that is not about you or the whole server.",
		Example: "  observebase login --server https://observebase.example.com\n  observebase login --browser\n  observebase login --browser --write",
		Args:    noArgs,
		RunE:    a.runLogin,
	}
	cmd.Flags().BoolVar(&a.withToken, "with-token", false, "read the key from standard input instead of prompting")
	cmd.Flags().BoolVar(&a.browserLogin, "browser", false, "sign in as a user in the browser instead of saving a key")
	cmd.Flags().BoolVar(&a.writingLogin, "write", false, "with --browser, let the sign-in make changes too")
	return cmd
}

func (a *app) runLogin(cmd *cobra.Command, _ []string) error {
	if cmd.Flags().Changed("token") {
		return usagef("observebase login does not take --token: pipe the key in with --with-token, or omit it to be prompted")
	}
	if a.browserLogin && a.withToken {
		return usagef("observebase login --browser reads no key: drop --with-token")
	}
	if a.writingLogin && !a.browserLogin {
		return usagef("--write belongs to observebase login --browser; a key's role decides what it may change")
	}
	path, err := configPath()
	if err != nil {
		return err
	}
	saved, err := loadFileConfig(path)
	if err != nil {
		return err
	}
	addr, err := settings{server: cmp.Or(a.server, os.Getenv(envServer), saved.Server), workspace: cmp.Or(a.workspace, os.Getenv(envWorkspace))}.address()
	if err != nil {
		return err
	}
	if a.browserLogin {
		return a.runBrowserLogin(cmd.Context(), path, saved, addr)
	}
	return a.runKeyLogin(cmd.Context(), path, saved, addr)
}

func (a *app) runKeyLogin(ctx context.Context, path string, saved fileConfig, addr address) error {
	a.hintKeysPage(addr.base())
	key, err := a.readKey(ctx)
	if err != nil {
		return err
	}
	c, err := a.clientFor(addr, key)
	if err != nil {
		return err
	}
	data, err := keyOwnerOf(ctx, c, addr)
	if err != nil {
		return err
	}
	who, err := decode[principal](data)
	if err != nil {
		return err
	}
	if addr.workspace == "" {
		if addr.workspace, err = keyWorkspace(ctx, c); err != nil {
			return err
		}
	}
	saved.Server, saved.Workspace, saved.Token = addr.root.String(), addr.workspace, key
	if !saved.User.savedFor(addr.root) {
		saved.User = nil
	}
	if err := saveFileConfig(path, saved); err != nil {
		return err
	}
	out := a.output()
	if a.json {
		out.body(data)
		return nil
	}
	out.confirm("Signed in to %s as %s", addr.base().String(), text(who.Name))
	return nil
}

func keyOwnerOf(ctx context.Context, c *client, addr address) ([]byte, error) {
	data, err := c.get(ctx, "me", nil)
	if errors.Is(err, errUnauthorized) {
		return nil, refusedKey(ctx, c, addr)
	}
	var api *apiError
	if errors.As(err, &api) && api.status == http.StatusNotFound && addr.workspace != "" {
		return nil, fmt.Errorf("the server serves no workspace %s; check the slug", addr.workspace)
	}
	return data, err
}

func refusedKey(ctx context.Context, c *client, addr address) error {
	if addr.workspace == "" {
		return errors.New("the server did not accept that key")
	}
	_, err := c.install().get(ctx, "me", nil)
	switch {
	case errors.Is(err, errUnauthorized):
		return errors.New("the server did not accept that key")
	case err != nil:
		return err
	}
	return fmt.Errorf("that key belongs to another workspace than %s; run observebase login without --workspace to sign in to the key's own workspace", addr.workspace)
}

func keyWorkspace(ctx context.Context, c *client) (string, error) {
	multi, workspaces, err := servedWorkspaces(ctx, c)
	if err != nil || !multi {
		return "", err
	}
	slug := onlyWorkspace(workspaces)
	if slug == "" {
		return "", errors.New("the server did not say which workspace the key belongs to")
	}
	return slug, nil
}

func servedWorkspaces(ctx context.Context, c *client) (multi bool, workspaces []memberWorkspace, err error) {
	data, err := c.install().get(ctx, "instance", nil)
	if err != nil {
		return false, nil, err
	}
	info, err := decode[instanceInfo](data)
	if err != nil || info.WorkspaceMode != "multi" {
		return false, nil, err
	}
	data, err = c.install().get(ctx, "me/workspaces", nil)
	if err != nil {
		return true, nil, err
	}
	mine, err := decode[memberWorkspaces](data)
	return true, mine.Workspaces, err
}

func (a *app) hintKeysPage(base *url.URL) {
	if _, interactive := a.interactiveInput(); !interactive || a.withToken || a.json {
		return
	}
	_, _ = fmt.Fprintf(a.std.Err, "Create a key at %s\n", keysPageURL(base))
}

func keysPageURL(base *url.URL) string {
	return base.JoinPath(keysPagePath).String()
}

func (a *app) interactiveInput() (*os.File, bool) {
	file, isFile := a.std.In.(*os.File)
	return file, isFile && term.IsTerminal(int(file.Fd()))
}

func (a *app) readKey(ctx context.Context) (string, error) {
	file, interactive := a.interactiveInput()
	if a.withToken {
		read := func() ([]byte, error) { return io.ReadAll(io.LimitReader(a.std.In, maxKeyBytes+1)) }
		data, err := readInterruptible(ctx, a.std.Err, file, interactive, read)
		if errors.Is(err, errInterrupted) {
			return "", err
		}
		if err != nil {
			return "", fmt.Errorf("read the key from standard input: %w", err)
		}
		return checkKey(string(data))
	}
	if !interactive {
		return "", usagef("standard input is not a terminal: pipe the key in and pass --with-token")
	}
	_, _ = fmt.Fprint(a.std.Err, "Service account key: ")
	data, err := readInterruptible(ctx, a.std.Err, file, true, func() ([]byte, error) { return term.ReadPassword(int(file.Fd())) })
	if err != nil {
		if errors.Is(err, errInterrupted) {
			return "", err
		}
		_, _ = fmt.Fprintln(a.std.Err)
		return "", fmt.Errorf("read the key: %w", err)
	}
	_, _ = fmt.Fprintln(a.std.Err)
	return checkKey(string(data))
}

var errInterrupted = errors.New("interrupted")

func readInterruptible(ctx context.Context, notice io.Writer, file *os.File, interactive bool, read func() ([]byte, error)) ([]byte, error) {
	var saved *term.State
	if interactive {
		saved, _ = term.GetState(int(file.Fd()))
	}
	type result struct {
		data []byte
		err  error
	}
	done := make(chan result, 1)
	go func() {
		data, err := read()
		done <- result{data, err}
	}()
	select {
	case r := <-done:
		return r.data, r.err
	case <-ctx.Done():
		if saved != nil {
			_ = term.Restore(int(file.Fd()), saved)
		}
		_, _ = fmt.Fprintln(notice)
		return nil, errInterrupted
	}
}

func checkKey(raw string) (string, error) {
	key := strings.TrimSpace(raw)
	switch {
	case key == "":
		return "", usagef("no key given")
	case len(key) > maxKeyBytes:
		return "", usagef("the key is too long")
	case !validToken(key):
		return "", usagef("the key contains characters a key never has")
	}
	return key, nil
}

func (a *app) logoutCommand() *cobra.Command {
	return &cobra.Command{
		Use:   "logout",
		Short: "Remove the saved key and user sign-in, and keep the saved server",
		Long:  "logout forgets the saved key and the user sign-in from observebase login --browser, and ends that sign-in on the server.\nThe key stays valid on the server until it is revoked.",
		Args:  noArgs,
		RunE:  a.runLogout,
	}
}

func (a *app) runLogout(cmd *cobra.Command, _ []string) error {
	path, err := configPath()
	if err != nil {
		return err
	}
	saved, err := loadFileConfig(path)
	if err != nil {
		return err
	}
	out := a.output()
	switch {
	case saved.Token == "" && saved.User == nil:
		out.confirm("No saved key")
	default:
		if saved.User != nil {
			a.endUserSignIn(cmd.Context(), out, saved.User)
		}
		hadKey := saved.Token != ""
		saved.Token, saved.Workspace, saved.User = "", "", nil
		if err := saveFileConfig(path, saved); err != nil {
			return err
		}
		if hadKey {
			out.confirm("Signed out; the key stays valid until it is revoked on the server")
		} else {
			out.confirm("Signed out")
		}
	}
	if os.Getenv(envToken) != "" {
		out.notice("%s is still set in the environment", envToken)
	}
	return nil
}
