package cli

import (
	"bytes"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"testing"
	"unsafe"
)

func openTerminal(t *testing.T) (master, tty *os.File) {
	t.Helper()
	master, err := os.OpenFile("/dev/ptmx", os.O_RDWR|syscall.O_NOCTTY, 0)
	if err != nil {
		t.Fatal(err)
	}
	var unlock int32
	var number uint32
	for _, op := range []struct {
		request uintptr
		arg     unsafe.Pointer
	}{{syscall.TIOCSPTLCK, unsafe.Pointer(&unlock)}, {syscall.TIOCGPTN, unsafe.Pointer(&number)}} { //nolint:gosec // an ioctl takes a pointer to its argument
		if _, _, errno := syscall.Syscall(syscall.SYS_IOCTL, master.Fd(), op.request, uintptr(op.arg)); errno != 0 {
			t.Fatal(errno)
		}
	}
	tty, err = os.OpenFile("/dev/pts/"+strconv.FormatUint(uint64(number), 10), os.O_RDWR|syscall.O_NOCTTY, 0)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = master.Close() })
	return master, tty
}

func terminalOutput(t *testing.T, columns uint16) (*os.File, func() string) {
	t.Helper()
	master, tty := openTerminal(t)
	size := struct{ rows, columns, x, y uint16 }{24, columns, 0, 0}
	if _, _, errno := syscall.Syscall(syscall.SYS_IOCTL, tty.Fd(), syscall.TIOCSWINSZ, uintptr(unsafe.Pointer(&size))); errno != 0 { //nolint:gosec // an ioctl takes a pointer to its argument
		t.Fatal(errno)
	}
	var screen bytes.Buffer
	var wg sync.WaitGroup
	wg.Go(func() {
		if _, err := io.Copy(&screen, master); err != nil && !errors.Is(err, syscall.EIO) {
			t.Errorf("read the terminal: %v", err)
		}
	})
	return tty, func() string {
		_ = tty.Close()
		wg.Wait()
		return strings.ReplaceAll(screen.String(), "\r\n", "\n")
	}
}

func TestLoginReadsAKeyTypedAtATerminal(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("XDG_CONFIG_HOME", dir)
	f := newFake(t, dir, []call{{req: "GET me", reply: `{"name":"Bot"}`}, {req: "GET instance", reply: `{"workspace_mode":"single"}`}})
	master, tty := openTerminal(t)
	if _, err := master.WriteString(testKey + "\n"); err != nil {
		t.Fatal(err)
	}
	var out, errOut bytes.Buffer
	code := Main([]string{"login", "--server", f.srv.URL}, IO{In: tty, Out: &out, Err: &errOut}, "test")
	if code != 0 || out.String() != "Signed in to "+f.srv.URL+" as Bot\n" || errOut.String() != "Create a key at "+f.srv.URL+"/"+keysPagePath+"\nService account key: \n" {
		t.Errorf("login = %d\n%s%s", code, out.String(), errOut.String())
	}
}

func TestLoginReportsATerminalThatHangsUp(t *testing.T) {
	t.Parallel()
	master, tty := openTerminal(t)
	errOut := &promptWatch{onPrompt: func() { _ = master.Close() }}
	var out bytes.Buffer
	code := Main([]string{"login", "--server", "http://127.0.0.1:1"}, IO{In: tty, Out: &out, Err: errOut}, "test")
	if code != 1 || errOut.String() != "Create a key at http://127.0.0.1:1/"+keysPagePath+"\nService account key: \nread the key: input/output error\n" {
		t.Errorf("login = %d\n%s%s", code, out.String(), errOut.String())
	}
}

type promptWatch struct {
	bytes.Buffer
	onPrompt func()
}

func (w *promptWatch) Write(p []byte) (int, error) {
	n, err := w.Buffer.Write(p)
	if strings.HasSuffix(w.String(), "Service account key: ") {
		w.onPrompt()
	}
	return n, err
}

