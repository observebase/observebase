package savedsearches

import (
	"errors"
	"strings"
	"testing"

	"github.com/observebase/observebase/internal/datasource"
	"github.com/observebase/observebase/internal/folders/foldertest"
	"github.com/observebase/observebase/internal/objects"
)

func TestASavedSearchIsDescribedOnlyToReadersOfItsFolder(t *testing.T) {
	t.Parallel()
	e := newEnv(t)
	general := e.scalar(`SELECT id::text FROM folders WHERE general`)
	vault := foldertest.AdminsOnly(t, e.d, "Vault")
	open := e.saved("Ed", `{"kind":"metrics","title":"Checkout errors","datasource_uid":"prom","query":"sum(rate(errors_total[5m])) by (`+strings.Repeat("route, ", 60)+`status)","folder_id":"`+general+`"}`)
	audit := e.saved("Ada", `{"kind":"logs","title":"Audit","datasource_uid":"audit","query":"q","folder_id":"`+vault.String()+`"}`)
	r := objects.New(e.service.Objects()...)
	ada, vic := e.users["Ada"], e.users["Vic"]
	ref := objects.Ref{Kind: "saved_search", ID: open.ID}
	ctx := datasource.WithAccess(t.Context(), datasource.Access{By: vic})

	card, err := r.Card(ctx, vic, ref, 0)
	if err != nil || card.Title != "Checkout errors" || !strings.HasPrefix(card.Text, "Saved metrics search in folder General, on datasource prom, from now-1h to now.") || !strings.Contains(card.Text, "Query: sum(rate(errors_total[5m]))") {
		t.Fatalf("card = %+v, %v", card, err)
	}
	if len(card.Links) != 1 || card.Links[0] != (objects.Ref{Kind: "datasource", ID: "prom"}) {
		t.Errorf("the search links its datasource: %v", card.Links)
	}
	if view, err := r.State(ctx, vic, ref); err != nil || view.State != "saved" {
		t.Errorf("state = %+v, %v", view, err)
	}
	if cut, err := r.Card(ctx, vic, ref, objects.MinBudget); err != nil || cut.Size() > objects.MinBudget || cut.Title != "Checkout errors" {
		t.Errorf("cut card = %d bytes %+v, %v", cut.Size(), cut, err)
	}

	for name, id := range map[string]string{"hidden": audit.ID, "unknown": "0190a5c0-0000-7000-8000-00000000abcd", "not a uuid": "nope"} {
		if _, err := r.Card(ctx, vic, objects.Ref{Kind: "saved_search", ID: id}, 0); !errors.Is(err, objects.ErrNotFound) {
			t.Errorf("%s card = %v", name, err)
		}
		if _, err := r.State(ctx, vic, objects.Ref{Kind: "saved_search", ID: id}); !errors.Is(err, objects.ErrNotFound) {
			t.Errorf("%s state = %v", name, err)
		}
	}
	restricted := objects.Ref{Kind: "saved_search", ID: audit.ID}
	if card, err := r.Card(t.Context(), ada, restricted, 0); err != nil || !card.AdminsOnly || card.Folder != vault.String() {
		t.Errorf("an admin reads the search: %+v, %v", card, err)
	}
	leaveOut := objects.WithTitles(t.Context(), objects.Titles{Rule: objects.LeaveOutRestrictedTitles})
	if card, err := r.Card(leaveOut, ada, restricted, 0); err != nil || card.Title != "" || strings.Contains(card.Text, "audit") {
		t.Errorf("a run leaving restricted titles out reads %+v, %v", card, err)
	}
}
