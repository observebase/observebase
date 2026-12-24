package apitest_test

import (
	"testing"

	"github.com/observebase/observebase/api/apitest"
)

func TestTheDocumentIsLoadedOnceAndShared(t *testing.T) {
	t.Parallel()
	if second, err := apitest.Document(t.Context()); err != nil || apitest.Load(t) != second {
		t.Fatalf("Document loaded the contract twice or failed: %v", err)
	}
}
