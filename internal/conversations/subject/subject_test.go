package subject_test

import (
	"context"
	"errors"
	"slices"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/observebase/observebase/internal/conversations/subject"
	"github.com/observebase/observebase/internal/db/dbsqlc"
)

type recorder struct {
	statements []string
	args       [][]any
	execs      []string
	missing    string
	broken     bool
	execFails  bool
}

func (r *recorder) Exec(_ context.Context, sql string, _ ...any) (pgconn.CommandTag, error) {
	r.execs = append(r.execs, sql)
	if r.execFails {
		return pgconn.CommandTag{}, errors.New("connection reset")
	}
	return pgconn.CommandTag{}, nil
}

func (r *recorder) Query(ctx context.Context, sql string, args ...any) (pgx.Rows, error) {
	if r.broken {
		return nil, errors.New("connection reset")
	}
	return &rows{row: r.QueryRow(ctx, sql, args...).(row)}, nil
}

func (r *recorder) QueryRow(_ context.Context, sql string, args ...any) pgx.Row {
	r.statements = append(r.statements, sql)
	r.args = append(r.args, args)
	return row{missing: r.missing != "" && strings.Contains(sql, r.missing), broken: r.broken}
}

type row struct{ missing, broken bool }

type rows struct {
	row
	read bool
}

func (r *rows) Close()                                       {}
func (r *rows) Err() error                                   { return nil }
func (r *rows) CommandTag() pgconn.CommandTag                { return pgconn.CommandTag{} }
func (r *rows) FieldDescriptions() []pgconn.FieldDescription { return nil }
func (r *rows) Values() ([]any, error)                       { return nil, nil }
func (r *rows) RawValues() [][]byte                          { return nil }
func (r *rows) Conn() *pgx.Conn                              { return nil }
func (r *rows) TypeMap() *pgtype.Map                         { return nil }

func (r *rows) Next() bool {
	if r.read || r.missing {
		return false
	}
	r.read = true
	return true
}

func (r row) Scan(dest ...any) error {
	if r.broken {
		return errors.New("connection reset")
	}
	if r.missing {
		return pgx.ErrNoRows
	}
	for _, d := range dest {
		if u, ok := d.(*pgtype.UUID); ok {
			*u = id(9)
		}
	}
	return nil
}

func id(b byte) pgtype.UUID { return pgtype.UUID{Bytes: [16]byte{b}, Valid: true} }

func locked(r *recorder) []string {
	out := make([]string, len(r.statements))
	for i, sql := range r.statements {
		_, afterFrom, _ := strings.Cut(sql, "FROM ")
		table := strings.Fields(afterFrom)[0]
		out[i] = table
		if _, clause, ok := strings.Cut(sql, "FOR "); ok {
			out[i] += ":FOR " + strings.TrimSpace(strings.TrimSuffix(strings.TrimSpace(clause), ";"))
		}
	}
	return out
}

func TestLocksTakeSubjectThenChatThenThread(t *testing.T) {
	t.Parallel()
	for _, tc := range []struct {
		name  string
		place subject.Place
		mode  subject.Mode
		want  []string
	}{
		{"an observation thread", subject.Place{Kind: subject.Observation, ID: id(1), Thread: id(3)}, subject.Shared, []string{"live_observations:FOR KEY SHARE", "messages:FOR NO KEY UPDATE", "messages"}},
		{"a dashboard annotation thread", subject.Place{Kind: subject.Annotation, ID: id(1), Dashboard: id(2), Thread: id(3)}, subject.Shared, []string{"live_dashboards:FOR KEY SHARE", "annotations:FOR KEY SHARE", "messages:FOR NO KEY UPDATE", "messages"}},
		{"a proposal thread", subject.Place{Kind: subject.Proposal, ID: id(1), Dashboard: id(2), Thread: id(3)}, subject.Shared, []string{"live_dashboards:FOR KEY SHARE", "proposals:FOR KEY SHARE", "messages:FOR NO KEY UPDATE", "messages"}},
		{"a dashboard chat", subject.Place{Kind: subject.Dashboard, ID: id(2), Conversation: id(4)}, subject.Shared, []string{"live_dashboards:FOR KEY SHARE", "conversations:FOR NO KEY UPDATE"}},
		{"an observation chat", subject.Place{Kind: subject.Observation, ID: id(1), Conversation: id(4)}, subject.Run, []string{"observations:FOR UPDATE", "conversations:FOR NO KEY UPDATE"}},
		{"everything at once", subject.Place{Kind: subject.Observation, ID: id(1), Dashboard: id(2), Conversation: id(4), Thread: id(3)}, subject.Run, []string{"live_dashboards:FOR KEY SHARE", "observations:FOR UPDATE", "conversations:FOR NO KEY UPDATE", "messages:FOR NO KEY UPDATE", "messages"}},
		{"a Home chat", subject.Place{Conversation: id(4)}, subject.Shared, []string{"conversations:FOR NO KEY UPDATE"}},
	} {
		r := &recorder{}
		if _, err := subject.Lock(t.Context(), dbsqlc.New(r), tc.place, tc.mode); err != nil {
			t.Fatalf("%s: %v", tc.name, err)
		}
		if got := locked(r); !slices.Equal(got, tc.want) {
			t.Errorf("%s locked %v, want %v", tc.name, got, tc.want)
		}
	}
}

