package harness

import (
	"bytes"
	"context"
	"errors"
	"io/fs"
	"log/slog"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/observebase/observebase/internal/egress"
)

type logSink struct {
	mu    sync.Mutex
	buf   bytes.Buffer
	ready chan struct{}
	once  sync.Once
}

func (l *logSink) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.ready != nil && bytes.Contains(p, []byte("child ready")) {
		l.once.Do(func() { close(l.ready) })
	}
	return l.buf.Write(p)
}

func (l *logSink) String() string {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.buf.String()
}

func fakeHarness(t *testing.T, script string, cfg SupervisorConfig, args ...string) *Supervisor {
	t.Helper()
	path := filepath.Join(t.TempDir(), "observebase-harness.sh")
	if err := os.WriteFile(path, []byte(script+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	cfg.Path = "/bin/sh"
	s := NewSupervisor(cfg)
	s.args = append([]string{path}, args...)
	return s
}

func TestSupervisorNeverLogsTheToken(t *testing.T) {
	t.Parallel()
	tokenDir := t.TempDir()
	tokenFile := filepath.Join(tokenDir, "token")
	logs := &logSink{ready: make(chan struct{})}
	exits := 0
	s := fakeHarness(t, `printf '%s' "$HARNESS_TOKEN" > "$1"
echo '{"level":"warn","msg":"model slow","slots":'"$HARNESS_SLOTS"'}'
echo "server $HARNESS_SERVER_URL" >&2
echo '{"level":"info","msg":"child ready"}'
exec sleep 30`, SupervisorConfig{
		ServerURL: "http://127.0.0.1:8080",
		Slots:     2,
		LogLevel:  slog.LevelDebug,
		Logger:    slog.New(slog.NewTextHandler(logs, &slog.HandlerOptions{Level: slog.LevelDebug})),
		OnExit:    func(context.Context) { exits++ },
	}, tokenFile)
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { s.Run(ctx); close(done) }()
	select {
	case <-logs.ready:
	case <-time.After(10 * time.Second):
		t.Fatalf("the child never got ready: %s", logs)
	}
	raw, err := fs.ReadFile(os.DirFS(tokenDir), "token")
	if err != nil {
		t.Fatal(err)
	}
	token := string(raw)
	if !strings.HasPrefix(token, TokenPrefix) || !s.Authenticate(token) || s.Authenticate(token+"x") || s.Authenticate("") {
		t.Fatalf("token %q is not the one Authenticate accepts", token)
	}
	if s.State() != StateRunning {
		t.Errorf("state = %q", s.State())
	}
	cancel()
	<-done
	if s.Authenticate(token) || s.State() != StateStopping || exits != 1 {
		t.Errorf("after stop: authenticate %v, state %q, exits %d", s.Authenticate(token), s.State(), exits)
	}
	out := logs.String()
	if strings.Contains(out, token) || strings.Contains(out, token[len(TokenPrefix):]) {
		t.Fatalf("the logs hold the token:\n%s", out)
	}
	for _, want := range []string{
		`msg="harness starting" agent_state=starting`,
		`msg="harness running" agent_state=running`,
		`level=WARN msg="model slow" slots=2 component=harness`,
		`msg="harness output" line="server http://127.0.0.1:8080" component=harness`,
		`msg="harness supervisor stopping" agent_state=stopping`,
		`msg="harness exited" exit_code=-1`,
	} {
		if !strings.Contains(out, want) {
			t.Errorf("logs lack %q:\n%s", want, out)
		}
	}
}

func TestAChildThatIgnoresSIGTERMIsKilledAfterTheGrace(t *testing.T) {
	t.Parallel()
	logs := &logSink{ready: make(chan struct{})}
	s := fakeHarness(t, `trap '' TERM
echo '{"level":"info","msg":"child ready"}'
exec sleep 30`, SupervisorConfig{Logger: slog.New(slog.NewTextHandler(logs, nil))})
	s.grace = 10 * time.Millisecond
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan struct{})
	go func() { s.Run(ctx); close(done) }()
	<-logs.ready
	cancel()
	select {
	case <-done:
	case <-time.After(10 * time.Second):
		t.Fatal("the child was not killed")
	}
	if !strings.Contains(logs.String(), `msg="harness exited" exit_code=-1`) {
		t.Errorf("logs = %s", logs)
	}
}

func TestAnExitedChildIsRestartedWithAGrowingBackoffThatResetsAfterAStableRun(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name   string
		script string
		step   time.Duration
		want   []time.Duration
		log    string
	}{
		{"crashing", "exit 3", time.Second, []time.Duration{1, 2, 4, 8, 16, 30, 30}, `msg="harness exited" error_code=harness_exited exit_code=3 ran_for=1s error_type=*exec.ExitError`},
		{"stable", "exit 0", stableRun, []time.Duration{1, 1, 1}, `msg="harness exited" error_code=harness_exited exit_code=0 ran_for=1m0s error_type=*errors.errorString`},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			t.Parallel()
			logs := &logSink{}
			exits := 0
			s := fakeHarness(t, c.script, SupervisorConfig{Logger: slog.New(slog.NewTextHandler(logs, nil)), OnExit: func(ctx context.Context) {
				if _, ok := ctx.Deadline(); !ok {
					t.Error("OnExit has no deadline")
				}
				exits++
			}})
			clock := time.Unix(0, 0)
			s.now = func() time.Time { clock = clock.Add(c.step); return clock }
			ctx, cancel := context.WithCancel(context.Background())
			var delays []time.Duration
			s.sleep = func(_ context.Context, d time.Duration) {
				delays = append(delays, d/time.Second)
				if s.State() != StateBackoff {
					t.Errorf("sleeping in state %q", s.State())
				}
				if len(delays) == len(c.want) {
					cancel()
				}
			}
			s.Run(ctx)
			if !reflect.DeepEqual(delays, c.want) || exits != len(c.want) {
				t.Errorf("delays %v exits %d, want %v", delays, exits, c.want)
			}
			if !strings.Contains(logs.String(), c.log) || !strings.Contains(logs.String(), `msg="harness waiting to restart" agent_state=backoff`) {
				t.Errorf("logs = %s", logs)
			}
		})
	}
}

