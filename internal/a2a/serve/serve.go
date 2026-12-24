package serve

import (
	"context"
	"fmt"
	"iter"
	"log/slog"
	"net/http"
	"time"

	wire "github.com/a2aproject/a2a-go/v2/a2a"
	"github.com/a2aproject/a2a-go/v2/a2asrv"
	a2alog "github.com/a2aproject/a2a-go/v2/log"

	"github.com/observebase/observebase/internal/a2a"
)

const (
	JSONRPCPath = "/a2a"
	RESTPath    = "/a2a/v1"
)

const maxPageSize = 100

type RefusalKind int

const (
	KindInvalid RefusalKind = iota + 1
	KindForbidden
	KindUnsupportedContent
	KindUnavailable
)

type Refusal struct {
	Kind   RefusalKind
	Public string
}

func (r *Refusal) Error() string { return r.Public }

func Invalid(public string) error { return &Refusal{Kind: KindInvalid, Public: public} }

func Forbidden(public string) error { return &Refusal{Kind: KindForbidden, Public: public} }

func Unsupported(public string) error { return &Refusal{Kind: KindUnsupportedContent, Public: public} }

func Unavailable(public string) error { return &Refusal{Kind: KindUnavailable, Public: public} }

type Message struct {
	ContextID string
	TaskID    string
	Text      string
	Data      []a2a.Data
	Push      *PushConfig
}

type PushConfig struct {
	ID          string
	TaskID      string
	URL         string
	Token       string
	Scheme      string
	Credentials string
}

type Part struct {
	Text string
	URL  string
	Data *a2a.Data
}

type Artifact struct {
	ID    string
	Name  string
	Parts []Part
}

type Task struct {
	ID        string
	ContextID string
	State     a2a.State
	At        time.Time
	Message   string
	Artifacts []Artifact
}

type StatusUpdate struct {
	TaskID    string
	ContextID string
	State     a2a.State
	At        time.Time
	Message   string
}

type ArtifactUpdate struct {
	TaskID    string
	ContextID string
	Artifact  Artifact
	Append    bool
	Last      bool
}

type Event struct {
	Task     *Task
	Status   *StatusUpdate
	Artifact *ArtifactUpdate
}

type ListQuery struct {
	ContextID        string
	State            a2a.State
	After            time.Time
	PageSize         int
	PageToken        string
	IncludeArtifacts bool
}

type TaskPage struct {
	Tasks         []Task
	Total         int
	NextPageToken string
}

type Tasks interface {
	Start(ctx context.Context, m Message) (Task, error)
	Continue(ctx context.Context, m Message) (Task, error)
	Get(ctx context.Context, taskID string) (Task, error)
	List(ctx context.Context, q ListQuery) (TaskPage, error)
	Cancel(ctx context.Context, taskID string) (Task, error)
	Subscribe(ctx context.Context, taskID string) iter.Seq2[Event, error]
	SetPush(ctx context.Context, cfg PushConfig) (PushConfig, error)
	GetPush(ctx context.Context, taskID, id string) (PushConfig, error)
	ListPush(ctx context.Context, taskID string) ([]PushConfig, error)
	DeletePush(ctx context.Context, taskID, id string) error
}

type Handlers struct {
	JSONRPC http.Handler
	REST    http.Handler
}

func New(tasks Tasks, logger *slog.Logger) Handlers {
	if logger == nil {
		logger = slog.Default()
	}
	logger = slog.New(scrubbed{logger.Handler()})
	handler := &a2asrv.InterceptedHandler{
		Handler:      &requestHandler{tasks: tasks},
		Interceptors: []a2asrv.CallInterceptor{failures{logger: logger}},
		Logger:       logger,
	}
	panics := a2asrv.WithTransportPanicHandler(func(r any) error {
		logger.Error("a2a handler panicked", slog.String("panic_type", fmt.Sprintf("%T", r)))
		return wire.ErrInternalError
	})
	return Handlers{
		JSONRPC: withLogger(logger, a2asrv.NewJSONRPCHandler(handler, panics)),
		REST:    withLogger(logger, http.StripPrefix(RESTPath, a2asrv.NewRESTHandler(handler, panics))),
	}
}

func withLogger(logger *slog.Logger, next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		next.ServeHTTP(w, r.WithContext(a2alog.AttachLogger(r.Context(), logger)))
	})
}
