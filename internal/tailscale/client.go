package tailscale

import (
	"context"
	"fmt"
	"time"

	"github.com/Imads608/lazytailscale/internal/run"
)

// Client reads state through the tailscale CLI without elevated privileges.
type Client struct {
	Bin    string // path to the tailscale binary
	Runner run.Runner
	Now    func() time.Time
}

func (c Client) cmd(args ...string) run.Command { return run.Command{Name: c.Bin, Args: args} }

// Snapshot reads status and Serve configuration. A Serve failure is reported
// in Snapshot.ServeErr rather than failing the whole read.
func (c Client) Snapshot(ctx context.Context) (Snapshot, error) {
	out, _, err := c.Runner.Run(ctx, c.cmd("status", "--json"))
	if err != nil {
		return Snapshot{}, fmt.Errorf("tailscale status: %w", err)
	}
	s, err := ParseStatus(out)
	if err != nil {
		return Snapshot{}, err
	}
	if out, _, err := c.Runner.Run(ctx, c.cmd("serve", "status", "--json")); err != nil {
		s.ServeErr = err.Error()
	} else if s.Serve, err = ParseServe(out); err != nil {
		s.ServeErr = err.Error()
	}
	s.TakenAt = c.now()
	return s, nil
}

// Accounts lists login profiles. Without operator rights this fails, and the
// caller should offer the elevated ops.ListAccounts instead.
func (c Client) Accounts(ctx context.Context) ([]Account, error) {
	out, _, err := c.Runner.Run(ctx, c.cmd("switch", "--list", "--json"))
	if err != nil {
		return nil, err
	}
	return ParseAccounts(out)
}

func (c Client) now() time.Time {
	if c.Now != nil {
		return c.Now()
	}
	return time.Now()
}
