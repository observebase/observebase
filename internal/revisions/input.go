package revisions

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"time"
	"unicode/utf8"

	"github.com/jackc/pgx/v5/pgtype"

	"github.com/observebase/observebase/internal/db"
)

const MaxInputBytes = 256 << 10

var ErrInvalidInput = errors.New("invalid run input")

type Input struct {
	Prompt               string
	Origin               pgtype.Text
	OriginClient         pgtype.Text
	TimeZone             pgtype.Text
	AsOf                 pgtype.Timestamptz
	ContextFrom          pgtype.Timestamptz
	ContextTo            pgtype.Timestamptz
	Scope                []byte
	Context              []byte
	PanelID              pgtype.Text
	Anchor               []byte
	BlockID              pgtype.UUID
	BaseVersion          pgtype.Int4
	SubjectObservationID pgtype.UUID
	AskDashboardID       pgtype.UUID
	ContinueNote         pgtype.Text
	ExtraCalls           int32
	BuildNew             bool
	KindOpen             bool
	CommentID            pgtype.UUID
	ThreadMessageID      pgtype.UUID
	Retry                bool
	AgentID              pgtype.UUID
}

type inputWindow struct {
	From *time.Time `json:"from"`
	To   *time.Time `json:"to"`
}

type inputWire struct {
	Prompt          string          `json:"prompt,omitempty"`
	Origin          string          `json:"origin,omitempty"`
	OriginClient    string          `json:"origin_client,omitempty"`
	TimeZone        string          `json:"time_zone,omitempty"`
	AsOf            *time.Time      `json:"as_of,omitempty"`
	Window          *inputWindow    `json:"window,omitempty"`
	Scope           json.RawMessage `json:"scope,omitempty"`
	Context         json.RawMessage `json:"context,omitempty"`
	PanelID         string          `json:"panel_id,omitempty"`
	Anchor          json.RawMessage `json:"anchor,omitempty"`
	BlockID         string          `json:"block_id,omitempty"`
	AskDashboardID  string          `json:"ask_dashboard_id,omitempty"`
	ContinueNote    string          `json:"continue_note,omitempty"`
	ExtraCalls      int32           `json:"extra_calls,omitempty"`
	BuildNew        bool            `json:"build_new,omitempty"`
	KindOpen        bool            `json:"kind_open,omitempty"`
	CommentID       string          `json:"comment_id,omitempty"`
	ThreadMessageID string          `json:"thread_message_id,omitempty"`
	Retry           bool            `json:"retry,omitempty"`
	AgentID         string          `json:"agent_id,omitempty"`
}

func (in Input) MarshalJSON() ([]byte, error) {
	wire := inputWire{
		Prompt: in.Prompt, Origin: in.Origin.String, OriginClient: in.OriginClient.String, TimeZone: in.TimeZone.String,
		Scope: in.Scope, Context: in.Context, PanelID: in.PanelID.String, Anchor: in.Anchor,
		ContinueNote: in.ContinueNote.String, ExtraCalls: in.ExtraCalls, BuildNew: in.BuildNew, KindOpen: in.KindOpen,
		Retry: in.Retry,
	}
	if in.AsOf.Valid {
		wire.AsOf = &in.AsOf.Time
	}
	if in.ContextFrom.Valid || in.ContextTo.Valid {
		wire.Window = &inputWindow{From: optionalInstant(in.ContextFrom), To: optionalInstant(in.ContextTo)}
	}
	if in.BlockID.Valid {
		wire.BlockID = in.BlockID.String()
	}
	for _, pair := range []struct {
		id     pgtype.UUID
		target *string
	}{
		{in.AskDashboardID, &wire.AskDashboardID},
		{in.CommentID, &wire.CommentID},
		{in.ThreadMessageID, &wire.ThreadMessageID},
		{in.AgentID, &wire.AgentID},
	} {
		if pair.id.Valid {
			*pair.target = pair.id.String()
		}
	}
	return json.Marshal(wire)
}