func TestALockedReplySubjectIsSkippedAndAGoneOneIsReported(t *testing.T) {
	t.Parallel()
	r := &recorder{}
	if _, err := subject.Lock(t.Context(), dbsqlc.New(r), subject.Place{Kind: subject.Dashboard, ID: id(2)}, subject.SkipLocked); err != nil || !strings.Contains(r.statements[0], "SKIP LOCKED") {
		t.Errorf("dashboard = %v, %v", r.statements, err)
	}
	r = &recorder{missing: "SKIP LOCKED"}
	if _, err := subject.Lock(t.Context(), dbsqlc.New(r), subject.Place{Kind: subject.Observation, ID: id(1)}, subject.SkipLocked); !errors.Is(err, subject.ErrUnavailable) {
		t.Errorf("a locked observation = %v", err)
	}
	if _, err := subject.Lock(t.Context(), dbsqlc.New(&recorder{}), subject.Place{Kind: subject.Annotation, ID: id(1)}, subject.SkipLocked); !errors.Is(err, subject.ErrUnavailable) {
		t.Errorf("an annotation = %v", err)
	}
	for _, from := range []string{"live_dashboards", "annotations", "conversations"} {
		r = &recorder{missing: "FROM " + from}
		place := subject.Place{Kind: subject.Annotation, ID: id(1), Dashboard: id(2), Conversation: id(4), Thread: id(3)}
		if _, err := subject.Lock(t.Context(), dbsqlc.New(r), place, subject.Shared); !errors.Is(err, subject.ErrNotFound) {
			t.Errorf("%s gone = %v", from, err)
		}
	}
	for _, from := range []string{"FROM messages WHERE id", "WITH x AS"} {
		r = &recorder{missing: from}
		_, err := subject.Lock(t.Context(), dbsqlc.New(r), subject.Place{Kind: subject.Dashboard, ID: id(2), Thread: id(3)}, subject.Shared)
		if !errors.Is(err, pgx.ErrNoRows) || errors.Is(err, subject.ErrNotFound) {
			t.Errorf("a gone thread at %s = %v", from, err)
		}
	}
}

func TestALockThatFailsForAnyOtherReasonKeepsItsCause(t *testing.T) {
	t.Parallel()
	for _, mode := range []subject.Mode{subject.Shared, subject.SkipLocked} {
		_, err := subject.Lock(t.Context(), dbsqlc.New(&recorder{broken: true}), subject.Place{Kind: subject.Dashboard, ID: id(2)}, mode)
		if err == nil || errors.Is(err, subject.ErrNotFound) || errors.Is(err, subject.ErrUnavailable) || !strings.Contains(err.Error(), "connection reset") {
			t.Errorf("mode %d = %v", mode, err)
		}
	}
	_, err := subject.Lock(t.Context(), dbsqlc.New(&recorder{broken: true}), subject.Place{Thread: id(3)}, subject.Shared)
	if err == nil || !strings.Contains(err.Error(), "connection reset") {
		t.Errorf("thread = %v", err)
	}
}

func TestAThreadRootThatCannotBeReadKeepsItsCause(t *testing.T) {
	t.Parallel()
	_, err := subject.Thread(t.Context(), dbsqlc.New(&recorder{broken: true}), id(3))
	if err == nil || !strings.Contains(err.Error(), "connection reset") {
		t.Errorf("thread = %v", err)
	}
}
