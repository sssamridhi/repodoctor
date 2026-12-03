// Command repodoctor analyzes a repository and reports on its health.
package main

import (
	"context"
	"os"
	"os/signal"

	"github.com/sssamridhi/repodoctor/internal/cli"
)

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	code := cli.Execute(ctx, os.Args[1:], os.Stdout, os.Stderr)
	stop()
	os.Exit(code)
}
