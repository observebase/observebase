package signals

import (
	"context"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/observebase/observebase/internal/datasource"
	"github.com/observebase/observebase/internal/workspace"
)

type perWorkspace map[uuid.UUID][]datasource.Instance

func (p perWorkspace) Visible(ctx context.Context) []datasource.Instance {
	w, _ := workspace.From(ctx)
	return p[w.ID]
}

func TestReadingsAndFailuresOfTheSameUIDAreNeverSharedBetweenWorkspaces(t *testing.T) {
	t.Parallel()
	failing := func(string) ([]datasource.Frame, error) { return nil, datasource.ErrUnavailable }
	for _, order := range [][2]string{{"working", "failing"}, {"failing", "working"}} {
		t.Run(order[0]+" first", func(t *testing.T) {
			t.Parallel()
			working := &fakeDS{kind: "prometheus", answer: promAnswer}
			broken := &fakeDS{kind: "prometheus", answer: failing}
			ws := map[string]workspace.Workspace{"working": {ID: uuid.New()}, "failing": {ID: uuid.New()}}
			svc := New(Deps{
				Datasources: perWorkspace{
					ws["working"].ID: {instance("prom", working)},
					ws["failing"].ID: {instance("prom", broken)},
				},
				Runner: &fakeRunner{},
				Now:    func() time.Time { return scenarioNow },
			})
			for range 2 {
				for _, name := range order {
					answer, err := svc.Changed(workspace.With(context.Background(), ws[name]), ChangedRequest{})
					if err != nil {
						t.Fatal(err)
					}
					if read := len(answer.Read) == 1; read != (name == "working") {
						t.Errorf("%s workspace: read = %+v, unavailable = %+v", name, answer.Read, answer.Unavailable)
					}
				}
			}
			if working.sent() == 0 || broken.sent() == 0 {
				t.Errorf("each workspace's datasource is read: %d and %d queries", working.sent(), broken.sent())
			}
		})
	}
}
