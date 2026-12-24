package main

import (
	"context"
	"fmt"
	"os"
	"os/signal"
	"time"

	"github.com/observebase/observebase/ee/licensing"
)

func main() {
	os.Exit(start())
}

func start() int {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()
	trust, err := licensing.Shipped()
	if err == nil {
		err = issuer{trust: trust, now: time.Now, out: os.Stdout, aws: runAWS}.run(ctx, os.Args[1:])
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, "observebase-license:", err)
		return 1
	}
	return 0
}
