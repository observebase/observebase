package inbound

import (
	"context"
	"encoding/json"
	"iter"
	"net/url"
	"sync"
	"time"

	"github.com/observebase/observebase/internal/a2a"
	"github.com/observebase/observebase/internal/a2a/serve"
	"github.com/observebase/observebase/internal/auth"
)

const (
	SchemaTask   = "task.v1"
	SchemaAnswer = "answer.v1"

	SkillAsk         = "ask"
	SkillInvestigate = "investigate"
	SkillBuild       = "build-dashboard"
)

const (
	RunQueued    = "queued"
	RunRunning   = "running"
	RunCanceling = "canceling"
	RunWaiting   = "input_required"
	RunSucceeded = "succeeded"
	RunFailed    = "failed"
	RunCanceled  = "canceled"
)

const (
	defaultPageSize = 50
	defaultPoll     = 2 * time.Second
	defaultStreams  = 10
	answerArtifact  = "answer"
	linksArtifact   = "links"
	defaultPushID   = "default"
)

type Start struct {
	Prompt        string
	Skill         string
	DashboardID   string
	ObservationID string
	ThreadID      string
	Push          *serve.PushConfig
}

type Answer struct {
	Title    string
	Markdown string
	JSON     json.RawMessage
}

type Link struct {
	Name string
	URL  string
}

type Run struct {
	ID       string
	ThreadID string
	State    string
	At       time.Time
	Error    string
	Question string
	Answer   *Answer
	Links    []Link
}

type Query struct {
	ThreadID string
	States   []string
	After    time.Time
	Limit    int
	Cursor   string
	Results  bool
}

type Page struct {
	Runs  []Run
	Total int
	Next  string
}

type Runs interface {
	Start(ctx context.Context, s Start) (Run, error)
	Get(ctx context.Context, id string, results bool) (Run, error)
	List(ctx context.Context, q Query) (Page, error)
	Cancel(ctx context.Context, id string) (Run, error)
	Reply(ctx context.Context, id, text string) (Run, error)
	Changes(ctx context.Context) (<-chan struct{}, func(), error)
	SetPush(ctx context.Context, cfg serve.PushConfig) error
	Push(ctx context.Context, taskID string) (serve.PushConfig, bool, error)
	DeletePush(ctx context.Context, taskID string) error
}

type Tasks struct {
	runs    Runs
	poll    time.Duration
	streams int
	allowed func(context.Context) (bool, error)

	mu   sync.Mutex
	open map[string]int
}

var _ serve.Tasks = (*Tasks)(nil)

type Option func(*Tasks)

func WithPoll(d time.Duration) Option { return func(t *Tasks) { t.poll = d } }

func WithStreamLimit(n int) Option { return func(t *Tasks) { t.streams = n } }

func WithStillAllowed(allowed func(context.Context) (bool, error)) Option {
	return func(t *Tasks) { t.allowed = allowed }
}

func New(runs Runs, opts ...Option) *Tasks {
	t := &Tasks{runs: runs, poll: defaultPoll, streams: defaultStreams, open: map[string]int{}}
	for _, opt := range opts {
		opt(t)
	}
	return t
}

type taskData struct {
	Skill         string `json:"skill"`
	DashboardID   string `json:"dashboard_id"`
	ObservationID string `json:"observation_id"`
}

func startOf(m serve.Message) (Start, error) {
	if m.Push != nil {
		push, err := pushOf(*m.Push)
		if err != nil {
			return Start{}, err
		}
		m.Push = &push
	}
	if m.Text == "" {
		return Start{}, serve.Invalid("message needs a text part with the request")
	}
	s := Start{Prompt: m.Text, Skill: SkillAsk, ThreadID: m.ContextID, Push: m.Push}
	for _, d := range m.Data {
		if d.Schema != SchemaTask {
			return Start{}, serve.Unsupported("data parts other than " + SchemaTask + " are not accepted")
		}
		var td taskData
		raw, err := json.Marshal(d.Value)
		if err == nil {
			err = json.Unmarshal(raw, &td)
		}
		if err != nil {
			return Start{}, serve.Invalid(SchemaTask + " data part is not an object of skill, dashboard_id and observation_id")
		}
		if td.Skill != "" {
			s.Skill = td.Skill
		}
		s.DashboardID, s.ObservationID = td.DashboardID, td.ObservationID
	}
	switch s.Skill {
	case SkillAsk, SkillInvestigate, SkillBuild:
	default:
		return Start{}, serve.Invalid("skill must be ask, investigate or build-dashboard")
	}
	if s.DashboardID != "" && s.ObservationID != "" {
		return Start{}, serve.Invalid("name a dashboard or an observation, not both")
	}
	if s.Skill == SkillBuild && (s.DashboardID != "" || s.ObservationID != "") {
		return Start{}, serve.Invalid("build-dashboard builds a new dashboard and takes no subject")
	}
	return s, nil
}

