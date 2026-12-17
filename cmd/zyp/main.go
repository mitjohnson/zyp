package main

import (
	"errors"
	"fmt"
	"os"

	"zyp/internal/app"
	"zyp/internal/cli"
)

func main() {
	if err := cli.Execute(); err != nil {
		fmt.Fprintln(os.Stderr, "zyp:", err)
		os.Exit(exitCode(err))
	}
}

func exitCode(err error) int {
	if interrupted, ok := errors.AsType[*app.InterruptedError](err); ok {
		return interrupted.ExitCode()
	}
	return 1
}
