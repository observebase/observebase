package contract

import (
	"go/ast"
	"go/parser"
	"go/token"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

var pinnedBy = map[string][]string{
	"R1":  {"TestAPrivateAskIsReadOnlyByItsRequesterAndReadOnlyForSuperusers", "TestTheFixtureAnswersAsRecorded"},
	"R2":  {"TestAnInvestigationFromAChatWithoutAnObservationStaysPrivateUntilSaved"},
	"R4":  {"TestAThreadMessageAsksWhoTheRecipientRuleSays", "internal/conversations/recipient_test.go:TestTheRecipientRuleMatchesTheSharedCases"},
	"R5":  {"TestAMentionRunRepliesOnceAndNeverResolvesItsThread", "internal/conversations/runreply_test.go:TestAMentionRunPostsOneServerWrittenReplyThatSaysHowItEnded"},
	"R6":  {"TestResendingWithTheSameClientIDStoresNothingNewAndStartsNothing"},
	"R7":  {"TestADeleteNeverDeadlocksWithThreadWrites"},
	"R8":  {"TestEachMainMessageOnAnObservationIsAThread"},
	"R9":  {"TestADashboardChatReusesTheUsersLatestChatThereAndRefusesAnotherSubject"},
	"R10": {"TestAChatHoldsOneQueuedFollowUpThatStartsWhenTheRunningTurnEnds"},
	"R11": {"TestRetryAndRerunKeepTheChatModelAndEffortOfTheRequestTheyRepeat", "internal/revisions/control_test.go:TestAnInvestigationConcludesContinuesAndResumesOnlyAfterTheRightFailure", "internal/revisions/fences_test.go:TestARunTakesOneSuccessorWhetherItWasRetriedOrContinued"},
	"R12": {"TestABuiltInRevisionEndsInADraftThatItsRequesterSaves"},
	"R13": {"TestTheClaimProtocolFencesRunsAndKeepsTheBuiltInAgentOffExternalRuns", "internal/agent/tools/claims_ext_test.go:TestAServiceAccountClaimsReportsAndFinishesItsRun"},
	"R14": {"TestACustomAgentRefusesAWakeItsBrakesForbidAndListsEveryWake", "internal/studio/triggers_test.go:TestAWakeFollowsTheBrakesInOrder", "internal/studio/triggers_test.go:TestARefusedWakeIsRecordedToldAndRateLimited", "internal/studio/triggers_test.go:TestAnEventCauseDropsSelfTriggersAndCarriesTheHop"},
	"R15": {"TestACustomAgentStopsWakingOnceItsMonthlyBudgetIsSpent", "internal/runsession/rules_test.go:TestTheCostLimitPricesTheModelOrFallsBackToTheReportedCost", "internal/revisions/lists_test.go:TestTheDailyRunLimitStopsTheRunPastItWithAPlainReason", "internal/studio/budget_test.go:TestSpentThisMonthCountsFinishedAndRunningRunsAndNeverAnUnpricedOneAsZero", "internal/llm/pricing/pricing_test.go:TestAModelWithoutACompletePriceIsNeverPricedAsZero"},
	"R16": {"TestTheInboxExplainsEachItemAndKeepsReadAndDoneState", "TestTheFixtureAnswersAsRecorded"},
	"R17": {"TestAuditActionsOfConversationsStillRecordAndFilter"},
	"R18": {"internal/db/isolation_test.go:TestEveryTableIsInAWorkspaceOrListed", "internal/public/workspace_test.go:TestAPublicLinkUnderAWorkspacePathIsFoundOnlyInThatWorkspace"},
	"R19": {"TestMessageTextFollowsTheSharedTextRules"},
	"R20": {"TestEvidencePinsAreReadOnlyByTheChatsOwnerAndSuperusers", "internal/pins/pins_test.go:TestAPinNamesOneTargetItWasAddedAs"},
	"R21": {"TestOpenPagesReceiveLiveUpdatesOfThreadsAndChats"},
	"R22": {"TestAPublicLinkOpensItsDashboardWithoutSignInUntilRevoked", "internal/public/rca_test.go:TestAnRCALinkServesTheStoredRevisionAndItsSnapshots"},
	"R23": {"TestTheRecordedMCPToolsAreExactlyThoseSomeCredentialLists"},
	"R24": {"TestTheFixtureAnswersAsRecorded"},
}

var removedRows = map[string]string{
	"R3": "sharing a private answer into a thread",
}

var needsTheBuiltInAgent = map[string]string{
	"R1":  "a private ask is a run of the built-in agent",
	"R2":  "the investigation is a run of the built-in agent",
	"R4":  "the steps wake the built-in agent; the shared cases also run without a server in internal/conversations",
	"R5":  "the mention run is the built-in agent's",
	"R6":  "a resend repeats an ask to the built-in agent",
	"R9":  "a dashboard chat opens with an ask to the built-in agent",
	"R10": "the queued follow-up is a turn of the built-in agent",
	"R11": "retry and re-run repeat runs of the built-in agent",
	"R12": "the revision is the built-in agent's",
	"R14": "custom agents are Agent Studio, which is part of the agent module",
	"R15": "the monthly budget is a custom agent's, which is part of the agent module",
	"R20": "the pins are on a chat that an ask to the built-in agent opens",
}

func TestEveryContractRowRunsInBothModesUnlessItNeedsTheBuiltInAgent(t *testing.T) {
	_, here, _, _ := runtime.Caller(0)
	bodies := map[string]*ast.BlockStmt{}
	files, _ := filepath.Glob(filepath.Join(filepath.Dir(here), "*_test.go"))
	for _, f := range files {
		parsed, err := parser.ParseFile(token.NewFileSet(), f, nil, parser.SkipObjectResolution)
		if err != nil {
			t.Fatal(err)
		}
		for _, decl := range parsed.Decls {
			if fn, ok := decl.(*ast.FuncDecl); ok && fn.Recv == nil {
				bodies[fn.Name.Name] = fn.Body
			}
		}
	}
	for i := 1; i <= 22; i++ {
		row := "R" + itoa(i)
		if _, ok := needsTheBuiltInAgent[row]; ok {
			continue
		}
		booted, bothModes := false, false
		for _, name := range pinnedBy[row] {
			if strings.Contains(name, ":") {
				continue
			}
			booted = true
			if body := bodies[name]; body != nil && callsInBothModes(body) {
				bothModes = true
			}
		}
		if booted && !bothModes {
			t.Errorf("%s: none of its tests here runs with the built-in agent off; run one inBothModes or say in needsTheBuiltInAgent why it cannot", row)
		}
	}
	for row := range needsTheBuiltInAgent {
		if _, ok := pinnedBy[row]; !ok {
			t.Errorf("needsTheBuiltInAgent names %s, which is not a contract row", row)
		}
	}
}

func callsInBothModes(body *ast.BlockStmt) bool {
	found := false
	ast.Inspect(body, func(n ast.Node) bool {
		if call, ok := n.(*ast.CallExpr); ok {
			if ident, ok := call.Fun.(*ast.Ident); ok && ident.Name == "inBothModes" {
				found = true
			}
		}
		return !found
	})
	return found
}

func TestEveryContractRowIsPinnedByATestThatExists(t *testing.T) {
	_, here, _, _ := runtime.Caller(0)
	dir := filepath.Dir(here)
	root := filepath.Join(dir, "..", "..", "..")
	defined := map[string]map[string]bool{}
	testsIn := func(path string) map[string]bool {
		if names, ok := defined[path]; ok {
			return names
		}
		names := map[string]bool{}
		files, _ := filepath.Glob(path)
		for _, f := range files {
			parsed, err := parser.ParseFile(token.NewFileSet(), f, nil, parser.SkipObjectResolution)
			if err != nil {
				t.Fatal(err)
			}
			for _, decl := range parsed.Decls {
				if fn, ok := decl.(*ast.FuncDecl); ok && fn.Recv == nil {
					names[fn.Name.Name] = true
				}
			}
		}
		defined[path] = names
		return names
	}
	for i := 1; i <= 24; i++ {
		row := "R" + itoa(i)
		if _, removed := removedRows[row]; removed {
			continue
		}
		tests := pinnedBy[row]
		if len(tests) == 0 {
			t.Errorf("%s names no test", row)
		}
		for _, name := range tests {
			path := filepath.Join(dir, "*_test.go")
			if file, fn, elsewhere := strings.Cut(name, ":"); elsewhere {
				path, name = filepath.Join(root, file), fn
			}
			if !testsIn(path)[name] {
				t.Errorf("%s names %s, which is not a test in %s", row, name, path)
			}
		}
	}
	if len(pinnedBy)+len(removedRows) != 24 {
		t.Errorf("the contract has 24 rows, the index names %d and %d are removed", len(pinnedBy), len(removedRows))
	}
}
