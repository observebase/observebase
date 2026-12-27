package conversations

import (
	"github.com/observebase/observebase/internal/annotations"
	"github.com/observebase/observebase/internal/dashboards"
	"github.com/observebase/observebase/internal/db"
	"github.com/observebase/observebase/internal/folders"
	"github.com/observebase/observebase/internal/observations"
	"github.com/observebase/observebase/internal/proposals"
)

type Service struct {
	db           *db.DB
	access       *folders.Access
	dashboards   *dashboards.Service
	annotations  *annotations.Service
	observations *observations.Service
	proposals    *proposals.Service
	panelSets    *panelCache
	answers      *answerReads
	chats        ChatGate
	a2a          A2AAgents
	customAgents CustomAgents
	choices      AgentChoices
	agentChats   AgentChatReader
}

func NewService(database *db.DB, access *folders.Access, dashboards *dashboards.Service, annotations *annotations.Service, observations *observations.Service, proposals *proposals.Service) *Service {
	return &Service{db: database, access: access, dashboards: dashboards, annotations: annotations, observations: observations, proposals: proposals, panelSets: newPanelCache()}
}
