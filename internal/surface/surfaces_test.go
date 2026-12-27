package surface

import (
	"cmp"
	"encoding/json"
	"maps"
	"os"
	"regexp"
	"slices"
	"strings"
	"testing"

	"github.com/spf13/cobra"

	"github.com/observebase/observebase/api"
	"github.com/observebase/observebase/internal/agent/prompts/skill"
	"github.com/observebase/observebase/internal/agent/tools"
	"github.com/observebase/observebase/internal/cli"
)

func mcpTools() map[string]bool {
	served := map[string]bool{}
	for _, t := range tools.New(tools.Deps{LedgerTool: true}).List() {
		served[t.Name] = !t.AgentOnly
	}
	return served
}

func command(root *cobra.Command, line string, takesArgs bool) string {
	words := strings.Fields(line)
	if len(words) == 0 || words[0] != "observebase" {
		return "does not start with observebase"
	}
	c, inArgs := root, false
	for _, w := range words[1:] {
		switch {
		case strings.HasPrefix(w, "-"):
			name, _, _ := strings.Cut(strings.TrimLeft(w, "-"), "=")
			if !takesArgs {
				return "names a flag"
			}
			if c.Flag(name) == nil {
				return c.CommandPath() + " has no flag " + w
			}
		case inArgs:
		case subcommand(c, w) != nil:
			c = subcommand(c, w)
		case c.HasSubCommands() && !strings.HasPrefix(w, "<"):
			return c.CommandPath() + " has no command " + w
		case !takesArgs:
			return "names an argument " + w
		default:
			inArgs = true
		}
	}
	return ""
}

func subcommand(c *cobra.Command, name string) *cobra.Command {
	for _, sub := range c.Commands() {
		if sub.Name() == name || slices.Contains(sub.Aliases, name) {
			return sub
		}
	}
	return nil
}

type operation struct {
	method, path, floor, class string
	mcp, cli                   []string
	refusesKeys                bool
	enterprise                 bool
}

func (o operation) name() string { return o.method + " " + o.path }

func (o operation) administers() bool {
	return o.enterprise || o.floor == "admin" || strings.HasPrefix(o.floor, "install_")
}

func (o operation) staysInTheBrowser() bool { return o.class == "browser" && o.refusesKeys }

var keyRefusal = regexp.MustCompile("([Kk]eys?|service account) gets? 403|service-account keys cannot|[Ss]ervice accounts cannot|`user_session_required`")

func operations(t *testing.T) []operation {
	t.Helper()
	doc, err := api.Load(t.Context())
	if err != nil {
		t.Fatal(err)
	}
	floors := roleFloors(t)
	var all []operation
	for path, item := range doc.Paths.Map() {
		for method, op := range item.Operations() {
			o := operation{method: method, path: path, refusesKeys: keyRefusal.MatchString(op.Description), enterprise: op.Extensions["x-edition"] == "enterprise"}
			o.floor, o.class = floors[o.name()][0], floors[o.name()][1]
			if o.floor == "" && !o.enterprise {
				t.Errorf("%s has no line in route-floors.tsv", o.name())
			}
			raw, _ := json.Marshal(op.Extensions["x-surfaces"])
			var surfaces map[string][]string
			if err := json.Unmarshal(raw, &surfaces); err != nil {
				t.Errorf("%s: x-surfaces %s is not a map of lists", o.name(), raw)
			}
			for key := range surfaces {
				if key != "mcp" && key != "cli" {
					t.Errorf("%s: x-surfaces has %q", o.name(), key)
				}
			}
			o.mcp, o.cli = surfaces["mcp"], surfaces["cli"]
			all = append(all, o)
		}
	}
	slices.SortFunc(all, func(a, b operation) int {
		return cmp.Or(cmp.Compare(a.path, b.path), cmp.Compare(a.method, b.method))
	})
	return all
}