func (t *Tasks) Start(ctx context.Context, m serve.Message) (serve.Task, error) {
	s, err := startOf(m)
	if err != nil {
		return serve.Task{}, err
	}
	run, err := t.runs.Start(ctx, s)
	if err != nil {
		return serve.Task{}, err
	}
	return taskOf(run), nil
}

func (t *Tasks) Continue(ctx context.Context, m serve.Message) (serve.Task, error) {
	prior, err := t.runs.Get(ctx, m.TaskID, false)
	if err != nil {
		return serve.Task{}, err
	}
	if m.ContextID != "" && m.ContextID != prior.ThreadID {
		return serve.Task{}, serve.Invalid("contextId is not the context of taskId")
	}
	if prior.State == RunWaiting {
		return t.reply(ctx, m)
	}
	m.ContextID = prior.ThreadID
	return t.Start(ctx, m)
}

func (t *Tasks) reply(ctx context.Context, m serve.Message) (serve.Task, error) {
	if m.Text == "" || len(m.Data) > 0 {
		return serve.Task{}, serve.Invalid("the task waits for an answer: send it as a text part alone")
	}
	run, err := t.runs.Reply(ctx, m.TaskID, m.Text)
	if err != nil {
		return serve.Task{}, err
	}
	return taskOf(run), nil
}

func (t *Tasks) Get(ctx context.Context, taskID string) (serve.Task, error) {
	run, err := t.runs.Get(ctx, taskID, true)
	if err != nil {
		return serve.Task{}, err
	}
	return taskOf(run), nil
}

func (t *Tasks) List(ctx context.Context, q serve.ListQuery) (serve.TaskPage, error) {
	query := Query{ThreadID: q.ContextID, After: q.After, Limit: q.PageSize, Cursor: q.PageToken, Results: q.IncludeArtifacts}
	if query.Limit <= 0 {
		query.Limit = defaultPageSize
	}
	if q.State != "" {
		query.States = runStates[q.State]
		if len(query.States) == 0 {
			return serve.TaskPage{}, nil
		}
	}
	page, err := t.runs.List(ctx, query)
	if err != nil {
		return serve.TaskPage{}, err
	}
	out := serve.TaskPage{Tasks: make([]serve.Task, len(page.Runs)), Total: page.Total, NextPageToken: page.Next}
	for i, run := range page.Runs {
		out.Tasks[i] = taskOf(run)
	}
	return out, nil
}

func (t *Tasks) Cancel(ctx context.Context, taskID string) (serve.Task, error) {
	run, err := t.runs.Cancel(ctx, taskID)
	if err != nil {
		return serve.Task{}, err
	}
	return taskOf(run), nil
}

func (t *Tasks) openStream(ctx context.Context) (func(), bool) {
	by, _ := auth.FromContext(ctx)
	key := string(by.Kind) + "/" + by.ID
	t.mu.Lock()
	defer t.mu.Unlock()
	if t.open[key] >= t.streams {
		return nil, false
	}
	t.open[key]++
	return func() {
		t.mu.Lock()
		defer t.mu.Unlock()
		if t.open[key]--; t.open[key] == 0 {
			delete(t.open, key)
		}
	}, true
}

func (t *Tasks) Subscribe(ctx context.Context, taskID string) iter.Seq2[serve.Event, error] {
	return func(yield func(serve.Event, error) bool) {
		release, ok := t.openStream(ctx)
		if !ok {
			yield(serve.Event{}, serve.Unavailable("too many open streams for this caller; close one and retry"))
			return
		}
		defer release()
		wakes, stop, err := t.runs.Changes(ctx)
		if err != nil {
			yield(serve.Event{}, err)
			return
		}
		defer stop()
		run, err := t.runs.Get(ctx, taskID, true)
		if err != nil {
			yield(serve.Event{}, err)
			return
		}
		task := taskOf(run)
		if !yield(serve.Event{Task: &task}, nil) || terminal(run.State) {
			return
		}
		t.follow(ctx, run, wakes, yield)
	}
}

func (t *Tasks) stillAllowed(ctx context.Context) error {
	if t.allowed == nil {
		return nil
	}
	on, err := t.allowed(ctx)
	if err == nil && !on {
		return serve.Forbidden("this caller no longer takes A2A tasks")
	}
	return err
}

