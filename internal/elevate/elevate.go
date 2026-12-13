// Package elevate runs allowlisted ops with root privileges. lazytailscale
// never asks to become a Tailscale operator: each privileged op is elevated
// individually, first without prompting, then with an interactive prompt.
package elevate

import (
	"fmt"
	"strings"

	"github.com/Imads608/lazytailscale/internal/ops"
	"github.com/Imads608/lazytailscale/internal/run"
)

type Method string

const (
	Sudo   Method = "sudo"
	Doas   Method = "doas"
	Pkexec Method = "pkexec"
	// None runs ops directly, for users who already have Tailscale operator rights.
	None Method = "none"
)

func ParseMethod(s string) (Method, error) {
	switch m := Method(strings.ToLower(strings.TrimSpace(s))); m {
	case Sudo, Doas, Pkexec, None:
		return m, nil
	case "":
		return Sudo, nil
	default:
		return "", fmt.Errorf("unknown elevation method %q (want sudo, doas, pkexec or none)", s)
	}
}

// Elevator builds privileged commands for one method.
type Elevator struct {
	Method Method
	Bin    string // absolute path to the tailscale binary
}

func (e Elevator) argv(op ops.Op) []string { return append([]string{e.Bin}, op.Args()...) }

// Quiet returns a command that never prompts. ok is false when the method can
// only run interactively.
func (e Elevator) Quiet(op ops.Op) (c run.Command, ok bool) {
	c = run.Command{Env: []string{"LC_ALL=C"}}
	switch e.Method {
	case Sudo:
		c.Name, c.Args = "sudo", append([]string{"-n", "--"}, e.argv(op)...)
	case Doas:
		c.Name, c.Args = "doas", append([]string{"-n"}, e.argv(op)...)
	case None:
		c.Name, c.Args, c.Env = e.Bin, op.Args(), nil
	default:
		return run.Command{}, false
	}
	return c, true
}

// Interactive returns a command that may prompt for credentials on the
// terminal. ok is false when the method never prompts.
func (e Elevator) Interactive(op ops.Op) (c run.Command, ok bool) {
	switch e.Method {
	case Sudo:
		prompt := fmt.Sprintf("lazytailscale: password for %%p to run '%s': ", strings.ReplaceAll(op.String(), "%", "%%"))
		return run.Command{Name: "sudo", Args: append([]string{"-p", prompt, "--"}, e.argv(op)...)}, true
	case Doas:
		return run.Command{Name: "doas", Args: e.argv(op)}, true
	case Pkexec:
		return run.Command{Name: "pkexec", Args: e.argv(op)}, true
	default:
		return run.Command{}, false
	}
}

// CanPromptInline reports whether this method supports reading a password from
// stdin inside the TUI instead of handing over the terminal.
func (e Elevator) CanPromptInline() bool { return e.Method == Sudo }

// WithStdinPassword returns a command that reads the password from stdin and
// runs op directly (for ops that do not also stream a file on stdin).
func (e Elevator) WithStdinPassword(op ops.Op) (run.Command, bool) {
	if e.Method != Sudo {
		return run.Command{}, false
	}
	return run.Command{
		Name: "sudo",
		Args: append([]string{"-S", "-p", "", "--"}, e.argv(op)...),
		Env:  []string{"LC_ALL=C"},
	}, true
}

// ValidateStdin returns a command that validates credentials from stdin and
// caches the sudo timestamp for this TTY (used before ops that need stdin for a file).
func (e Elevator) ValidateStdin() (run.Command, bool) {
	if e.Method != Sudo {
		return run.Command{}, false
	}
	return run.Command{
		Name: "sudo",
		Args: []string{"-v", "-S", "-p", ""},
		Env:  []string{"LC_ALL=C"},
	}, true
}

// Display is the command shown in plans, e.g. "sudo /usr/bin/tailscale down".
func (e Elevator) Display(op ops.Op) string {
	argv := e.argv(op)
	if e.Method != None {
		argv = append([]string{string(e.Method)}, argv...)
	}
	return run.Quote(argv)
}

// RunsAs describes the privilege a plan will use.
func (e Elevator) RunsAs() string {
	if e.Method == None {
		return "you (requires Tailscale operator rights)"
	}
	return "root via " + string(e.Method)
}

var authFailures = []string{
	"a password is required",
	"a terminal is required",
	"must have a tty",
	"askpass",
	"authorization required",
	"authentication required",
}

// NeedsAuth reports whether a quiet attempt failed only for lack of credentials.
func NeedsAuth(stderr []byte) bool {
	s := strings.ToLower(string(stderr))
	for _, f := range authFailures {
		if strings.Contains(s, f) {
			return true
		}
	}
	return false
}

var wrongPasswordMessages = []string{
	"sorry, try again",
	"incorrect password",
	"no password was provided",
	"authentication failure",
}

// WrongPassword reports whether an inline password attempt failed due to a
// rejected or empty password.
func WrongPassword(stderr []byte) bool {
	s := strings.ToLower(string(stderr))
	for _, f := range wrongPasswordMessages {
		if strings.Contains(s, f) {
			return true
		}
	}
	return false
}
