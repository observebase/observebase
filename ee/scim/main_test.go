package scim

import (
	"os"
	"testing"

	"github.com/observebase/observebase/pkg/extension/extensiontest"
)

func TestMain(m *testing.M) { os.Exit(extensiontest.Main(m)) }
