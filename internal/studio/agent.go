package studio

import (
	"errors"
	"slices"
	"time"

	"github.com/jackc/pgx/v5/pgtype"

	"github.com/observebase/observebase/internal/auth"
	"github.com/observebase/observebase/internal/revisions"
)

const (
	ActivationManual = "manual"

	MaxNameRunes         = 120
	MaxInstructionRunes  = revisions.MaxPromptRunes
	MaxDatasources       = revisions.MaxScopeDatasources
	MaxFolders           = 20
	MaxTools             = 60
	MaxTell              = 20
	MaxCostCapUSD        = 10000.0
	DefaultCostCapUSD    = 1.0
	MaxMonthlyCapUSD     = 100000.0
	DefaultMonthlyCapUSD = 50.0
	maxIdentifierRunes   = 200

	ownerOrAdminMessage     = "only the owner of this custom agent or an Admin may do this"
	ownerBelowEditorMessage = "you own this custom agent but are not an Editor, so you can only view, pause or delete it; anything else needs the Editor role or an Admin"
	unpricedMessage         = "this model has no price, so the agent's budget cannot be enforced"

	CodeInvalid       = "invalid_custom_agent"
	CodeNameTaken     = "custom_agent_name_taken"
	CodeScopeNotRead  = "scope_not_readable"
	CodeToolNotAllow  = "tool_not_allowed"
	CodeStopped       = "custom_agent_stopped"
	CodeModelUnpriced = revisions.CodeModelUnpriced
	CodeBudgetSpent   = "custom_agent_budget_spent"
)

var (
	ErrNotFound       = errors.New("custom agent not found")
	ErrInvalidCursor  = errors.New("invalid cursor")
	ErrNothingChanged = errors.New("give at least one field to change")

	ErrVersionNotFound  = errors.New("custom agent version not found")
	ErrVersionIsCurrent = errors.New("the agent already has this version's definition")
)

type InvalidInputError struct {
	Code    string
	Message string
	Cause   error
}

func (e *InvalidInputError) Error() string { return e.Message }

func (e *InvalidInputError) Unwrap() error { return e.Cause }

type Owner struct {
	Kind auth.PrincipalKind
	ID   string
	Name string
}

type User struct {
	ID   string
	Name string
}

type Tell struct {
	Users []User
	Teams []User
}

type Agent struct {
	ID             string
	Name           string
	Owner          Owner
	Instructions   string
	DatasourceUIDs []string
	FolderIDs      []string
	Tools          []string
	Tell           Tell
	Model          *string
	Effort         *string
	Activation     string
	CostCapUSD     float64
	MonthlyCapUSD  float64
	SpentUSD       float64
	State          State
	StateReason    string
	StateChangedAt time.Time
	ObservationID  string
	ChatID         string
	Version        int
	CreatedAt      time.Time
	UpdatedAt      time.Time
	AllowedActions []Action
	MayAsk         *bool
	Runs           []Run
	Protocol       string
	A2A            *A2A
	DeletedAt      *time.Time
	Summary        bool
}

type Input struct {
	Name           string
	Instructions   string
	DatasourceUIDs []string
	FolderIDs      []pgtype.UUID
	Tools          []string
	TellUserIDs    []pgtype.UUID
	TellTeamIDs    []pgtype.UUID
	Model          *string
	Effort         *string
	CostCapUSD     *float64
	MonthlyCapUSD  *float64
	Triggers       []TriggerInput
	BuildNew       bool
	A2A            *A2AInput

	ObservationFolderID pgtype.UUID
}

type Patch struct {
	Name           *string
	Instructions   *string
	DatasourceUIDs *[]string
	FolderIDs      *[]pgtype.UUID
	Tools          *[]string
	TellUserIDs    *[]pgtype.UUID
	TellTeamIDs    *[]pgtype.UUID
	Model          *string
	Effort         *string
	CostCapUSD     *float64
	MonthlyCapUSD  *float64
	A2A            *A2APatch
}

type ListFilter struct {
	State State
}

type Listing struct {
	Agents     []Agent
	NextCursor string
	Total      int
}

func (f ListFilter) valid() bool {
	return f.State == "" || slices.Contains(Machine.States, f.State)
}

func (p Patch) empty() bool {
	return p.Name == nil && p.Instructions == nil && p.DatasourceUIDs == nil && p.FolderIDs == nil && p.Tools == nil &&
		p.TellUserIDs == nil && p.TellTeamIDs == nil && p.Model == nil && p.Effort == nil && p.CostCapUSD == nil && p.MonthlyCapUSD == nil && p.A2A == nil
}

type Run struct {
	ID          string
	State       revisions.State
	CreatedAt   time.Time
	FinishedAt  *time.Time
	FailureCode string
}

type Started struct {
	RunID    string
	State    revisions.State
	ChatID   string
	ThreadID string
}
