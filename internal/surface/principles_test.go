package surface

import "testing"

var principles = []struct {
	principle string
	heldBy    pinnedTest
}{
	{"A workspace never reads another workspace's rows", pinnedTest{In: "internal/db", Name: "TestEveryTableKeepsAWorkspaceToItsOwnRows"}},
	{"Only the database package opens a connection", pinnedTest{In: "internal/db", Name: "TestOnlyTheDatabasePackageReachesAConnection"}},
	{"Every route has a listed role floor and a class and keeps both", pinnedTest{In: "internal/app", Name: "TestEveryRouteKeepsItsListedFloorAndClass"}},
	{"Every trust boundary names the tests that hold it", pinnedTest{In: "internal/surface", Name: "TestEveryBoundaryNamesARealTest"}},
	{"A route that runs a saved Spec refuses query text", pinnedTest{In: "internal/queryproxy/proxyhttp", Name: "TestTheProxyRefusesQueryTextOnEverySavedSpecRoute"}},
	{"What the API can do, MCP and the CLI can do, or a written reason says why not", pinnedTest{In: "internal/surface", Name: "TestEveryOperationReachesMCPAndTheCLI"}},
	{"No agent in a run starts, steers or ends a run", pinnedTest{In: "internal/agent/tools", Name: "TestToolsLeftOutOfRuns"}},
	{"Packages import only along the listed boundaries", pinnedTest{In: "internal/surface", Name: "TestPackagesKeepTheirImportBoundaries"}},
	{"Every direct dependency has a written reason", pinnedTest{In: "internal/surface", Name: "TestEveryDependencyHasAReason"}},
}

func TestEveryPrincipleNamesARealCheck(t *testing.T) {
	t.Parallel()
	for _, p := range principles {
		if !p.heldBy.exists(t) {
			t.Errorf("%s: no test %q in %s; name the test that holds this principle now", p.principle, p.heldBy.Name, p.heldBy.In)
		}
	}
}
