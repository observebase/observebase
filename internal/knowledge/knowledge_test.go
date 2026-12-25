package knowledge_test

import (
	"context"
	"errors"
	"os"
	"strings"
	"testing"

	"github.com/observebase/observebase/internal/actor"
	"github.com/observebase/observebase/internal/auth"
	"github.com/observebase/observebase/internal/db"
	"github.com/observebase/observebase/internal/db/dbsqlc"
	"github.com/observebase/observebase/internal/db/dbtest"
	"github.com/observebase/observebase/internal/folders"
	"github.com/observebase/observebase/internal/grantmode"
	"github.com/observebase/observebase/internal/knowledge"
	"github.com/observebase/observebase/internal/origin"
)

func TestMain(m *testing.M) { os.Exit(dbtest.Main(m)) }

type world struct {
	db     *dbtest.Database
	svc    *knowledge.Service
	editor auth.Principal
	viewer auth.Principal
}

func newWorld(t *testing.T) *world {
	t.Helper()
	d := dbtest.New(t)
	w := &world{db: d, svc: knowledge.New(d.DB, folders.NewAccess(d.DB))}
	w.editor, w.viewer = w.user(t, "Eda", auth.RoleEditor), w.user(t, "Vic", auth.RoleViewer)
	return w
}

func (w *world) user(t *testing.T, name string, role auth.Role) auth.Principal {
	t.Helper()
	row, err := w.db.Queries().UpsertUser(t.Context(), dbsqlc.UpsertUserParams{OidcIssuer: "https://idp.example.com", OidcSubject: name, Email: name + "@example.com", Name: name, Groups: []string{}})
	if err != nil {
		t.Fatal(err)
	}
	return auth.Principal{Kind: auth.KindUser, ID: row.ID.String(), Name: name, Role: role, Groups: []string{}}
}

func (w *world) add(t *testing.T, title string, services ...string) knowledge.Entry {
	t.Helper()
	entry, err := w.svc.Create(t.Context(), w.editor, knowledge.Input{Kind: knowledge.KindRunbook, Title: title, Body: "Restart the pool.", Services: services})
	if err != nil {
		t.Fatal(err)
	}
	return entry
}

func text(s string) *string { return &s }

func TestAUserAddsChangesAndDeletesAnEntry(t *testing.T) {
	w := newWorld(t)
	entry := w.add(t, "  Pool is full  ", "checkout", "checkout", "payments")
	if entry.Title != "Pool is full" || entry.Version != 1 || entry.ApprovedBy != "Eda" || len(entry.Services) != 2 {
		t.Fatalf("entry = %+v", entry)
	}
	id, _ := db.ParseUUID(entry.ID)
	changed, err := w.svc.Update(t.Context(), w.editor, id, 1, knowledge.Fields{Body: text("Raise the limit.")})
	if err != nil || changed.Version != 2 || changed.Body != "Raise the limit." || changed.Title != "Pool is full" {
		t.Fatalf("changed = %+v, %v", changed, err)
	}
	same, err := w.svc.Update(t.Context(), w.editor, id, 2, knowledge.Fields{Title: text("Pool is full")})
	if err != nil || same.Version != 2 {
		t.Errorf("a change of nothing gave version %d, %v", same.Version, err)
	}
	var stale *knowledge.ChangedError
	if _, err := w.svc.Update(t.Context(), w.editor, id, 1, knowledge.Fields{Body: text("Old")}); !errors.As(err, &stale) || stale.Version != 2 {
		t.Errorf("an update of an old version gave %v", err)
	}
	if err := w.svc.Delete(t.Context(), w.editor, id); err != nil {
		t.Fatal(err)
	}
	if _, err := w.svc.Get(t.Context(), w.editor, id); !errors.Is(err, knowledge.ErrNotFound) {
		t.Errorf("a deleted entry gave %v", err)
	}
	var leaked int
	if err := w.db.SQLDB(t).QueryRowContext(t.Context(), `SELECT count(*) FROM activity WHERE target_kind = 'knowledge' AND (data::text LIKE '%Pool%' OR data::text LIKE '%Raise%')`).Scan(&leaked); err != nil || leaked != 0 {
		t.Errorf("%d activity entries hold text of the entry, %v", leaked, err)
	}
}