func roleFloors(t *testing.T) map[string][2]string {
	t.Helper()
	body, err := os.ReadFile("../app/testdata/route-floors.tsv")
	if err != nil {
		t.Fatal(err)
	}
	floors := map[string][2]string{}
	for line := range strings.Lines(string(body)) {
		if fields := strings.Split(strings.TrimSpace(line), "\t"); len(fields) == 4 {
			floors[fields[0]+" "+strings.TrimPrefix(fields[1], "/api/v1")] = [2]string{fields[2], fields[3]}
		}
	}
	return floors
}

func TestEveryOperationReachesMCPAndTheCLI(t *testing.T) {
	t.Parallel()
	served, root := mcpTools(), cli.Commands()
	unused, limited := maps.Clone(exceptions), maps.Clone(partly)
	for _, op := range operations(t) {
		name := op.name()
		for _, tool := range op.mcp {
			if !served[tool] {
				t.Errorf("%s names %s, which /mcp does not serve", name, tool)
			}
		}
		for _, line := range op.cli {
			if problem := command(root, line, false); problem != "" {
				t.Errorf("%s names %q, which %s", name, line, problem)
			}
		}
		ex, excepted := exceptions[name]
		delete(unused, name)
		for _, s := range []struct {
			surface string
			reached []string
			reason  *rule
		}{{"mcp", op.mcp, ex.mcp}, {"cli", op.cli, ex.cli}} {
			switch {
			case len(s.reached) == 0 && s.reason == nil:
				t.Errorf("%s lists no %s surface and has no exception", name, s.surface)
			case len(s.reached) > 0 && s.reason != nil:
				t.Errorf("%s lists its %s surface, so its exception is stale", name, s.surface)
			}
		}
		if excepted && ex.mcp == nil && ex.cli == nil {
			t.Errorf("%s has an empty exception", name)
		}
		if ex.mcp == notBuilt && (op.method == "DELETE" || op.administers()) {
			t.Errorf("%s deletes or administers, which stays with people, so its missing tool is human-only and never planned", name)
		}
		if ex.cli == notBuilt && op.staysInTheBrowser() {
			t.Errorf("%s refuses keys and CLI sign-ins, so its missing command is human-only and never planned", name)
		}
		if ex.cli == browserOnlyRoutes && !op.staysInTheBrowser() {
			t.Errorf("%s takes a key or a CLI sign-in, so the CLI can reach it and its reason is stale", name)
		}
		if partly[name] != nil && len(op.mcp) == 0 {
			t.Errorf("%s has no tool, so it cannot be partly human-only", name)
		}
		delete(limited, name)
	}
	for name := range unused {
		t.Errorf("exception for %s, which is not an operation", name)
	}
	for name := range limited {
		t.Errorf("partly names %s, which is not an operation", name)
	}
	used := map[*rule]bool{}
	for _, ex := range exceptions {
		used[ex.mcp], used[ex.cli] = true, true
	}
	for _, r := range humanOnly {
		if !used[r] {
			t.Errorf("no operation needs the reason %q", r.title)
		}
		if r.title == "" || r.why == "" {
			t.Errorf("the reason %q has no title or does not say why", r.title+r.why)
		}
		delete(used, r)
	}
	delete(used, nil)
	delete(used, notBuilt)
	for r := range used {
		t.Errorf("the reason %q is not in humanOnly, so the reference page leaves it out", r.title)
	}
}

func TestEveryToolAndCommandReachesAnOperation(t *testing.T) {
	t.Parallel()
	tools, commands := map[string]bool{}, map[string]bool{}
	root := cli.Commands()
	for _, op := range operations(t) {
		for _, tool := range op.mcp {
			tools[tool] = true
		}
		for _, line := range op.cli {
			commands[canonical(root, line)] = true
		}
	}
	served := map[string]bool{}
	for tool, onMCP := range mcpTools() {
		if onMCP {
			served[tool] = true
		}
	}
	for _, c := range []struct {
		kind    string
		exists  map[string]bool
		named   map[string]bool
		reasons map[string]string
	}{{"tool", served, tools, toolsWithoutAnOperation}, {"command", leafCommands(root), commands, commandsWithoutAnOperation}} {
		for name := range c.exists {
			switch {
			case !c.named[name] && c.reasons[name] == "":
				t.Errorf("no operation lists the %s %s in x-surfaces, and it has no reason", c.kind, name)
			case c.named[name] && c.reasons[name] != "":
				t.Errorf("an operation lists the %s %s, so its reason is stale", c.kind, name)
			}
		}
		for name := range c.reasons {
			if !c.exists[name] {
				t.Errorf("a reason names the %s %s, which does not exist", c.kind, name)
			}
		}
	}
}

