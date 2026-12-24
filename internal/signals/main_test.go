package signals

import (
	"os"
	"testing"

	"github.com/observebase/observebase/internal/db/dbtest"
)

func TestMain(m *testing.M) { os.Exit(dbtest.MainOnDemand(m)) }
