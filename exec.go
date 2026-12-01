package main

import (
	"errors"
	"fmt"
	"os"
	"os/exec"
	"strings"
)

// output runs a command in dir (the current directory if empty) and returns
// its trimmed stdout. On failure the error carries the command's stderr.
func output(dir, name string, args ...string) (string, error) {
	cmd := exec.Command(name, args...)
	cmd.Dir = dir
	out, err := cmd.Output()
	if err != nil {
		var exitErr *exec.ExitError
		if errors.As(err, &exitErr) && len(exitErr.Stderr) > 0 {
			return "", fmt.Errorf("%s: %s", name, strings.TrimSpace(string(exitErr.Stderr)))
		}
		return "", fmt.Errorf("%s: %w", name, err)
	}
	return strings.TrimSpace(string(out)), nil
}

// visible runs a command in dir with its output on stderr, keeping graft's
// stdout for the worktree path.
func visible(dir, name string, args ...string) error {
	cmd := exec.Command(name, args...)
	cmd.Dir = dir
	cmd.Stdout = os.Stderr
	cmd.Stderr = os.Stderr
	if err := cmd.Run(); err != nil {
		err = fmt.Errorf("%s %s: %w", name, args[0], err)
		var exitErr *exec.ExitError
		if errors.As(err, &exitErr) {
			return reportedError{err}
		}
		return err
	}
	return nil
}

// reportedError is a failure the command already explained on stderr, so
// graft exits without repeating it.
type reportedError struct{ err error }

func (e reportedError) Error() string { return e.err.Error() }
func (e reportedError) Unwrap() error { return e.err }

func warn(format string, a ...any) {
	fmt.Fprintf(os.Stderr, "graft: "+format+"\n", a...)
}