func TestOnlyAPersonWhoCanEditWritesDirectly(t *testing.T) {
	w := newWorld(t)
	entry := w.add(t, "Pool is full")
	id, _ := db.ParseUUID(entry.ID)
	account := w.editor
	account.Kind = auth.KindServiceAccount
	for name, c := range map[string]struct {
		ctx  context.Context
		by   auth.Principal
		want error
	}{
		"viewer":          {t.Context(), w.viewer, knowledge.ErrForbidden},
		"service account": {t.Context(), account, knowledge.ErrPersonOnly},
		"run":             {actor.WithRun(t.Context(), "0190a5c0-0000-7000-8000-000000000001"), w.editor, knowledge.ErrPersonOnly},
		"MCP":             {origin.With(t.Context(), origin.Origin{Kind: origin.MCP}), w.editor, knowledge.ErrPersonOnly},
		"propose mode":    {grantmode.With(t.Context(), grantmode.Propose), w.editor, knowledge.ErrPersonOnly},
	} {
		if _, err := w.svc.Update(c.ctx, c.by, id, 1, knowledge.Fields{Body: text("x")}); !errors.Is(err, c.want) {
			t.Errorf("%s: update gave %v, want %v", name, err, c.want)
		}
		if err := w.svc.Delete(c.ctx, c.by, id); !errors.Is(err, c.want) {
			t.Errorf("%s: delete gave %v, want %v", name, err, c.want)
		}
		if got, err := w.svc.Get(c.ctx, c.by, id); err != nil || len(got.AllowedActions) > 0 && got.AllowedActions[0] != knowledge.ActionSuggest {
			t.Errorf("%s: may %v, %v", name, got.AllowedActions, err)
		}
	}
}

func TestSomeoneWithoutTheGeneralFolderSeesNoKnowledge(t *testing.T) {
	w := newWorld(t)
	entry := w.add(t, "Pool is full", "checkout")
	id, _ := db.ParseUUID(entry.ID)
	ctx := folders.WithScope(t.Context(), nil)
	if _, err := w.svc.Get(ctx, w.editor, id); !errors.Is(err, knowledge.ErrNotFound) {
		t.Errorf("get gave %v", err)
	}
	if page, err := w.svc.List(ctx, w.editor, knowledge.ListQuery{Limit: 10}); err != nil || len(page.Entries) != 0 || page.CanCreate {
		t.Errorf("list gave %+v, %v", page, err)
	}
	if found, err := w.svc.Relevant(ctx, w.editor, []string{"checkout"}, ""); err != nil || len(found) != 0 {
		t.Errorf("relevant gave %+v, %v", found, err)
	}
}

func TestAListPagesAndNarrows(t *testing.T) {
	w := newWorld(t)
	w.add(t, "Pool is full", "checkout")
	w.add(t, "Queue lags", "Billing")
	last := w.add(t, "Disk fills up")
	page, err := w.svc.List(t.Context(), w.viewer, knowledge.ListQuery{Limit: 2})
	if err != nil || len(page.Entries) != 2 || page.Entries[0].ID != last.ID || page.Next == nil || page.CanCreate {
		t.Fatalf("page = %+v, %v", page, err)
	}
	rest, err := w.svc.List(t.Context(), w.viewer, knowledge.ListQuery{Limit: 2, After: page.Next})
	if err != nil || len(rest.Entries) != 1 || rest.Next != nil {
		t.Fatalf("rest = %+v, %v", rest, err)
	}
	for _, q := range []knowledge.ListQuery{{Service: "billing"}, {Words: "queue"}, {Kind: knowledge.KindRunbook, Words: "billing"}} {
		q.Limit = 5
		if got, err := w.svc.List(t.Context(), w.viewer, q); err != nil || len(got.Entries) != 1 || got.Entries[0].Title != "Queue lags" {
			t.Errorf("%+v gave %+v, %v", q, got.Entries, err)
		}
	}
	if got, err := w.svc.List(t.Context(), w.viewer, knowledge.ListQuery{Kind: knowledge.KindLesson, Limit: 5}); err != nil || len(got.Entries) != 0 {
		t.Errorf("lessons = %+v, %v", got.Entries, err)
	}
}

