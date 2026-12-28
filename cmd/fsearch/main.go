// Command fsearch is a fast recursive file content searcher.
package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/signal"
	"time"
)

// Exit codes follow grep, so fsearch works in shell conditions.
const (
	exitMatch       = 0
	exitNoMatch     = 1
	exitError       = 2
	exitInterrupted = 130 // 128 + SIGINT
)

// interruptGrace is how long Ctrl+C waits for the search to stop by itself.
const interruptGrace = 200 * time.Millisecond

func main() {
	os.Exit(execute())
}

func execute() int {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt)
	defer stop()

	done := make(chan int, 1)
	go func() { done <- exitCode(newRootCmd().ExecuteContext(ctx), os.Stderr) }()

	select {
	case code := <-done:
		return code
	case <-ctx.Done():
	}
	// Reading from an idle pipe or writing to a paused pager can block forever,
	// and canceling the context does not interrupt that. Do not wait for it.
	select {
	case code := <-done:
		return code
	case <-time.After(interruptGrace):
		return exitInterrupted
	}
}

// exitCode maps the result of a command to an exit code and prints real errors.
func exitCode(err error, stderr io.Writer) int {
	switch {
	case err == nil:
		return exitMatch
	case errors.Is(err, errNoMatch):
		return exitNoMatch
	case errors.Is(err, errSkipped):
		return exitError // a warning was printed for each path
	case errors.Is(err, context.Canceled):
		return exitInterrupted
	default:
		fmt.Fprintf(stderr, "fsearch: %v\n", err)
		return exitError
	}
}
