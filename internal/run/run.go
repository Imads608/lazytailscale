// Package run is the seam between lazytailscale and the processes it starts.
package run

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"strings"
	"time"
)

// Command is a process invocation. Args never pass through a shell.
type Command struct {
	Name string
	Args []string
	// Env entries are appended to the current environment.
	Env []string
	// Stdin, when set, is streamed to the process.
	Stdin io.Reader
	// Stdout, when set, receives the process's stdout directly instead of buffering it.
	Stdout io.Writer
}

// String renders the command for display, quoting arguments that need it.
func (c Command) String() string {
	return Quote(append([]string{c.Name}, c.Args...))
}

// Runner executes a command to completion and captures its output.
type Runner interface {
	Run(ctx context.Context, c Command) (stdout, stderr []byte, err error)
}

// OS runs commands as real child processes.
type OS struct{}

func (OS) Run(ctx context.Context, c Command) ([]byte, []byte, error) {
	cmd := c.Exec(ctx)
	var out, errOut bytes.Buffer
	if c.Stdout != nil {
		cmd.Stdout = c.Stdout
	} else {
		cmd.Stdout = &out
	}
	cmd.Stderr = &errOut
	err := cmd.Run()
	if err != nil {
		err = &Error{Command: c, Stderr: errOut.String(), Err: err}
	}
	return out.Bytes(), errOut.Bytes(), err
}

// WaitDelay bounds how long Wait keeps reading output after the process has
// exited or been killed, so a grandchild holding the pipes cannot hang it.
const WaitDelay = 2 * time.Second

// Exec builds an *exec.Cmd without starting it. Stdout and stderr are left
// unset; stdin is set only when Command.Stdin is.
func (c Command) Exec(ctx context.Context) *exec.Cmd {
	cmd := exec.CommandContext(ctx, c.Name, c.Args...)
	if len(c.Env) > 0 {
		cmd.Env = append(os.Environ(), c.Env...)
	}
	if c.Stdin != nil {
		cmd.Stdin = c.Stdin
	}
	cmd.WaitDelay = WaitDelay
	return cmd
}

// Error reports a failed command together with the first line of its stderr.
type Error struct {
	Command Command
	Stderr  string
	Err     error
}

func (e *Error) Error() string {
	if line := FirstLine(e.Stderr); line != "" {
		return line
	}
	var exit *exec.ExitError
	if errors.As(e.Err, &exit) {
		return fmt.Sprintf("%s exited with status %d", e.Command.Name, exit.ExitCode())
	}
	return e.Err.Error()
}

func (e *Error) Unwrap() error { return e.Err }

// FirstLine returns the first non-empty trimmed line of s.
func FirstLine(s string) string {
	for _, l := range strings.Split(s, "\n") {
		if l = strings.TrimSpace(l); l != "" {
			return l
		}
	}
	return ""
}

// Quote joins argv for display using POSIX shell quoting where needed.
func Quote(argv []string) string {
	parts := make([]string, len(argv))
	for i, a := range argv {
		parts[i] = quoteArg(a)
	}
	return strings.Join(parts, " ")
}

func quoteArg(a string) string {
	if a == "" {
		return "''"
	}
	if strings.IndexFunc(a, func(r rune) bool {
		return !(r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || strings.ContainsRune("@%+=:,./_-", r))
	}) < 0 {
		return a
	}
	return "'" + strings.ReplaceAll(a, "'", `'\''`) + "'"
}
