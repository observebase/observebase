package transcript

import (
	"strings"
	"testing"

	"github.com/observebase/observebase/internal/objects"
)

func TestADefinitionStatesWhatEachKindOfAgentReads(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name string
		in   DefinitionInput
		want Definition
	}{
		{
			"a custom agent reads its own folders and datasources",
			DefinitionInput{Kind: KindCustomAgent, Name: "Latency watcher", Instructions: "Find the first service that moved.", Folders: []FolderName{{Name: "Payments"}, {Name: "Platform"}}, Datasources: []string{"prom"}},
			Definition{Kind: KindCustomAgent, Name: "Latency watcher", Instructions: "Find the first service that moved.", Scope: "Reads the folders Payments and Platform and the datasource prom."},
		},
		{
			"the observer carries the requester's scope and no instructions",
			DefinitionInput{Kind: KindObserver, Name: "Observer", Reads: "Dana Rao", Folders: []FolderName{{Name: "Payments"}, {Name: "Platform"}, {Name: "Search"}}},
			Definition{Kind: KindObserver, Name: "Observer", Scope: "Dana Rao can read the folders Payments, Platform and Search."},
		},
		{
			"a connected agent has its name and the scope of the user behind it",
			DefinitionInput{Kind: KindConnectedAgent, Name: "Claude", Reads: "Dana Rao", Folders: []FolderName{{Name: "Payments"}}},
			Definition{Kind: KindConnectedAgent, Name: "Claude", Scope: "Dana Rao can read the folder Payments."},
		},
		{
			"an agent that reads nothing says so",
			DefinitionInput{Kind: KindServiceAccount, Name: "ci", Reads: "ci"},
			Definition{Kind: KindServiceAccount, Name: "ci", Scope: "ci can read nothing."},
		},
	}
	for _, c := range cases {
		got, left := BuildDefinition(c.in, objects.Reader{})
		if got != c.want || left != 0 {
			t.Errorf("%s: got %+v (left out %d), want %+v", c.name, got, left, c.want)
		}
	}
}

func TestADefinitionLeavesOutAnAdminsOnlyFolderTheTitleRuleHides(t *testing.T) {
	t.Parallel()
	in := DefinitionInput{Kind: KindObserver, Name: "Observer", Reads: "Dana Rao", Folders: []FolderName{{Name: "Payments"}, {Name: "Payroll", AdminsOnly: true}}}

	got, left := BuildDefinition(in, objects.Reader{InRun: true, ReadsAdmins: true})
	if strings.Contains(got.Scope, "Payroll") || left != 1 {
		t.Errorf("an admin reader in a run: scope %q, left out %d, want the admins-only folder left out", got.Scope, left)
	}
	got, left = BuildDefinition(in, objects.Reader{InRun: true})
	if !strings.Contains(got.Scope, "Payroll") || left != 0 {
		t.Errorf("a reader who cannot read admins-only folders never had it listed, so the sentence keeps what the caller passed: %q, left out %d", got.Scope, left)
	}
	got, left = BuildDefinition(in, objects.Reader{})
	if !strings.Contains(got.Scope, "Payroll") || left != 0 {
		t.Errorf("outside a run every title is listed: %q, left out %d", got.Scope, left)
	}
}
