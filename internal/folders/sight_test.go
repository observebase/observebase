package folders

import (
	"context"
	"errors"
	"slices"
	"testing"

	"github.com/observebase/observebase/internal/auth"
)

func TestASightReadsWhoTheReaderIsAndWhichFoldersTheyMaySee(t *testing.T) {
	e := newEnv(t)
	ed := e.user("Ed", auth.RoleEditor)
	ada := e.user("Ada", auth.RoleAdmin)
	key := e.key("ci", auth.RoleEditor)
	for _, c := range []struct {
		who   auth.Principal
		kind  string
		admin bool
	}{{ed, "user", false}, {ada, "user", true}, {key, "service_account", false}} {
		reader, err := e.access.Sight(c.who).Reader(t.Context())
		if err != nil {
			t.Fatal(err)
		}
		if reader.Kind != c.kind || reader.ID != uuidOf(t, c.who.ID) || reader.Admin != c.admin || !slices.Contains(reader.Folders, e.general()) {
			t.Errorf("%s: reader = %+v", c.who.Name, reader)
		}
	}
	nobody := auth.Principal{Kind: auth.KindUser, ID: "nope", Name: "Nobody", Role: auth.RoleViewer}
	if reader, err := e.access.Sight(nobody).Reader(t.Context()); err != nil || reader.ID.Valid || reader.Admin {
		t.Errorf("a principal with no id = %+v, %v", reader, err)
	}
}

func TestASightReportsAFolderReadThatFails(t *testing.T) {
	e := newEnv(t)
	ed := e.user("Ed", auth.RoleEditor)
	gone, cancel := context.WithCancel(t.Context())
	cancel()
	if _, err := e.access.Sight(ed).Reader(gone); err == nil || errors.Is(err, ErrForbidden) {
		t.Errorf("a failed read = %v", err)
	}
}

func TestAnAudienceMakesASightOfItsReader(t *testing.T) {
	e := newEnv(t)
	ed := e.user("Ed", auth.RoleEditor)
	levels, err := e.access.Levels(t.Context(), ed)
	if err != nil {
		t.Fatal(err)
	}
	audience, err := AudienceOf(ed, levels)
	if err != nil {
		t.Fatal(err)
	}
	reader, err := audience.Sight().Reader(t.Context())
	if err != nil || reader.Kind != "user" || reader.ID != audience.ReaderID || !slices.Equal(reader.Folders, audience.Folders) {
		t.Errorf("reader = %+v, %v", reader, err)
	}
}
