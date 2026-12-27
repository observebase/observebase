package tools

import (
	"encoding/json"
	"time"

	"github.com/observebase/observebase/internal/anchor"
	"github.com/observebase/observebase/internal/dashboards"
	"github.com/observebase/observebase/internal/datasource"
	"github.com/observebase/observebase/internal/revisions"
	"github.com/observebase/observebase/internal/transcript"
	"github.com/observebase/observebase/pkg/spec"
)

type RunBrief struct {
	Request     BriefRequest         `json:"request"`
	Current     *BriefRevision       `json:"current"`
	Build       *BriefBuild          `json:"build"`
	Datasources []BriefDatasource    `json:"datasources"`
	RunInput    *transcript.RunInput `json:"run_input"`
	Knowledge   []BriefKnowledge     `json:"knowledge"`
	Withheld    bool                 `json:"withheld"`
	Guide       BriefGuide           `json:"guide"`
	Draft       json.RawMessage      `json:"draft"`
}

type BriefRequest struct {
	Mode          Mode         `json:"mode"`
	Source        string       `json:"source"`
	Prompt        string       `json:"prompt"`
	PanelID       *string      `json:"panel_id"`
	From          *time.Time   `json:"from"`
	To            *time.Time   `json:"to"`
	TimeZone      *string      `json:"time_zone"`
	Zone          *BriefZone   `json:"zone"`
	AsOf          *time.Time   `json:"as_of"`
	ContinueNote  *string      `json:"continue_note"`
	ThreadContext *string      `json:"thread_context"`
	Continues     bool         `json:"continues"`
	ExtraCalls    int          `json:"extra_calls"`
	Attempt       int          `json:"attempt"`
	Investigation bool         `json:"investigation"`
	Observations  []string     `json:"observations,omitempty"`
	Pointer       BriefPointer `json:"pointer"`

	DatasourceUIDs []string `json:"datasource_uids"`
	Services       []string `json:"services"`

	Context  []revisions.ContextRef `json:"context"`
	BuildNew bool                   `json:"build_new"`

	KindChanges []string `json:"kind_changes"`

	StartsThreads bool `json:"starts_threads"`

	MayAsk    bool            `json:"may_ask"`
	Questions []BriefQuestion `json:"questions"`
}

type BriefQuestion struct {
	State         revisions.QuestionState    `json:"state"`
	Questions     []revisions.Question       `json:"questions"`
	Answers       []revisions.QuestionAnswer `json:"answers"`
	Reply         *string                    `json:"reply"`
	AnsweredBy    *string                    `json:"answered_by"`
	WaitedSeconds int                        `json:"waited_seconds"`
}

type BriefResume struct {
	Conversation []byte `json:"conversation"`
}

type BriefZone struct {
	Label         string `json:"label"`
	OffsetSeconds int    `json:"offset_seconds"`
}

type BriefPointer struct {
	Anchor        *anchor.Anchor `json:"anchor"`
	BlockID       *string        `json:"block_id"`
	ObservationID *string        `json:"observation_id"`
	ThreadAsk     bool           `json:"thread_ask"`
}

type BriefRevision struct {
	DashboardID string                `json:"dashboard_id"`
	Number      int                   `json:"number"`
	Spec        *spec.Dashboard       `json:"spec"`
	Unverified  dashboards.Unverified `json:"unverified"`
	Conversion  []Attention           `json:"conversion"`
}

type BriefBuild struct {
	BaseVersion int                   `json:"base_version"`
	Spec        *spec.Dashboard       `json:"spec"`
	Unverified  dashboards.Unverified `json:"unverified"`
	Progress    BuildProgress         `json:"progress"`
}

type BriefDatasource struct {
	datasource.Status
	Everyone bool `json:"everyone"`
}

type BriefKnowledge struct {
	ID       string   `json:"id"`
	Kind     string   `json:"kind"`
	Title    string   `json:"title"`
	Services []string `json:"services"`
}

type BriefGuide struct {
	Text   string          `json:"text"`
	Schema json.RawMessage `json:"schema"`
}
