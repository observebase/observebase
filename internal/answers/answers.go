package answers

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/jackc/pgx/v5/pgtype"

	"github.com/observebase/observebase/internal/actor"
	"github.com/observebase/observebase/internal/auth"
	"github.com/observebase/observebase/internal/db/dbsqlc"
	"github.com/observebase/observebase/internal/folders"
	"github.com/observebase/observebase/internal/usertext"
	"github.com/observebase/observebase/pkg/spec"
)

const (
	MaxEvidence       = 8
	MaxWords          = 400
	MaxMarkdownRunes  = 4000
	maxFirstLineRunes = 200
	evidenceWidth     = 12
	evidenceHeight    = 8
	evidenceColumns   = 2
	PinTag            = "finding"
	defaultTitle      = "Finding"
	answerTitle       = "Answer"
)

var (
	ErrNotFound   = errors.New("finding not found")
	ErrNoEvidence = errors.New("the finding has no evidence panels")

	ErrFolderNotFound = errors.New("folder not found")
	ErrPlacement      = errors.New("a finding is about a dashboard or filed in a folder, not both")
	ErrRequesterOnly  = errors.New("only the one who asked can save this answer, or a Superuser when it is about a dashboard")
	ErrAskPlacement   = errors.New("a finding about a dashboard has no other dashboard to ask on")
	ErrRunLost        = errors.New("the run no longer belongs to this attempt")
)

type Conclusion struct {
	RunID, DashboardID, FolderID pgtype.UUID
	Into                         pgtype.UUID
	Title, Markdown              string
	Evidence                     []spec.Panel
	From, To                     time.Time
	Windows                      map[string]Window
	Causes                       []Cause
}

type Observations interface {
	WriteConclusion(ctx context.Context, q *dbsqlc.Queries, by auth.Principal, c Conclusion) (id pgtype.UUID, created bool, err error)
	HoldAnswer(ctx context.Context, q *dbsqlc.Queries, by auth.Principal, runID, observationID pgtype.UUID) error
	Placement(ctx context.Context, by auth.Principal, observationID pgtype.UUID) (folders.Folder, folders.Abilities, error)
}

type ThreadReader func(ctx context.Context, by auth.Principal, messageIDs []pgtype.UUID) (map[pgtype.UUID]bool, error)

type AnswerReadRecorder func(ctx context.Context, runID pgtype.UUID)

type DatasourceNames func(ctx context.Context, by auth.Principal) map[string]string

type Author struct{ Kind, ID, Name string }

type Answer struct {
	ID, RowID, AgentRequestID, DashboardID string
	ObservationID, FolderID                string
	AskOnID, AskOnTitle                    string
	Existing                               []ExistingItem
	Title, Markdown                        string
	SuggestedChange                        string
	ObserveWorthy                          bool
	Structured                             Structured
	Unverified                             []Unverified
	Claims                                 []Claim
	Coverage                               Coverage
	Windows                                map[string]Window
	Restricted                             bool
	Evidence                               []spec.Panel
	From, To, CreatedAt                    time.Time
	RequestTo, AsOf                        *time.Time
	SharedIn                               pgtype.UUID
	CreatedBy                              Author
	RequestedBy                            Author
	Actor                                  actor.Actor
	Folder                                 *folders.Folder
	Abilities                              folders.Abilities
	observationHidden                      bool
	dashboardPurged                        bool
}

func (f Answer) Saved() bool {
	return f.ObservationID != ""
}

func Title(text string) string {
	if title := usertext.ShortTitle(text); title != "" {
		return title
	}
	return defaultTitle
}

func TitleFrom(given, question string, investigation bool) string {
	if title := usertext.ShortTitle(given); title != "" {
		return title
	}
	if investigation {
		return defaultTitle
	}
	if title := usertext.ShortTitle(question); title != "" {
		return title
	}
	return answerTitle
}

func FirstLine(markdown string) string {
	line := strings.TrimLeft(firstNonBlankLine(markdown), "#>-* ")
	if line == "" {
		return Title(markdown)
	}
	return cutRunes(line, maxFirstLineRunes)
}

func Words(markdown string) int {
	n := 0
	for _, token := range strings.FieldsFunc(markdown, func(r rune) bool { return r == '|' || unicode.IsSpace(r) }) {
		if strings.Trim(token, "-:") != "" {
			n++
		}
	}
	return n
}

func firstNonBlankLine(text string) string {
	for line := range strings.Lines(text) {
		if trimmed := strings.TrimSpace(line); trimmed != "" {
			return trimmed
		}
	}
	return ""
}

func cutRunes(s string, n int) string {
	if utf8.RuneCountInString(s) <= n {
		return s
	}
	return strings.TrimRight(string([]rune(s)[:n]), " \t")
}

func EvidenceSpecWith(title string, from, to time.Time, panels []json.RawMessage, variables []spec.Variable) (*spec.Dashboard, error) {
	placed := make([]map[string]json.RawMessage, len(panels))
	for i, raw := range panels {
		var panel map[string]json.RawMessage
		if err := json.Unmarshal(raw, &panel); err != nil || panel == nil {
			return nil, fmt.Errorf("evidence[%d] must be a JSON object", i)
		}
		id, err := json.Marshal(evidenceID(i))
		if err != nil {
			return nil, err
		}
		grid, err := json.Marshal(evidenceGrid(i))
		if err != nil {
			return nil, err
		}
		panel["id"], panel["gridPos"] = id, grid
		placed[i] = panel
	}
	document := map[string]any{
		"specVersion": spec.Version,
		"title":       title,
		"time":        evidenceTime(from, to),
		"panels":      placed,
	}
	if len(variables) > 0 {
		document["variables"] = variables
	}
	doc, err := json.Marshal(document)
	if err != nil {
		return nil, err
	}
	return spec.Parse(doc)
}

func (f Answer) Spec() *spec.Dashboard {
	return &spec.Dashboard{
		SpecVersion: spec.Version,
		Title:       f.Title,
		Description: FirstLine(f.Markdown),
		Time:        evidenceTime(f.From, f.To),
		Panels:      f.Evidence,
	}
}

func evidenceID(i int) string {
	return "evidence-" + strconv.Itoa(i+1)
}

func evidenceGrid(i int) spec.GridPos {
	return spec.GridPos{X: (i % evidenceColumns) * evidenceWidth, Y: (i / evidenceColumns) * evidenceHeight, W: evidenceWidth, H: evidenceHeight}
}

func evidenceTime(from, to time.Time) spec.TimeRange {
	return spec.TimeRange{From: from.UTC().Format(time.RFC3339Nano), To: to.UTC().Format(time.RFC3339Nano)}
}
