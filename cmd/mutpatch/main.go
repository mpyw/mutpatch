// Command mutpatch seeds bugs, each a patch file, and requires a check to catch
// each one.
package main

import (
	"context"
	"os"
	"os/signal"
	"syscall"
)

func main() {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	code := runCommand(ctx, os.Args, os.Stdout, os.Stderr)
	stop()
	os.Exit(code)
}
