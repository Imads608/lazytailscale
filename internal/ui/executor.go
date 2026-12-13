package ui

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/Imads608/lazytailscale/internal/actions"
	"github.com/Imads608/lazytailscale/internal/elevate"
	"github.com/Imads608/lazytailscale/internal/run"
)

// Executor turns planned actions into running commands. It is the only place
// processes are started on the user's behalf.
type Executor struct {
	Bin    string // tailscale binary
	Runner run.Runner
	Elev   elevate.Elevator
	HTTP   *http.Client
	Dial   func(ctx context.Context, network, addr string) (net.Conn, error)
	// Launch starts a detached process without waiting for it; nil uses a
	// real detached child with stdio pointed at /dev/null.
	Launch  func(argv []string) error
	Timeout time.Duration // for background commands; zero means 30s
}

// resultMsg reports a finished action.
type resultMsg struct {
	action         actions.Action
	stdout, stderr []byte
	err            error
	note           string // human summary for actions without useful output
}

// needsAuthMsg asks the model to prompt for credentials (inline when supported,
// otherwise handing over the terminal).
type needsAuthMsg struct {
	action   actions.Action
	terminal bool // force terminal handoff even if inline is supported
}

// authRetryMsg asks the inline password prompt to show an error and retry.
type authRetryMsg struct {
	action actions.Action
	err    string
}

func (x *Executor) argv(a actions.Action) []string {
	argv := append([]string(nil), a.Argv...)
	if len(argv) > 0 && argv[0] == actions.Tailscale && x.Bin != "" {
		argv[0] = x.Bin
	}
	return argv
}

// Describe returns the exact command a plan will run and the privilege it uses.
func (x *Executor) Describe(a actions.Action) (command, runsAs string) {
	switch a.Mode {
	case actions.Elevated:
		command = x.Elev.Display(a.Op)
		if a.StdinFile != "" {
			command += " < " + run.Quote([]string{a.StdinFile})
		}
		if a.StdoutFile != "" {
			command += " > " + run.Quote([]string{a.StdoutFile})
		}
		return command, x.Elev.RunsAs()
	case actions.Copy:
		return "copy " + a.Text + " (OSC 52 clipboard)", "your terminal"
	case actions.Probe:
		if a.URL != "" {
			return "GET " + a.URL, "you"
		}
		return "TCP connect " + a.Addr, "you"
	default:
		return run.Quote(x.argv(a)), "you"
	}
}

// Start begins an action and returns the command that will report its result.
func (x *Executor) Start(a actions.Action) tea.Cmd {
	switch a.Mode {
	case actions.Terminal:
		argv := x.argv(a)
		return tea.ExecProcess(exec.Command(argv[0], argv[1:]...), func(err error) tea.Msg {
			return resultMsg{action: a, err: err}
		})
	case actions.Elevated:
		if !a.Op.Valid() {
			return result(resultMsg{action: a, err: errors.New("refusing to elevate an unrecognized operation")})
		}
		q, ok := x.Elev.Quiet(a.Op)
		if !ok {
			return x.Interactive(a)
		}
		return func() tea.Msg {
			ctx, cancel := x.context(a)
			defer cancel()
			stdin, err := openStdin(a)
			if err != nil {
				return resultMsg{action: a, err: err}
			}
			if stdin != nil {
				defer stdin.Close()
				q.Stdin = stdin
			}
			stdout, err := openStdout(a)
			if err != nil {
				return resultMsg{action: a, err: err}
			}
			if stdout != nil {
				q.Stdout = stdout.f
			}
			out, errOut, err := x.Runner.Run(ctx, q)
			if err != nil {
				if stdout != nil {
					out = stdout.discard()
				}
				if elevate.NeedsAuth(errOut) {
					if x.Elev.CanPromptInline() {
						return needsAuthMsg{action: a}
					}
					if _, canPrompt := x.Elev.Interactive(a.Op); canPrompt {
						return needsAuthMsg{action: a, terminal: true}
					}
				}
				return resultMsg{action: a, stdout: out, stderr: errOut, err: err}
			}
			if stdout != nil {
				finalPath, err := stdout.commit()
				if err != nil {
					return resultMsg{action: a, stderr: errOut, err: err}
				}
				return resultMsg{action: a, stderr: errOut, note: "saved to " + finalPath}
			}
			return resultMsg{action: a, stdout: out, stderr: errOut, err: err}
		}
	case actions.Copy:
		return tea.Batch(tea.SetClipboard(a.Text), result(resultMsg{action: a, note: "copied " + a.Text}))
	case actions.Probe:
		return func() tea.Msg { return x.probe(a) }
	case actions.Launch:
		argv := x.argv(a)
		return func() tea.Msg {
			launch := x.Launch
			if launch == nil {
				launch = startDetached
			}
			if err := launch(argv); err != nil {
				return resultMsg{action: a, err: err}
			}
			return resultMsg{action: a, note: "opened " + argv[len(argv)-1]}
		}
	default:
		argv := x.argv(a)
		return func() tea.Msg {
			ctx, cancel := x.context(a)
			defer cancel()
			out, errOut, err := x.Runner.Run(ctx, run.Command{Name: argv[0], Args: argv[1:]})
			return resultMsg{action: a, stdout: out, stderr: errOut, err: err}
		}
	}
}