func (t *Tasks) follow(ctx context.Context, last Run, wakes <-chan struct{}, yield func(serve.Event, error) bool) {
	tick := time.NewTicker(t.poll)
	defer tick.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-wakes:
		case <-tick.C:
			if err := t.stillAllowed(ctx); err != nil {
				yield(serve.Event{}, err)
				return
			}
		}
		run, err := t.runs.Get(ctx, last.ID, false)
		if err != nil {
			yield(serve.Event{}, err)
			return
		}
		if stateOf(run.State) == stateOf(last.State) {
			continue
		}
		if terminal(run.State) {
			if run, err = t.runs.Get(ctx, last.ID, true); err != nil {
				yield(serve.Event{}, err)
				return
			}
			for _, a := range artifactsOf(run) {
				if !yield(serve.Event{Artifact: &serve.ArtifactUpdate{TaskID: run.ID, ContextID: run.ThreadID, Artifact: a, Last: true}}, nil) {
					return
				}
			}
		}
		task := taskOf(run)
		if !yield(serve.Event{Status: &serve.StatusUpdate{TaskID: task.ID, ContextID: task.ContextID, State: task.State, At: task.At, Message: task.Message}}, nil) || terminal(run.State) {
			return
		}
		last = run
	}
}

func (t *Tasks) SetPush(ctx context.Context, cfg serve.PushConfig) (serve.PushConfig, error) {
	cfg, err := pushOf(cfg)
	if err != nil {
		return serve.PushConfig{}, err
	}
	if cfg.TaskID == "" {
		return serve.PushConfig{}, serve.Invalid("a push config needs its task id")
	}
	if err := t.runs.SetPush(ctx, cfg); err != nil {
		return serve.PushConfig{}, err
	}
	return cfg, nil
}

func (t *Tasks) GetPush(ctx context.Context, taskID, id string) (serve.PushConfig, error) {
	cfg, found, err := t.runs.Push(ctx, taskID)
	if err != nil {
		return serve.PushConfig{}, err
	}
	if !found || id != "" && id != cfg.ID {
		return serve.PushConfig{}, serve.Invalid("the task has no push config with that id")
	}
	return cfg, nil
}

func (t *Tasks) ListPush(ctx context.Context, taskID string) ([]serve.PushConfig, error) {
	cfg, found, err := t.runs.Push(ctx, taskID)
	if err != nil || !found {
		return []serve.PushConfig{}, err
	}
	return []serve.PushConfig{cfg}, nil
}

func (t *Tasks) DeletePush(ctx context.Context, taskID, id string) error {
	cfg, found, err := t.runs.Push(ctx, taskID)
	if err != nil || !found || id != "" && id != cfg.ID {
		return err
	}
	return t.runs.DeletePush(ctx, taskID)
}

func pushOf(cfg serve.PushConfig) (serve.PushConfig, error) {
	u, err := url.Parse(cfg.URL)
	if err != nil || u.Scheme != "https" || u.Host == "" || u.User != nil {
		return serve.PushConfig{}, serve.Invalid("a push config needs an https url without user info")
	}
	if cfg.Credentials != "" && cfg.Scheme == "" {
		return serve.PushConfig{}, serve.Invalid("push credentials need their auth scheme")
	}
	if cfg.ID == "" {
		cfg.ID = defaultPushID
	}
	return cfg, nil
}

var runStates = map[a2a.State][]string{
	a2a.StateSubmitted:     {RunQueued},
	a2a.StateWorking:       {RunRunning, RunCanceling},
	a2a.StateInputRequired: {RunWaiting},
	a2a.StateCompleted:     {RunSucceeded},
	a2a.StateFailed:        {RunFailed},
	a2a.StateCanceled:      {RunCanceled},
}

func stateOf(run string) a2a.State {
	switch run {
	case RunQueued:
		return a2a.StateSubmitted
	case RunRunning, RunCanceling:
		return a2a.StateWorking
	case RunWaiting:
		return a2a.StateInputRequired
	case RunSucceeded:
		return a2a.StateCompleted
	case RunCanceled:
		return a2a.StateCanceled
	}
	return a2a.StateFailed
}

func terminal(run string) bool {
	return run == RunSucceeded || run == RunFailed || run == RunCanceled
}

func taskOf(run Run) serve.Task {
	task := serve.Task{ID: run.ID, ContextID: run.ThreadID, State: stateOf(run.State), At: run.At, Artifacts: artifactsOf(run)}
	switch {
	case run.State == RunFailed:
		task.Message = run.Error
	case run.State == RunWaiting:
		task.Message = run.Question
	case run.Answer != nil:
		task.Message = run.Answer.Title
	}
	return task
}

func artifactsOf(run Run) []serve.Artifact {
	var out []serve.Artifact
	if a := run.Answer; a != nil {
		parts := []serve.Part{{Text: a.Markdown}}
		if len(a.JSON) > 0 {
			parts = append(parts, serve.Part{Data: &a2a.Data{Schema: SchemaAnswer, Value: a.JSON}})
		}
		out = append(out, serve.Artifact{ID: answerArtifact, Name: a.Title, Parts: parts})
	}
	if len(run.Links) > 0 {
		parts := make([]serve.Part, len(run.Links))
		for i, l := range run.Links {
			parts[i] = serve.Part{URL: l.URL}
		}
		out = append(out, serve.Artifact{ID: linksArtifact, Name: "Links", Parts: parts})
	}
	return out
}
