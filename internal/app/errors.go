package app

import (
	"fmt"
	"os"
	"syscall"
)

type InterruptedError struct {
	Signal os.Signal
}

func (e *InterruptedError) Error() string {
	return fmt.Sprintf("interrupted by %s", signalName(e.Signal))
}

// ExitCode follows the shell convention of 128 + signal number
func (e *InterruptedError) ExitCode() int {
	if sig, ok := e.Signal.(syscall.Signal); ok {
		return 128 + int(sig)
	}
	return 1
}

func signalName(sig os.Signal) string {
	switch sig {
	case syscall.SIGINT:
		return "SIGINT"
	case syscall.SIGTERM:
		return "SIGTERM"
	default:
		return sig.String()
	}
}

type ReportedError struct {
	Command string
	Err     error
	Count   int
}

// Reported wraps errors that have already been logged, for a command to
// return. It returns nil when err is nil.
func Reported(command string, err error) error {
	if err == nil {
		return nil
	}
	return &ReportedError{Command: command, Err: err, Count: len(flattenErrors(err))}
}

func (e *ReportedError) Error() string {
	noun := "errors"
	if e.Count == 1 {
		noun = "error"
	}
	return fmt.Sprintf("%s finished with %d %s", e.Command, e.Count, noun)
}

func (e *ReportedError) Unwrap() error { return e.Err }

func flattenErrors(err error) []error {
	if err == nil {
		return nil
	}
	joined, ok := err.(interface{ Unwrap() []error })
	if !ok {
		return []error{err}
	}
	var out []error
	for _, e := range joined.Unwrap() {
		out = append(out, flattenErrors(e)...)
	}
	return out
}