// StartWithPassword runs an elevated action using a password entered in the
// TUI. The password buffer is cleared as soon as the command finishes.
func (x *Executor) StartWithPassword(a actions.Action, password []byte) tea.Cmd {
	if !a.Op.Valid() {
		clear(password)
		return result(resultMsg{action: a, err: errors.New("refusing to elevate an unrecognized operation")})
	}
	return func() tea.Msg {
		pwLine := make([]byte, len(password)+1)
		copy(pwLine, password)
		pwLine[len(password)] = '\n'
		clear(password)
		defer clear(pwLine)

		ctx, cancel := x.context(a)
		defer cancel()

		// Ops that do not stream a file on stdin pass the password directly to
		// `sudo -S`, so they work even when sudo credential caching is disabled.
		if a.StdinFile == "" {
			c, ok := x.Elev.WithStdinPassword(a.Op)
			if !ok {
				return needsAuthMsg{action: a, terminal: true}
			}
			c.Stdin = bytes.NewReader(pwLine)
			stdout, err := openStdout(a)
			if err != nil {
				return resultMsg{action: a, err: err}
			}
			if stdout != nil {
				c.Stdout = stdout.f
			}
			out, errOut, err := x.Runner.Run(ctx, c)
			if err != nil {
				if stdout != nil {
					out = stdout.discard()
				}
				if elevate.WrongPassword(errOut) {
					return authRetryMsg{action: a, err: "incorrect password — try again"}
				}
				return resultMsg{action: a, stdout: out, stderr: errOut, err: err}
			}
			if stdout != nil {
				finalPath, err := stdout.commit()
				if err != nil {
					return resultMsg{action: a, stderr: errOut, err: err}
				}
				return resultMsg{action: a, stderr: errOut, note: "saved to " + finalPath}
			}
			return resultMsg{action: a, stdout: out, stderr: errOut, err: err}
		}

		// When stdin carries a file (Taildrop send), validate the password via
		// `sudo -v -S` first, then run the allowlisted op with `sudo -n`.
		v, ok := x.Elev.ValidateStdin()
		if !ok {
			return needsAuthMsg{action: a, terminal: true}
		}
		v.Stdin = bytes.NewReader(pwLine)
		out, errOut, err := x.Runner.Run(ctx, v)
		if err != nil {
			if elevate.WrongPassword(errOut) {
				return authRetryMsg{action: a, err: "incorrect password — try again"}
			}
			return resultMsg{action: a, stdout: out, stderr: errOut, err: err}
		}

		q, ok := x.Elev.Quiet(a.Op)
		if !ok {
			return needsAuthMsg{action: a, terminal: true}
		}
		stdin, err := openStdin(a)
		if err != nil {
			return resultMsg{action: a, err: err}
		}
		defer stdin.Close()
		q.Stdin = stdin
		out, errOut, err = x.Runner.Run(ctx, q)
		if err != nil && elevate.NeedsAuth(errOut) {
			if _, canPrompt := x.Elev.Interactive(a.Op); canPrompt {
				return needsAuthMsg{action: a, terminal: true}
			}
		}
		return resultMsg{action: a, stdout: out, stderr: errOut, err: err}
	}
}

// Interactive runs an elevated action with the terminal handed over, so that
// sudo, doas or pkexec can prompt for credentials.
func (x *Executor) Interactive(a actions.Action) tea.Cmd {
	ic, ok := x.Elev.Interactive(a.Op)
	if !ok {
		return result(resultMsg{action: a, err: fmt.Errorf("elevation method %q cannot prompt for credentials", x.Elev.Method)})
	}
	stdin, err := openStdin(a)
	if err != nil {
		return result(resultMsg{action: a, err: err})
	}
	stdout, err := openStdout(a)
	if err != nil {
		if stdin != nil {
			stdin.Close()
		}
		return result(resultMsg{action: a, err: err})
	}
	cmd := ic.Exec(context.Background())
	if stdin != nil {
		cmd.Stdin = stdin
	}
	var out, errOut bytes.Buffer
	if stdout != nil {
		cmd.Stdout = stdout.f
	} else {
		cmd.Stdout = &out
	}
	cmd.Stderr = &errOut
	return tea.ExecProcess(cmd, func(err error) tea.Msg {
		if stdin != nil {
			stdin.Close()
		}
		if err != nil {
			errBody := out.Bytes()
			if stdout != nil {
				errBody = stdout.discard()
			}
			err = &run.Error{Command: ic, Stderr: errOut.String(), Err: err}
			return resultMsg{action: a, stdout: errBody, stderr: errOut.Bytes(), err: err}
		}
		if stdout != nil {
			finalPath, err := stdout.commit()
			if err != nil {
				return resultMsg{action: a, stderr: errOut.Bytes(), err: err}
			}
			return resultMsg{action: a, stderr: errOut.Bytes(), note: "saved to " + finalPath}
		}
		return resultMsg{action: a, stdout: out.Bytes(), stderr: errOut.Bytes(), err: err}
	})
}

