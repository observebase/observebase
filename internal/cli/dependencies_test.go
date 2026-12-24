package cli

import (
	"os/exec"
	"strings"
	"testing"
)

func TestTheCLILinksNoServerCode(t *testing.T) {
	t.Parallel()
	const program = "github.com/observebase/observebase/cmd/observebase"
	out, err := exec.CommandContext(t.Context(), "go", "list", "-deps", program).Output()
	if err != nil {
		t.Fatal(err)
	}
	linked := strings.Fields(string(out))
	if len(linked) == 0 || linked[len(linked)-1] != program {
		t.Fatalf("go list -deps did not end in %s: %d packages", program, len(linked))
	}
	for _, pkg := range linked {
		for _, server := range []string{
			"github.com/gin-gonic/gin",
			"github.com/jackc/pgx",
			"github.com/pressly/goose",
			"github.com/observebase/observebase/internal/db",
		} {
			if pkg == server || strings.HasPrefix(pkg, server+"/") {
				t.Errorf("the CLI links %s; take what it needs from a package that does not import it", pkg)
			}
		}
	}
}