func TestRelevantEntriesFitTheServicesOrTheRequest(t *testing.T) {
	w := newWorld(t)
	w.add(t, "Pool is full", "Checkout")
	w.add(t, "Queue lags behind", "billing")
	w.add(t, "Certificates expire")
	found, err := w.svc.Relevant(t.Context(), w.viewer, []string{"checkout"}, "why does the queue lag?")
	if err != nil || len(found) != 2 || found[0].Title != "Pool is full" || found[1].Title != "Queue lags behind" {
		t.Errorf("relevant = %+v, %v", found, err)
	}
	if found, err := w.svc.Relevant(t.Context(), w.viewer, nil, ""); err != nil || len(found) != 0 {
		t.Errorf("an empty request found %+v, %v", found, err)
	}
}

func TestAnEntryFromAFileFollowsTheFile(t *testing.T) {
	w := newWorld(t)
	from := auth.Principal{Kind: auth.KindServiceAccount, ID: folders.ProvisioningPrincipalID, Name: "Provisioning", Role: auth.RoleAdmin}
	in := knowledge.Input{Kind: knowledge.KindLesson, Title: "Cache stampede", Body: "Warm it first.", Services: []string{"cache"}}
	raw, saved, err := w.svc.SaveFile(t.Context(), from, "ops/cache.md", in)
	if err != nil || !saved {
		t.Fatalf("saved = %v, %v", saved, err)
	}
	id, _ := db.ParseUUID(raw)
	if _, saved, err := w.svc.SaveFile(t.Context(), from, "ops/cache.md", in); err != nil || saved {
		t.Errorf("the same file saved again: %v, %v", saved, err)
	}
	entry, err := w.svc.Get(t.Context(), w.editor, id)
	if err != nil || entry.SourcePath != "ops/cache.md" || entry.ApprovedBy != "" || len(entry.AllowedActions) != 0 {
		t.Fatalf("entry = %+v, %v", entry, err)
	}
	if _, err := w.svc.Update(t.Context(), w.editor, id, 1, knowledge.Fields{Body: text("x")}); !errors.Is(err, knowledge.ErrProvisioned) {
		t.Errorf("update gave %v", err)
	}
	if err := w.svc.Delete(t.Context(), w.editor, id); !errors.Is(err, knowledge.ErrProvisioned) {
		t.Errorf("delete gave %v", err)
	}
	if err := w.svc.FileGone(t.Context(), from, raw); err != nil {
		t.Fatal(err)
	}
	if found, err := w.svc.Relevant(t.Context(), w.editor, []string{"cache"}, ""); err != nil || len(found) != 0 {
		t.Errorf("a run starts with an entry whose file is gone: %+v, %v", found, err)
	}
	if again, saved, err := w.svc.SaveFile(t.Context(), from, "ops/cache.md", in); err != nil || saved || again != raw {
		t.Errorf("the file came back as %s, %v, %v", again, saved, err)
	}
	if err := w.svc.FileGone(t.Context(), from, raw); err != nil {
		t.Fatal(err)
	}
	kept, err := w.svc.Update(t.Context(), w.editor, id, 1, knowledge.Fields{Body: text("Warm it twice.")})
	if err != nil || kept.SourcePath != "" || kept.SourceGone || kept.ApprovedBy != "Eda" {
		t.Errorf("kept = %+v, %v", kept, err)
	}
}

func TestAnInvalidEntryIsRefused(t *testing.T) {
	good := knowledge.Input{Kind: knowledge.KindLesson, Title: "T", Body: "B"}
	for name, change := range map[string]func(*knowledge.Input){
		"kind":     func(in *knowledge.Input) { in.Kind = "note" },
		"title":    func(in *knowledge.Input) { in.Title = strings.Repeat("a", 121) },
		"lines":    func(in *knowledge.Input) { in.Title = "a\nb" },
		"body":     func(in *knowledge.Input) { in.Body = strings.Repeat("a", 8001) },
		"no body":  func(in *knowledge.Input) { in.Body = " " },
		"services": func(in *knowledge.Input) { in.Services = strings.Split(strings.Repeat("a,", 11), ",") },
		"service":  func(in *knowledge.Input) { in.Services = []string{""} },
	} {
		in := good
		change(&in)
		var invalid *knowledge.InvalidError
		if _, err := knowledge.Clean(in); !errors.As(err, &invalid) {
			t.Errorf("%s: got %v", name, err)
		}
	}
}
