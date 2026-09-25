# lazytailscale

A keyboard-driven terminal UI for Tailscale, in the spirit of lazygit and lazydocker.

> **Status:** the design has been validated; implementation has not started and is tracked in [#1](https://github.com/Imads608/lazytailscale/issues/1).

## Design decisions

- **Layout: lazygit-style panes.** Numbered panels are stacked on the left: Status, Peers, Serve and Accounts. The right side shows details for the current selection above a command log. A throwaway prototype compared this layout with a k9s-style resource table and a health-first "doctor" view. The prototype is kept on the [`prototype/ui-variants`](https://github.com/Imads608/lazytailscale/tree/prototype/ui-variants/prototype) branch.
- **Stack:** Go with Bubble Tea v2 and Lip Gloss v2, shipped as a single binary.
- **Actions are plans first.** Before anything runs, the TUI shows the exact command, the privilege it needs, and its effect and risks.
- **No Tailscale operator mode.** Read-only views use the unprivileged local API (`tailscale status --json`, `tailscale serve status --json`). Privileged operations run through explicit elevation to an allowlisted helper. These include up/down, account switching, exit-node selection and Serve changes. The TUI never grants the user `--operator` or runs arbitrary commands.
- **Launchers only launch.** Bar or launcher integrations, such as Waybar or Walker, open the TUI rather than duplicating its menus.
