package surface

import (
	"encoding/json"
	"errors"
	"io/fs"
	"maps"
	"os"
	"path"
	"regexp"
	"slices"
	"strings"
	"testing"
)

var (
	urlHost      = regexp.MustCompile(`https?://([A-Za-z0-9.{}-]+)`)
	reservedHost = regexp.MustCompile(`(^|\.)(example\.com|example|test|invalid|internal)$|^[0-9.]+$|^[^.]*$`)
	opensGo      = regexp.MustCompile(`http\.(Client|Transport)\{|http\.(DefaultClient|DefaultTransport)\b|http\.(Get|Head|Post|PostForm)\(|net\.(Dialer\{|Dial)|tls\.Dial`)
	opensHarness = regexp.MustCompile(`(^|[^.\w])fetch\(|new WebSocket\(|Bun\.connect\(`)
)

type outbound struct {
	Hosts                    []string `json:"hosts"`
	FilesThatOpenConnections []string `json:"files_that_open_connections"`
}

func listedOutbound(t *testing.T) outbound {
	t.Helper()
	body, err := os.ReadFile("../../reference/outbound.json")
	if err != nil {
		t.Fatal(err)
	}
	var listed outbound
	if err := json.Unmarshal(body, &listed); err != nil {
		t.Fatal(err)
	}
	if len(listed.Hosts) == 0 || len(listed.FilesThatOpenConnections) == 0 {
		t.Fatal("reference/outbound.json lists no host or no file")
	}
	return listed
}

func shippedSource(t *testing.T, visit func(name, body string)) {
	t.Helper()
	repo := os.DirFS("../..")
	for _, root := range []string{"cmd", "ee", "harness/src", "internal", "pkg", "web/index.html", "web/src"} {
		err := fs.WalkDir(repo, root, func(name string, entry fs.DirEntry, err error) error {
			if name == "ee" && errors.Is(err, fs.ErrNotExist) {
				return nil
			}
			if err != nil {
				return err
			}
			if entry.IsDir() {
				if base := entry.Name(); slices.Contains([]string{"dist", "node_modules", "testdata", "webdist"}, base) || strings.HasSuffix(base, "test") {
					return fs.SkipDir
				}
				return nil
			}
			if !slices.Contains([]string{".go", ".ts", ".tsx", ".css", ".html", ".json", ".yaml"}, path.Ext(name)) || strings.HasSuffix(name, "_test.go") || strings.Contains(name, ".test.") {
				return nil
			}
			body, err := fs.ReadFile(repo, name)
			if err != nil {
				return err
			}
			visit(name, string(body))
			return nil
		})
		if err != nil {
			t.Fatal(err)
		}
	}
}

func TestTheCodeNamesOnlyTheListedInternetHosts(t *testing.T) {
	t.Parallel()
	hosts := listedOutbound(t).Hosts
	named := map[string]string{}
	shippedSource(t, func(name, body string) {
		for _, match := range urlHost.FindAllStringSubmatch(body, -1) {
			host := strings.Replace(strings.Trim(match[1], "."), "{s}", "*", 1)
			if !reservedHost.MatchString(host) {
				named[host] = name
			}
		}
	})
	for host, file := range named {
		if !slices.Contains(hosts, host) {
			t.Errorf("%s names %s; add the host to reference/outbound.json and to the docs page operate/security-review with what it's for", file, host)
		}
	}
	if _, err := os.Stat("../../ee"); errors.Is(err, fs.ErrNotExist) {
		return
	}
	for _, host := range hosts {
		if named[host] == "" {
			t.Errorf("no code names %s any more; remove it from reference/outbound.json and the docs page operate/security-review", host)
		}
	}
}

func TestOnlyTheListedFilesOpenConnections(t *testing.T) {
	t.Parallel()
	want := listedOutbound(t).FilesThatOpenConnections
	opens := map[string]bool{}
	shippedSource(t, func(name, body string) {
		if strings.HasSuffix(name, ".go") && opensGo.MatchString(body) || strings.HasPrefix(name, "harness/") && opensHarness.MatchString(body) {
			opens[name] = true
		}
	})
	if got := slices.Sorted(maps.Keys(opens)); !slices.Equal(got, want) {
		t.Errorf("connections are opened in %q, want %q; the docs page operate/security-review lists every connection, so check it covers a new one", got, want)
	}
}
