package main

import (
	"github.com/observebase/observebase/pkg/extension"
	"github.com/observebase/observebase/pkg/server"
)

var (
	version = "dev"
	commit  = "unknown"
)

func main() {
	server.Main(version, commit, extension.Set{})
}