func canonical(root *cobra.Command, line string) string {
	c := root
	for _, w := range strings.Fields(line)[1:] {
		if sub := subcommand(c, w); sub != nil {
			c = sub
		}
	}
	return c.CommandPath()
}

func leafCommands(root *cobra.Command) map[string]bool {
	leaves := map[string]bool{}
	var walk func(*cobra.Command)
	walk = func(c *cobra.Command) {
		if !c.HasSubCommands() && !c.Hidden && c.Name() != "help" {
			leaves[c.CommandPath()] = true
		}
		for _, sub := range c.Commands() {
			walk(sub)
		}
	}
	walk(root)
	return leaves
}

var notTools = map[string]string{"ask_on": "a field of an answer", "run_refusal": "a field of open_thread's result", "check_existing_first": "the code of a create that find_existing must come before"}

func TestTheObservebaseGuideNamesOnlyToolsAndCommandsThatExist(t *testing.T) {
	t.Parallel()
	guide, served := skill.Body(), mcpTools()
	verbs := map[string]bool{}
	for name := range served {
		verb, _, _ := strings.Cut(name, "_")
		verbs[verb] = true
	}
	named := 0
	for _, word := range regexp.MustCompile(`\b[a-z]+(?:_[a-z]+)+\b`).FindAllString(guide+skill.Investigate(""), -1) {
		verb, _, _ := strings.Cut(word, "_")
		switch {
		case served[word]:
			named++
		case notTools[word] != "":
		case verbs[verb]:
			t.Errorf("the guide names %s, which /mcp does not serve", word)
		}
	}
	for word := range notTools {
		if _, tool := served[word]; tool || !strings.Contains(guide, word) {
			t.Errorf("notTools holds %s, which is a tool or not in the guide", word)
		}
	}
	root, commands := cli.Commands(), 0
	for _, m := range regexp.MustCompile("`(observebase(?: [^`]*)?)`").FindAllStringSubmatch(guide, -1) {
		commands++
		if problem := command(root, m[1], true); problem != "" {
			t.Errorf("the guide names %q, which %s", m[1], problem)
		}
	}
	if named < 80 || commands < 30 {
		t.Errorf("the guide names %d tools and %d commands; the patterns no longer find them", named, commands)
	}
}

func TestCommandResolutionRefusesWhatTheCLIDoesNotHave(t *testing.T) {
	t.Parallel()
	root := cli.Commands()
	for _, tc := range []struct {
		line      string
		takesArgs bool
		want      string
	}{
		{"observebase dashboards apply --dir <directory>", true, ""},
		{"observebase o list", false, ""},
		{"observebase observations list", false, ""},
		{"observebase <ask>", true, ""},
		{"observebase investigate <question>", true, ""},
		{"observebase threads open --to agent", true, ""},
		{"observebase threads list", false, ""},
		{"observebase comments list", false, "observebase has no command comments"},
		{"observebase threads add", false, "observebase threads has no command add"},
		{"observebase dashboards rename", false, "observebase dashboards has no command rename"},
		{"observebase dashboards apply --nope", true, "observebase dashboards apply has no flag --nope"},
		{"observebase dashboards apply --dir x", false, "names a flag"},
		{"observebase search words", false, "names an argument words"},
		{"obsrve dashboards", false, "does not start with observebase"},
	} {
		if got := command(root, tc.line, tc.takesArgs); got != tc.want {
			t.Errorf("command(%q) = %q, want %q", tc.line, got, tc.want)
		}
	}
}
