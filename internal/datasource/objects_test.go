package datasource

import (
	"errors"
	"strings"
	"testing"

	"github.com/observebase/observebase/internal/auth"
	"github.com/observebase/observebase/internal/objects"
)

func TestADatasourceIsDescribedOnlyToThoseWhoMayQueryIt(t *testing.T) {
	t.Parallel()
	r, _, _ := newTestRegistry(t,
		Instance{UID: "prom", Name: "Prometheus", Datasource: fake("prometheus")},
		Instance{UID: "logs", Datasource: fake("loki")},
		Instance{UID: "audit", Name: "Audit logs", Datasource: fake("loki"), Audience: AudienceAdmins},
	)
	kinds := objects.New(r.Objects()...)
	vic := auth.Principal{Kind: auth.KindUser, ID: "vic", Role: auth.RoleViewer}
	ada := auth.Principal{Kind: auth.KindUser, ID: "ada", Role: auth.RoleAdmin}

	card, err := kinds.Card(t.Context(), vic, objects.Ref{Kind: "datasource", ID: "prom"}, 0)
	if err != nil || card.Title != "Prometheus" || card.Text != "Datasource prom of type prometheus." || card.AdminsOnly {
		t.Errorf("card = %+v, %v", card, err)
	}
	if card, _ := kinds.Card(t.Context(), vic, objects.Ref{Kind: "datasource", ID: "logs"}, 0); card.Title != "logs" {
		t.Errorf("a datasource with no name is titled by its uid: %+v", card)
	}
	if view, err := kinds.State(t.Context(), vic, objects.Ref{Kind: "datasource", ID: "prom"}); err != nil || view.State != "configured" {
		t.Errorf("state = %+v, %v", view, err)
	}
	for _, uid := range []string{"audit", "nothing"} {
		if _, err := kinds.Card(t.Context(), vic, objects.Ref{Kind: "datasource", ID: uid}, 0); !errors.Is(err, objects.ErrNotFound) {
			t.Errorf("%s card = %v", uid, err)
		}
		if _, err := kinds.State(t.Context(), vic, objects.Ref{Kind: "datasource", ID: uid}); !errors.Is(err, objects.ErrNotFound) {
			t.Errorf("%s state = %v", uid, err)
		}
	}
	everyoneRun := WithAccess(t.Context(), Access{By: ada, Audience: AudienceEveryone})
	if _, err := kinds.Card(everyoneRun, ada, objects.Ref{Kind: "datasource", ID: "audit"}, 0); !errors.Is(err, objects.ErrNotFound) {
		t.Errorf("a run read by everyone keeps its own access: %v", err)
	}
	if _, err := kinds.Card(WithAccess(t.Context(), system), vic, objects.Ref{Kind: "datasource", ID: "audit"}, 0); !errors.Is(err, objects.ErrNotFound) {
		t.Errorf("another reader's access is not borrowed: %v", err)
	}

	restricted := objects.Ref{Kind: "datasource", ID: "audit"}
	if card, err := kinds.Card(t.Context(), ada, restricted, 0); err != nil || !card.AdminsOnly || !strings.HasSuffix(card.Text, "Only Admins can query it.") {
		t.Errorf("an admin reads the datasource: %+v, %v", card, err)
	}
	leaveOut := objects.WithTitles(t.Context(), objects.Titles{Rule: objects.LeaveOutRestrictedTitles})
	if card, err := kinds.Card(leaveOut, ada, restricted, 0); err != nil || card.Title != "" || strings.Contains(card.Text, "Audit") {
		t.Errorf("a run leaving restricted titles out reads %+v, %v", card, err)
	}
	if card, err := kinds.Card(t.Context(), vic, objects.Ref{Kind: "datasource", ID: "prom"}, objects.MinBudget); err != nil || card.Size() > objects.MinBudget {
		t.Errorf("a card within its budget = %d bytes, %v", card.Size(), err)
	}
}
