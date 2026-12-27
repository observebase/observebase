package transcript

import (
	"encoding/json"
	"time"
)

const Version = "run_input.v1"

const (
	ResultAnswer   = "save_answer"
	ResultProposal = "proposal"
	ResultVersion  = "version"
	EndTool        = "finish_run"
)

type RunInput struct {
	Version string  `json:"version"`
	Run     Run     `json:"run"`
	Layers  Layers  `json:"layers"`
	LeftOut LeftOut `json:"left_out"`
	Finish  Finish  `json:"finish"`

	Seen *Bookmark `json:"-"`
}

type Run struct {
	ID     string `json:"id"`
	Kind   string `json:"kind"`
	Intent string `json:"intent"`
	Place  Place  `json:"place"`
}

type Place struct {
	ChatID    string  `json:"chat_id"`
	ThreadID  *string `json:"thread_id"`
	MessageID string  `json:"message_id"`
}

type Finish struct {
	Result string `json:"result"`
	Tool   string `json:"tool"`
}

type Layers struct {
	Definition Definition `json:"definition"`
	Subject    *Card      `json:"subject"`
	Cause      Cause      `json:"cause"`
	Thread     []Message  `json:"thread"`
	Chat       Chat       `json:"chat"`
	Siblings   []Digest   `json:"siblings"`
	References []Card     `json:"references"`
	Notes      []Note     `json:"notes"`
	Changes    []string   `json:"changes"`
}

type LeftOut struct {
	Definition int `json:"definition"`
	Subject    int `json:"subject"`
	Cause      int `json:"cause"`
	Thread     int `json:"thread"`
	Chat       int `json:"chat"`
	Siblings   int `json:"siblings"`
	References int `json:"references"`
	Notes      int `json:"notes"`
	Changes    int `json:"changes"`
}

type Definition struct {
	Kind         string `json:"kind"`
	Name         string `json:"name"`
	Instructions string `json:"instructions"`
	Scope        string `json:"scope"`
}

type Ref struct {
	Kind     string `json:"kind"`
	ID       string `json:"id,omitempty"`
	ParentID string `json:"parent_id,omitempty"`
	Name     string `json:"name,omitempty"`
	From     string `json:"from,omitempty"`
	To       string `json:"to,omitempty"`
	Language string `json:"language,omitempty"`
	Query    string `json:"query,omitempty"`
}

type Card struct {
	Kind   string `json:"kind"`
	ID     string `json:"id"`
	Parent string `json:"parent,omitempty"`
	Title  string `json:"title"`
	Text   string `json:"text"`
	Links  []Ref  `json:"links"`
}

type Message struct {
	ID        string    `json:"id"`
	Author    string    `json:"author"`
	Kind      string    `json:"kind"`
	CreatedAt time.Time `json:"created_at"`
	Body      string    `json:"body"`
	Reactions string    `json:"reactions"`
	Digested  bool      `json:"digested"`
	Digest    string    `json:"-"`
}

type Wake struct {
	Trigger string    `json:"trigger"`
	Rule    string    `json:"rule"`
	Value   string    `json:"value"`
	At      time.Time `json:"at"`
	Hop     int       `json:"hop"`
}

type Pointer struct {
	Anchor        json.RawMessage `json:"anchor"`
	BlockID       *string         `json:"block_id"`
	ObservationID *string         `json:"observation_id"`
	ThreadAsk     bool            `json:"thread_ask"`
}

type Cause struct {
	Kind         string  `json:"kind"`
	Message      Message `json:"message"`
	Refs         []Ref   `json:"refs"`
	Pointer      Pointer `json:"pointer"`
	Wake         *Wake   `json:"wake"`
	ContinueNote string  `json:"continue_note"`
}

type Note struct {
	ID            string    `json:"id"`
	ObservationID string    `json:"observation_id"`
	Kind          string    `json:"kind"`
	Title         string    `json:"title"`
	Text          string    `json:"text"`
	WrittenAt     time.Time `json:"written_at"`
}

type Digest struct {
	ThreadID     string `json:"thread_id"`
	Text         string `json:"text"`
	State        string `json:"state"`
	ResultKind   string `json:"result_kind"`
	Title        string `json:"title"`
	LeadingCause string `json:"leading_cause"`
	FirstLine    string `json:"first_line,omitempty"`
	RunID        string `json:"run_id,omitempty"`
	Step         string `json:"step,omitempty"`
}

type Chat struct {
	Root     *Message  `json:"root"`
	Digests  []Digest  `json:"digests"`
	Messages []Message `json:"messages"`
}
