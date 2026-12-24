package server

import (
	"context"
	"fmt"
	"log/slog"
	"os"
	_ "time/tzdata"

	"github.com/observebase/observebase/internal/app"
	"github.com/observebase/observebase/pkg/extension"
)

func Main(version, commit string, set extension.Set) {
	if len(os.Args) > 1 && os.Args[1] == "healthcheck" {
		os.Exit(app.Healthcheck(os.LookupEnv))
	}
	if len(os.Args) > 1 && os.Args[1] == "sign-in-link" {
		os.Exit(app.SignInLink(context.Background(), os.Args[2:], os.LookupEnv, os.Stdout, os.Stderr))
	}
	if len(os.Args) > 1 && os.Args[1] == "--version" {
		fmt.Println(version + " (" + commit + ")")
		return
	}
	app.Version, app.Commit = version, commit
	if len(os.Args) > 1 && os.Args[1] == "diagnostics" {
		os.Exit(app.Diagnostics(context.Background(), set, os.Args[2:], os.Environ(), os.Stdout, os.Stderr))
	}
	if err := app.Run(context.Background(), set); err != nil {
		slog.Error("server exiting", app.ExitAttrs(err)...)
		os.Exit(1)
	}
}