func TestAMissingBinaryIsLoggedAndRetried(t *testing.T) {
	t.Parallel()
	logs := &logSink{}
	s := NewSupervisor(SupervisorConfig{Path: filepath.Join(t.TempDir(), "missing"), Logger: slog.New(slog.NewTextHandler(logs, nil))})
	ctx, cancel := context.WithCancel(context.Background())
	s.sleep = func(context.Context, time.Duration) { cancel() }
	s.Run(ctx)
	if !strings.Contains(logs.String(), `level=ERROR msg="harness could not be started" error_code=harness_start_failed`) || s.Authenticate("") {
		t.Errorf("logs = %s", logs)
	}
	if strings.Contains(logs.String(), "harness running") {
		t.Errorf("a failed start was reported running")
	}
}

type cancelOnLine struct {
	line   []byte
	cancel context.CancelFunc
}

func (c cancelOnLine) Write(p []byte) (int, error) {
	if bytes.Contains(p, c.line) {
		c.cancel()
	}
	return len(p), nil
}

func TestASupervisorStoppedDuringItsBackoffStopsWithoutWaitingItOut(t *testing.T) {
	t.Parallel()
	ctx, cancel := context.WithCancel(context.Background())
	logs := cancelOnLine{line: []byte("harness waiting to restart"), cancel: cancel}
	s := NewSupervisor(SupervisorConfig{Path: filepath.Join(t.TempDir(), "missing"), Logger: slog.New(slog.NewTextHandler(logs, nil))})
	s.Run(ctx)
	if s.State() != StateStopping {
		t.Errorf("state %q", s.State())
	}
}

func TestFindBinaryLooksOnThePath(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("PATH", dir)
	if _, err := FindBinary(); !errors.Is(err, errBinaryNotFound) {
		t.Fatalf("err = %v", err)
	}
	path := filepath.Join(dir, binaryName)
	if err := os.WriteFile(path, []byte("#!/bin/sh\n"), 0o700); err != nil { //nolint:gosec // FindBinary finds only executables
		t.Fatal(err)
	}
	if got, err := FindBinary(); err != nil || got != path {
		t.Errorf("FindBinary = %q, %v", got, err)
	}
}

func TestTheChildEnvironmentHoldsOnlyHarnessSettingsAndThreeInheritedNames(t *testing.T) {
	t.Setenv("PATH", "/bin")
	t.Setenv("HOME", "/home/h")
	t.Setenv("OBSERVEBASE_LLM_API_KEY", "secret")
	t.Setenv("DATABASE_URL", "postgres://x")
	if err := os.Unsetenv("TZ"); err != nil {
		t.Fatal(err)
	}
	cfg := SupervisorConfig{ServerURL: "http://s", Slots: 3, LogLevel: slog.LevelWarn}
	got := childEnv(cfg, "obb_t")
	want := []string{"HARNESS_SERVER_URL=http://s", "HARNESS_TOKEN=obb_t", "HARNESS_SLOTS=3", "HARNESS_LOG_LEVEL=warn", "PATH=/bin", "HOME=/home/h"}
	if !reflect.DeepEqual(got, want) {
		t.Errorf("childEnv = %q, want %q", got, want)
	}
	proxy, err := egress.ParseProxy("http://u:p@proxy.corp:3128", "private,*.example.com")
	if err != nil {
		t.Fatal(err)
	}
	cfg.Proxy = proxy
	want = slices.Insert(want, 4, "HARNESS_OUTBOUND_PROXY=http://u:p@proxy.corp:3128", "HARNESS_OUTBOUND_PROXY_BYPASS=private,*.example.com")
	if got := childEnv(cfg, "obb_t"); !reflect.DeepEqual(got, want) {
		t.Errorf("with a proxy childEnv = %q, want %q", got, want)
	}
	for level, name := range map[slog.Level]string{-8: "debug", -4: "debug", 0: "info", 2: "info", 4: "warn", 6: "warn", 8: "error", 12: "error"} {
		if got := levelName(level); got != name {
			t.Errorf("levelName(%d) = %q, want %q", level, got, name)
		}
	}
}

func TestAnUndeclaredMoveIsIgnored(t *testing.T) {
	t.Parallel()
	logs := &logSink{}
	s := NewSupervisor(SupervisorConfig{Logger: slog.New(slog.NewTextHandler(logs, nil))})
	s.move(ActionRun, StateRunning)
	if s.State() != "" || logs.String() != "" {
		t.Errorf("state %q logs %q", s.State(), logs)
	}
	if err := SupervisorMachine.Check(); err != nil {
		t.Errorf("machine: %v", err)
	}
}
