package tools

import (
	"strings"
	"testing"
)

func TestTheLargestStudioDraftFitsTheClaimAndFinishLimits(t *testing.T) {
	t.Parallel()
	fact := strings.Repeat("x", maxFactBytes)
	var offer agentOffer
	for range maxFactsLines + 1 {
		offer.datasourceItems = append(offer.datasourceItems, offeredDatasource{uid: fact, kind: fact, name: fact})
		offer.folders = append(offer.folders, offeredFolder{id: "00000000-0000-0000-0000-000000000000", title: fact})
		offer.tools = append(offer.tools, AllowableTool{Name: fact, Description: fact})
	}
	previous := &AgentDraft{Instructions: strings.Repeat("y", MaxPreviousBytes-1024)}
	job := DraftJob{System: draftAgentSystem, Prompt: strings.Repeat("ü", maxAgentRequestRunes), Context: offer.text(previous), Tools: agentDraftTools()}
	if size := jsonSize(claimDraftAnswer{Draft: &job}); size <= maxContentBytes || size > resultLimit(nameClaimDraft) {
		t.Errorf("claim_draft of the largest draft is %d bytes, want over the default %d and within its limit %d", size, maxContentBytes, resultLimit(nameClaimDraft))
	}
	results := DraftReply{Results: []DraftResult{{CallID: "c1", Content: strings.Repeat("z", MaxPreviousBytes)}}}
	if size := jsonSize(results); size > resultLimit(nameFinishDraft) {
		t.Errorf("finish_draft with a full draft result is %d bytes, over its limit %d", size, resultLimit(nameFinishDraft))
	}
}