func TestLoginStopsWaitingForAKeyOnInterrupt(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	_, tty := openTerminal(t)
	errOut := &promptWatch{onPrompt: func() { _ = syscall.Kill(syscall.Getpid(), syscall.SIGINT) }}
	var out bytes.Buffer
	code := Main([]string{"login", "--server", "http://127.0.0.1:1", "--json"}, IO{In: tty, Out: &out, Err: errOut}, "test")
	if code != 1 || out.Len() != 0 || errOut.String() != "Service account key: \n"+`{"error":"interrupted","code":"interrupted"}`+"\n" {
		t.Errorf("login = %d\n%s%s", code, out.String(), errOut.String())
	}
}

func TestLoginReportsAConfigDirectoryItCannotCreate(t *testing.T) {
	dir := t.TempDir()
	if err := os.Symlink(dir+"/missing", dir+"/observebase"); err != nil {
		t.Fatal(err)
	}
	t.Setenv("XDG_CONFIG_HOME", dir)
	f := newFake(t, dir, []call{{req: "GET me", reply: `{"name":"Bot"}`}, {req: "GET instance", reply: `{"workspace_mode":"single"}`}})
	var out, errOut bytes.Buffer
	code := Main([]string{"login", "--server", f.srv.URL, "--with-token"}, IO{In: strings.NewReader(testKey), Out: &out, Err: &errOut}, "test")
	if code != 1 || errOut.String() != "create "+dir+"/observebase: mkdir "+dir+"/observebase: file exists\n" {
		t.Errorf("login = %d\n%s%s", code, out.String(), errOut.String())
	}
}

func TestAnInterruptStopsTheWait(t *testing.T) {
	for _, c := range []cliCase{
		{
			name:  "for a run",
			args:  []string{"--json", "a b"},
			calls: []call{{req: "POST runs", body: `{"prompt":"a b"}`, status: 202, reply: request(`,"state":"queued"`)}, {req: "GET runs/" + id1, interrupt: true, loose: true}},
			code:  1,
			err:   `{"error":"still running on the server: observebase status ` + id1 + `","code":"interrupted"}` + "\n",
		},
		{
			name:  "for a Grafana import",
			args:  []string{"grafana", "import", id1, "--all"},
			calls: []call{{req: "POST grafana/" + id1 + "/imports", body: `{"folders":"all"}`, status: 202, reply: grafanaSync("running")}, {req: "GET grafana/" + id1 + "/imports/" + id2, interrupt: true, loose: true}},
			code:  1,
			err:   "interrupted; the import continues on the server\n",
		},
		{
			name: "for a draft, which it cancels",
			args: []string{"--json", "agents", "draft", "watch checkout"},
			calls: []call{
				{req: "POST custom-agents/draft", body: `{"request":"watch checkout"}`, status: 202, reply: `{"id":"` + draftID + `","state":"queued"}`},
				{req: "GET drafts/" + draftID, interrupt: true, loose: true},
				{req: "DELETE drafts/" + draftID, status: 204},
			},
			code: 1,
			err:  `{"error":"interrupted","code":"interrupted"}` + "\n",
		},
		{
			name:  "for the activity stream",
			args:  []string{"activity", "--follow"},
			calls: []call{{req: "GET activity?limit=20", reply: `{"activity":[],"next_cursor":null}`}, {req: "GET activity/stream", interrupt: true, loose: true}},
		},
		{
			name: "for the services of every datasource",
			args: []string{"--json", "datasources", "services"},
			calls: []call{
				{req: "GET datasources?limit=250", reply: `{"datasources":[{"uid":"loki","type":"loki"}]}`},
				{req: "GET datasources/loki/services?signal=logs", interrupt: true, loose: true},
			},
			code: 1,
			err:  `{"error":"interrupted","code":"interrupted"}` + "\n",
		},
		{
			name: "for the next log lines",
			args: []string{"logs", "x", "--datasource", "loki", "--tail"},
			calls: []call{
				listDatasourcesCall,
				{req: "POST datasources/loki/query", body: `{"query":"x","kind":"range","from":"now-1h","to":"now","limit":100}`, reply: framesJSON(frameJSON("", `{}`, fld("Time", "time", `[1000]`), fld("body", "string", `["one"]`)))},
				{req: "GET datasources/loki/tail?from=1970-01-01T00%3A00%3A01Z&query=x", interrupt: true, loose: true},
			},
			out: "1970-01-01T00:00:01.000Z  one\n",
		},
	} {
		t.Run(c.name, func(t *testing.T) { runCLI(t, c) })
	}
}