func (x *Executor) probe(a actions.Action) resultMsg {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	if a.URL == "" {
		dial := x.Dial
		if dial == nil {
			dial = (&net.Dialer{}).DialContext
		}
		conn, err := dial(ctx, "tcp", a.Addr)
		if err != nil {
			return resultMsg{action: a, err: err}
		}
		conn.Close()
		return resultMsg{action: a, note: "connected to " + a.Addr}
	}
	client := x.HTTP
	if client == nil {
		client = http.DefaultClient
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, a.URL, nil)
	if err != nil {
		return resultMsg{action: a, err: err}
	}
	start := time.Now()
	resp, err := client.Do(req)
	if err != nil {
		return resultMsg{action: a, err: err}
	}
	resp.Body.Close()
	note := fmt.Sprintf("%s → %s in %s", a.URL, resp.Status, time.Since(start).Round(time.Millisecond))
	if resp.StatusCode >= 500 {
		return resultMsg{action: a, err: errors.New(note)}
	}
	return resultMsg{action: a, note: note}
}

// openStdin opens the action's input file as the current user.
func openStdin(a actions.Action) (*os.File, error) {
	if a.StdinFile == "" {
		return nil, nil
	}
	f, err := os.Open(a.StdinFile)
	if err != nil {
		return nil, fmt.Errorf("cannot read %s: %w", a.StdinFile, err)
	}
	return f, nil
}

type stagingFile struct {
	f      *os.File
	tmp    string
	target string
	closed bool
}

// openStdout opens a temporary file in the destination folder as the current
// user so stdout is streamed directly to disk and published atomically on success.
func openStdout(a actions.Action) (*stagingFile, error) {
	if a.StdoutFile == "" {
		return nil, nil
	}
	dir := filepath.Dir(a.StdoutFile)
	f, err := os.CreateTemp(dir, ".lazytailscale-recv-*")
	if err != nil {
		return nil, fmt.Errorf("cannot write to %s: %w", dir, err)
	}
	return &stagingFile{f: f, tmp: f.Name(), target: a.StdoutFile}, nil
}

func (s *stagingFile) discard() []byte {
	var snippet []byte
	if !s.closed {
		if _, err := s.f.Seek(0, io.SeekStart); err == nil {
			snippet, _ = io.ReadAll(io.LimitReader(s.f, 512))
		}
		_ = s.f.Close()
		s.closed = true
	}
	_ = os.Remove(s.tmp)
	return snippet
}

func (s *stagingFile) commit() (string, error) {
	if !s.closed {
		err := s.f.Close()
		s.closed = true
		if err != nil {
			_ = os.Remove(s.tmp)
			return "", fmt.Errorf("cannot finish writing %s: %w", s.target, err)
		}
	}
	dir, base := filepath.Dir(s.target), filepath.Base(s.target)
	dest := s.target
	for i := 0; i < 8; i++ {
		err := os.Link(s.tmp, dest)
		if err == nil {
			_ = os.Remove(s.tmp)
			return dest, nil
		}
		if errors.Is(err, os.ErrExist) {
			next, _, uerr := actions.UniqueDestPath(dir, base)
			if uerr != nil {
				_ = os.Remove(s.tmp)
				return "", uerr
			}
			dest = next
			continue
		}
		// Fallback for filesystems that do not support hard links.
		if _, serr := os.Lstat(dest); !errors.Is(serr, os.ErrNotExist) {
			next, _, uerr := actions.UniqueDestPath(dir, base)
			if uerr != nil {
				_ = os.Remove(s.tmp)
				return "", uerr
			}
			dest = next
		}
		if rerr := os.Rename(s.tmp, dest); rerr != nil {
			_ = os.Remove(s.tmp)
			return "", fmt.Errorf("cannot save %s: %w", dest, rerr)
		}
		return dest, nil
	}
	_ = os.Remove(s.tmp)
	return "", fmt.Errorf("cannot find an unused filename for %s", s.target)
}

// context bounds an action by the executor timeout unless it is Long.
func (x *Executor) context(a actions.Action) (context.Context, context.CancelFunc) {
	if a.Long {
		return context.WithCancel(context.Background())
	}
	return context.WithTimeout(context.Background(), x.timeout())
}

// startDetached starts argv in its own session with stdio on /dev/null and
// reaps it in the background, so a foreground browser cannot block anything.
func startDetached(argv []string) error {
	cmd := exec.Command(argv[0], argv[1:]...)
	detach(cmd)
	if err := cmd.Start(); err != nil {
		return err
	}
	go cmd.Wait()
	return nil
}

func (x *Executor) timeout() time.Duration {
	if x.Timeout > 0 {
		return x.Timeout
	}
	return 30 * time.Second
}

func result(m resultMsg) tea.Cmd { return func() tea.Msg { return m } }
