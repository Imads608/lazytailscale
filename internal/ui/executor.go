package ui

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"os/exec"
	"time"

	tea "charm.land/bubbletea/v2"

	"github.com/Imads608/lazytailscale/internal/actions"
	"github.com/Imads608/lazytailscale/internal/elevate"
	"github.com/Imads608/lazytailscale/internal/run"
)

// Executor turns planned actions into running commands. It is the only place
// processes are started on the user's behalf.
type Executor struct {
	Bin     string // tailscale binary
	Runner  run.Runner
	Elev    elevate.Elevator
	HTTP    *http.Client
	Dial    func(ctx context.Context, network, addr string) (net.Conn, error)
	Timeout time.Duration // for background commands; zero means 30s
}

// resultMsg reports a finished action.
type resultMsg struct {
	action         actions.Action
	stdout, stderr []byte
	err            error
	note           string // human summary for actions without useful output
}

// needsAuthMsg asks the model to retry an elevated action interactively.
type needsAuthMsg struct{ action actions.Action }

func (x *Executor) argv(a actions.Action) []string {
	argv := append([]string(nil), a.Argv...)
	if len(argv) > 0 && argv[0] == actions.Tailscale {
		argv[0] = x.Bin
	}
	return argv
}

// Describe returns the exact command a plan will run and the privilege it uses.
func (x *Executor) Describe(a actions.Action) (command, runsAs string) {
	switch a.Mode {
	case actions.Elevated:
		return x.Elev.Display(a.Op), x.Elev.RunsAs()
	case actions.Copy:
		return "copy " + a.Text + " (OSC 52 clipboard)", "your terminal"
	case actions.Probe:
		if a.URL != "" {
			return "GET " + a.URL, "you"
		}
		return "TCP connect " + a.Addr, "you"
	default:
		return run.Quote(a.Argv), "you"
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
			ctx, cancel := context.WithTimeout(context.Background(), x.timeout())
			defer cancel()
			out, errOut, err := x.Runner.Run(ctx, q)
			if err != nil && elevate.NeedsAuth(errOut) {
				if _, canPrompt := x.Elev.Interactive(a.Op); canPrompt {
					return needsAuthMsg{action: a}
				}
			}
			return resultMsg{action: a, stdout: out, stderr: errOut, err: err}
		}
	case actions.Copy:
		return tea.Batch(tea.SetClipboard(a.Text), result(resultMsg{action: a, note: "copied " + a.Text}))
	case actions.Probe:
		return func() tea.Msg { return x.probe(a) }
	default:
		argv := x.argv(a)
		return func() tea.Msg {
			ctx, cancel := context.Background(), context.CancelFunc(func() {})
			if !a.Long {
				ctx, cancel = context.WithTimeout(ctx, x.timeout())
			}
			defer cancel()
			out, errOut, err := x.Runner.Run(ctx, run.Command{Name: argv[0], Args: argv[1:]})
			return resultMsg{action: a, stdout: out, stderr: errOut, err: err}
		}
	}
}

// Interactive runs an elevated action with the terminal handed over, so that
// sudo, doas or pkexec can prompt for credentials.
func (x *Executor) Interactive(a actions.Action) tea.Cmd {
	ic, ok := x.Elev.Interactive(a.Op)
	if !ok {
		return result(resultMsg{action: a, err: fmt.Errorf("elevation method %q cannot prompt for credentials", x.Elev.Method)})
	}
	cmd := ic.Exec(context.Background())
	var out, errOut bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &errOut
	return tea.ExecProcess(cmd, func(err error) tea.Msg {
		if err != nil {
			err = &run.Error{Command: ic, Stderr: errOut.String(), Err: err}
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

func (x *Executor) timeout() time.Duration {
	if x.Timeout > 0 {
		return x.Timeout
	}
	return 30 * time.Second
}

func result(m resultMsg) tea.Cmd { return func() tea.Msg { return m } }