type interruptingReader struct{ released chan struct{} }

func (r interruptingReader) Read([]byte) (int, error) {
	_ = syscall.Kill(syscall.Getpid(), syscall.SIGINT)
	<-r.released
	return 0, io.EOF
}

func TestAnInterruptStopsReadingStandardInput(t *testing.T) {
	t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	for _, args := range [][]string{
		{"login", "--server", "http://127.0.0.1:1", "--with-token", "--json"},
		{"--server", "http://127.0.0.1:1", "--token", testKey, "--json", "datasources", "add", "l", "--type", "loki", "--address", "https://loki.example.com", "--password-file", "-"},
	} {
		released := make(chan struct{})
		var out, errOut bytes.Buffer
		code := Main(args, IO{In: interruptingReader{released}, Out: &out, Err: &errOut}, "test")
		close(released)
		if code != 1 || out.Len() != 0 || errOut.String() != "\n"+`{"error":"interrupted","code":"interrupted"}`+"\n" {
			t.Errorf("%v = %d\n%s%s", args, code, out.String(), errOut.String())
		}
	}
}

type interruptAfter struct {
	bytes.Buffer
	line string
	sent bool
}

func (w *interruptAfter) Write(p []byte) (int, error) {
	n, err := w.Buffer.Write(p)
	if !w.sent && strings.Contains(w.String(), w.line) {
		w.sent = true
		_ = syscall.Kill(syscall.Getpid(), syscall.SIGINT)
	}
	return n, err
}

func TestAnInterruptStopsLogsTailBetweenStreams(t *testing.T) {
	f := newFake(t, t.TempDir(), []call{
		listDatasourcesCall,
		{req: "POST datasources/loki/query", body: `{"query":"x","kind":"range","from":"now-1h","to":"now","limit":100}`, reply: framesJSON(frameJSON("", `{}`, fld("Time", "time", `[1000]`), fld("body", "string", `["one"]`)))},
		{req: "GET datasources/loki/tail?from=1970-01-01T00%3A00%3A01Z&query=x", reply: "event: lines\ndata: " + framesJSON(frameJSON("", `{}`, fld("Time", "time", `[2000]`), fld("body", "string", `["two"]`))) + "\n\n"},
	})
	out := &interruptAfter{line: "two\n"}
	var errOut bytes.Buffer
	code := Main([]string{"--server", f.srv.URL, "--token", testKey, "logs", "x", "--datasource", "loki", "--tail"}, IO{In: strings.NewReader(""), Out: out, Err: &errOut}, "test")
	if code != 0 || out.String() != "1970-01-01T00:00:01.000Z  one\n1970-01-01T00:00:02.000Z  two\n" || errOut.Len() != 0 {
		t.Errorf("logs --tail = %d\n%s%s", code, out.String(), errOut.String())
	}
}

func TestAnInterruptStopsAnAuditExportAfterTheLinesItHasWritten(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/v1/audit/export" {
			http.NotFound(w, r)
			return
		}
		w.Header().Set("Content-Type", "application/x-ndjson")
		_, _ = io.WriteString(w, "{\"a\":1}\n")
		_ = http.NewResponseController(w).Flush()
		<-r.Context().Done()
	}))
	defer srv.Close()
	out := &interruptAfter{line: "{\"a\":1}\n"}
	var errOut bytes.Buffer
	code := Main([]string{"--server", srv.URL, "--token", testKey, "audit", "export"}, IO{In: strings.NewReader(""), Out: out, Err: &errOut}, "test")
	if code != 1 || out.String() != "{\"a\":1}\n" || errOut.String() != "interrupted\n" {
		t.Errorf("audit export = %d\n%s%s", code, out.String(), errOut.String())
	}
}
