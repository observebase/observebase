package main

import (
	"context"
	"os"

	"github.com/observebase/observebase/ee/audit"
	"github.com/observebase/observebase/ee/edition"
	"github.com/observebase/observebase/pkg/server"
)

var (
	version = "dev"
	commit  = "unknown"
)

func main() {
	if len(os.Args) > 1 && os.Args[1] == "audit" {
		os.Exit(audit.Command(context.Background(), os.Args[2:], os.LookupEnv, os.Stdout, os.Stderr))
	}
	server.Main(version, commit, edition.Set())
}
