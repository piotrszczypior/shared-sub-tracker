package main

import (
	"context"
	"os"
	"time"

	"shared-sub-tracker/internal/cli"
)

func main() {
	os.Exit(cli.Run(context.Background(), os.Args[1:], os.Stdout, os.Stderr, time.Now, nil))
}
