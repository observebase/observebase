package events

const (
	Channel = "observebase_events"

	maxAuthorNameRunes = 256
)

const (
	TypeVersionCreated = "version.created"
	TypeCommentCreated = "comment.created"
	TypeCommentUpdated = "comment.updated"

	TypeDashboardDeleted = "dashboard.deleted"
	TypeDashboardMoved   = "dashboard.moved"

	TypeRevisionUpdated = "revision.updated"

	TypeProposalUpdated = "proposal.updated"

	TypeRoleChanged = "role.changed"

	TypeDraftFinished = "draft.finished"

	TypeChatMessage  = "chat.message"
	TypeThreadDigest = "thread.digest"

	TypeRunChanged = "run.changed"
	TypeRunText    = "run.text"
)

type Author struct {
	Kind string `json:"kind"`
	ID   string `json:"id"`
	Name string `json:"name"`
}

func NewAuthor(kind, id, name string) *Author {
	if r := []rune(name); len(r) > maxAuthorNameRunes {
		name = string(r[:maxAuthorNameRunes])
	}
	return &Author{Kind: kind, ID: id, Name: name}
}

type Event struct {
	Type          string  `json:"type"`
	DashboardID   string  `json:"dashboard_id,omitempty"`
	ChatID        string  `json:"chat_id,omitempty"`
	UserID        string  `json:"user_id,omitempty"`
	ThreadID      string  `json:"thread_id,omitempty"`
	MessageID     string  `json:"message_id,omitempty"`
	Version       int     `json:"version,omitempty"`
	ParentVersion *int    `json:"parent_version,omitempty"`
	RestoredFrom  *int    `json:"restored_from,omitempty"`
	Summary       string  `json:"summary,omitempty"`
	Author        *Author `json:"author,omitempty"`
	CreatedAt     string  `json:"created_at,omitempty"`
	CommentID     string  `json:"comment_id,omitempty"`
	RevisionID    string  `json:"revision_id,omitempty"`
	ProposalID    string  `json:"proposal_id,omitempty"`
	DraftID       string  `json:"draft_id,omitempty"`
	PanelID       string  `json:"panel_id,omitempty"`
	Status        string  `json:"status,omitempty"`
	ParentID      string  `json:"parent_id,omitempty"`
	BuildSaves    int     `json:"build_saves,omitempty"`

	RunID      string `json:"run_id,omitempty"`
	ClaimEpoch int    `json:"claim_epoch,omitempty"`
	Start      int64  `json:"start,omitempty"`
	End        int64  `json:"end,omitempty"`
	Text       string `json:"text,omitempty"`
}
