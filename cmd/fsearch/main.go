// Command fsearch is a fast recursive file content searcher.
package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/signal"
)

// Exit codes follow grep, so fsearch works in shell conditions.
const (
	exitMatch       = 0
	exitNoMatch     = 1
	exitError       = 2
	exitInterrupted = 130 // 128 + SIGINT
)

func main() {
	os.Exit(execute())
}

func execute() int {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()
	return exitCode(newRootCmd().ExecuteContext(ctx), os.Stderr)
}

// exitCode maps the result of a command to an exit code and prints real errors.
func exitCode(err error, stderr io.Writer) int {
	switch {
	case err == nil:
		return exitMatch
	case errors.Is(err, errNoMatch):
		return exitNoMatch
	case errors.Is(err, context.Canceled):
		return exitInterrupted
	default:
		fmt.Fprintf(stderr, "fsearch: %v\n", err)
		return exitError
	}
}
