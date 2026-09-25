# PROTOTYPE: lazytailscale UI variants

**Throwaway; never merge.** This prototype is kept on this branch as the primary source for one design question:

> *What should a lazygit/lazydocker-style Tailscale TUI look like?*

**Verdict (2026-09-24): variant A, the lazygit-style panes.** The owner chose it. `main` records the decision, and this code is not the implementation.

| Key | Variant | Primary affordance |
| --- | --- | --- |
| **A ✔** | Panes (lazygit-style) | Stacked Status/Peers/Serve/Accounts panels, a detail pane and a command log |
| B | Resource table (k9s-style) | One full-width table, with `:peers`, `:serve`, `:health`… to switch resource and `/` to filter |
| C | Doctor (health-first) | Answers "is my network OK?": a checklist, path map and fix plan |

```bash
go run -C prototype . --variant=A          # fixture data
go run -C prototype . --variant=A --live   # this machine, read-only
go run -C prototype . --render 120x34 --plain --variant=C --keys "j enter"   # print one frame
```

Use `<` / `>` to switch variants, `?` for each variant's keys, and `q` to quit.

**Safety:** every action opens a plan showing its exact command and privilege (`as <you>` or `root helper · op=…`). Pressing `y` only *simulates* the action. `--live` only reads `tailscale status --json` and `tailscale serve status --json`, attempts `tailscale switch --list`, and probes loopback Serve targets with a TCP connect. It never changes Tailscale or system state.

## What the prototype established

- `tailscale status --json` and `tailscale serve status --json` work without privileges. `tailscale switch --list` fails for a non-operator user, so the Accounts panel needs elevation or a clear empty state.
- At 80 columns the left panel truncates peer names, so panel widths need a responsive layout.
- Emoji-capable glyphs such as `▶` render inconsistently across terminals, so only narrow box-drawing and geometric glyphs are used.