func (in *Input) UnmarshalJSON(raw []byte) error {
	var wire inputWire
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&wire); err != nil {
		return fmt.Errorf("%w: %w", ErrInvalidInput, err)
	}
	if _, err := decoder.Token(); !errors.Is(err, io.EOF) {
		return fmt.Errorf("%w: trailing data", ErrInvalidInput)
	}
	out := Input{
		Prompt: wire.Prompt, Origin: text(wire.Origin), OriginClient: text(wire.OriginClient), TimeZone: text(wire.TimeZone),
		Scope: present(wire.Scope), Context: present(wire.Context), PanelID: text(wire.PanelID), Anchor: present(wire.Anchor),
		ContinueNote: text(wire.ContinueNote), ExtraCalls: wire.ExtraCalls, BuildNew: wire.BuildNew, KindOpen: wire.KindOpen,
		Retry: wire.Retry,
	}
	if wire.AsOf != nil {
		out.AsOf = pgtype.Timestamptz{Time: *wire.AsOf, Valid: true}
	}
	if wire.Window != nil {
		out.ContextFrom, out.ContextTo = instant(wire.Window.From), instant(wire.Window.To)
	}
	for _, pair := range []struct {
		key    string
		target *pgtype.UUID
	}{
		{wire.BlockID, &out.BlockID},
		{wire.AskDashboardID, &out.AskDashboardID},
		{wire.CommentID, &out.CommentID},
		{wire.ThreadMessageID, &out.ThreadMessageID},
		{wire.AgentID, &out.AgentID},
	} {
		if pair.key == "" {
			continue
		}
		id, err := db.ParseUUID(pair.key)
		if err != nil {
			return fmt.Errorf("%w: %w", ErrInvalidInput, err)
		}
		*pair.target = id
	}
	*in = out
	return nil
}

func (in Input) Encode() ([]byte, error) {
	if err := in.Validate(); err != nil {
		return nil, err
	}
	return json.Marshal(in)
}

func (in Input) Validate() error {
	for _, check := range []func() error{in.checkText, in.checkLimits, in.checkJSON, in.checkSize} {
		if err := check(); err != nil {
			return err
		}
	}
	return nil
}

func (in Input) checkText() error {
	if err := checkInputText("prompt", in.Prompt, MaxPromptRunes); err != nil {
		return err
	}
	if err := checkInputText("continue_note", in.ContinueNote.String, MaxPromptRunes); err != nil {
		return err
	}
	if in.PanelID.Valid {
		if err := ValidPanelID(in.PanelID.String); err != nil {
			return fmt.Errorf("%w: %w", ErrInvalidInput, err)
		}
	}
	return nil
}

func (in Input) checkLimits() error {
	if len(in.TimeZone.String) > maxTimeZoneBytes {
		return fmt.Errorf("%w: time_zone is longer than %d bytes", ErrInvalidInput, maxTimeZoneBytes)
	}
	if in.ExtraCalls < 0 || in.ExtraCalls > MaxExtraCalls {
		return fmt.Errorf("%w: extra_calls is outside 0 to %d", ErrInvalidInput, MaxExtraCalls)
	}
	if in.ContextFrom.Valid && in.ContextTo.Valid && in.ContextTo.Time.Before(in.ContextFrom.Time) {
		return fmt.Errorf("%w: window ends before it starts", ErrInvalidInput)
	}
	return nil
}

func (in Input) checkJSON() error {
	if err := checkInputJSON("scope", in.Scope, '{'); err != nil {
		return err
	}
	if err := checkInputJSON("anchor", in.Anchor, '{'); err != nil {
		return err
	}
	if err := checkInputJSON("context", in.Context, '['); err != nil {
		return err
	}
	if len(in.Context) > 0 {
		var refs []json.RawMessage
		if err := json.Unmarshal(in.Context, &refs); err != nil || len(refs) > MaxContextRefs {
			return fmt.Errorf("%w: context takes at most %d references", ErrInvalidInput, MaxContextRefs)
		}
	}
	return nil
}

func (in Input) checkSize() error {
	encoded, err := json.Marshal(in)
	if err != nil {
		return fmt.Errorf("%w: %w", ErrInvalidInput, err)
	}
	if len(encoded) > MaxInputBytes {
		return fmt.Errorf("%w: input is larger than %d bytes", ErrInvalidInput, MaxInputBytes)
	}
	return nil
}

func checkInputText(name, value string, maxRunes int) error {
	if !utf8.ValidString(value) || utf8.RuneCountInString(value) > maxRunes {
		return fmt.Errorf("%w: %s is not valid text of at most %d characters", ErrInvalidInput, name, maxRunes)
	}
	return nil
}

func checkInputJSON(name string, raw []byte, open byte) error {
	if len(raw) == 0 {
		return nil
	}
	if !json.Valid(raw) || bytes.TrimSpace(raw)[0] != open {
		return fmt.Errorf("%w: %s is not the expected JSON shape", ErrInvalidInput, name)
	}
	return nil
}

func text(s string) pgtype.Text {
	return pgtype.Text{String: s, Valid: s != ""}
}

func present(raw json.RawMessage) []byte {
	if len(raw) == 0 || bytes.Equal(raw, []byte("null")) {
		return nil
	}
	return raw
}

func instant(t *time.Time) pgtype.Timestamptz {
	if t == nil {
		return pgtype.Timestamptz{}
	}
	return pgtype.Timestamptz{Time: *t, Valid: true}
}

func optionalInstant(t pgtype.Timestamptz) *time.Time {
	if !t.Valid {
		return nil
	}
	return &t.Time
}
