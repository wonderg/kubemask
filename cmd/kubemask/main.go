// Command kubemask helps you troubleshoot Kubernetes with AI while keeping production YAML local.
package main

import (
	"context"
	"fmt"
	"os"
	"os/signal"

	"github.com/wonderg/kubemask/internal/cli"
)

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()
	if err := cli.New().ExecuteContext(ctx); err != nil {
		fmt.Fprintln(os.Stderr, "kubemask:", err)
		os.Exit(1)
	}
}
