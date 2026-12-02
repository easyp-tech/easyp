package api

import (
	"errors"

	"github.com/urfave/cli/v2"
)

const (
	// ExitCodeOK indicates that the command completed without errors or findings.
	ExitCodeOK = 0
	// ExitCodeFindings indicates that a check or inspection command succeeded
	// operationally and reported one or more findings or diagnostics.
	ExitCodeFindings = 1
	// ExitCodeError indicates an operational, configuration, usage, or runtime error.
	ExitCodeError = 2
	// ExitCodeInterrupted indicates termination due to SIGINT or SIGTERM.
	ExitCodeInterrupted = 130
)

// ErrHasLsFilesIssue indicates that ls-files reported collected parse or import
// diagnostics in its output.
var ErrHasLsFilesIssue = errors.New("has ls-files issue")

var _ cli.ExitCoder = (*ExitError)(nil)

// ExitError carries an explicit process exit code without calling os.Exit
// inside command handlers. When Silent is true, the command already wrote its
// report or structured log, so main must not print Err again.
type ExitError struct {
	Code   int
	Err    error
	Silent bool
}

// Error implements error.
func (e *ExitError) Error() string {
	if e == nil || e.Err == nil {
		return ""
	}
	return e.Err.Error()
}

// Unwrap returns the wrapped underlying error for errors.Is and errors.As.
func (e *ExitError) Unwrap() error {
	if e == nil {
		return nil
	}
	return e.Err
}

// ExitCode implements cli.ExitCoder.
func (e *ExitError) ExitCode() int {
	if e == nil {
		return ExitCodeOK
	}
	return e.Code
}

func findingsExit(err error) error {
	return &ExitError{
		Code:   ExitCodeFindings,
		Err:    err,
		Silent: true,
	}
}

func loggedExit(code int, err error) error {
	return &ExitError{
		Code:   code,
		Err:    err,
		Silent: true,
	}
}
