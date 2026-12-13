# lazytailscale

![lazytailscale logo](assets/logo.png)

A keyboard-driven terminal UI for Tailscale, in the spirit of lazygit and lazydocker.

![layout](https://img.shields.io/badge/layout-lazygit--style%20panes-blue) ![license](https://img.shields.io/badge/license-MIT-green)

```text
╭─[1] Status─────────────────────────╮╭─Peer · raspberrypi─────────────────────────────────────────╮
│● Running  desktop                  ││ raspberrypi  user@example.com                              │
│  user@example.com                  ││                                                            │
│  100.80.0.10 · exit exit-ca        ││ Status     ● online                                        │
│  ▲ 1 health warning                ││ Path       direct · 192.168.1.20:41641                     │
╰────────────────────────────────────╯│ Last ping  direct via 192.168.1.20:41641 in 3.4ms · just   │
╭─[2] Peers 3/4──────────────────────╮│            now                                             │
│● exit-ca (exit)                    ││ Addresses  100.80.0.20 fd7a:115c:a1e0::14                  │
│● pixel                             ││ DNS name   raspberrypi.tail1234.ts.net                     │
│● raspberrypi                  3.4ms││ OS         linux                                           │
│○ work-laptop                     3d││ Traffic    ↓ 1.9 GB ↑ 420.0 MB                             │
│                                    ││ Exit node  offered                                         │
│                                    ││ Taildrop   available                                       │
│                                    ││ Key        expires in 98d                                  │
│                                    ││                                                            │
╰────────────────────────────────────╯│ enter actions · p ping · s ssh · f send file (taildrop) · …│
╭─[3] Serve──────────────────────────╮╰────────────────────────────────────────────────────────────╯
│:80/           → text               │╭─Command log────────────────────────────────────────────────╮
│:443/          → 127.0.0.1:3000     ││ 12:00:00 › $ tailscale ping --c 5 --timeout 3s 100.80.0.20 │
│:443/docs      → /srv/docs          ││ 12:00:00 ✓ ping raspberrypi: direct via 192.168.1.20:41641…│
╰────────────────────────────────────╯│                                                            │
╭─[4] Accounts───────────────────────╮│                                                            │
│✓ user@example.com                  ││                                                            │
│  L load all accounts               ││                                                            │
╰────────────────────────────────────╯╰────────────────────────────────────────────────────────────╯
 tab panel · j/k move · enter actions · / filter · r refresh · ? keys · q quit    ● live · every 3s
```

## Features

- **Status:** backend state, account, addresses, MagicDNS, key expiry, exit node and health warnings. An on-demand netcheck adds UDP, port mapping and DERP latency.
- **Peers:** online and offline peers, whether each path is direct or relayed, last-seen times and ping latency, with a `/` filter.
- **Serve:** this device's Serve routes and their targets, with Funnel exposure highlighted.
- **Accounts:** the current login. Loading every profile and switching accounts use elevation.
- **Inbox:** Taildrop files waiting on this device. Checking the inbox, receiving files (streamed and written to your chosen folder as your user), and deleting waiting files use allowlisted elevation.
- **Actions:** ping, SSH (the TUI suspends while the session runs), sending and receiving files with Taildrop (via an in-TUI file/folder browser with `/` filter, `Tab`-completed path entry, or drag-and-drop), copying IPs or names, netcheck, connecting and disconnecting, setting or clearing an exit node, testing and opening Serve routes, disabling a route, and switching accounts.
- **Command log:** every command that runs, with its result. Failures include the command's error output.

## Install

Linux is the supported release platform for now. Install Tailscale first, with
`tailscaled` running and logged in. The `tailscale` CLI must be on your PATH (or
specified with `--tailscale`).

### Linux quick install (no Go required)

Install the latest Linux release (`amd64` or `arm64`) into `~/.local/bin` with SHA256 verification:

```bash
curl -fsSL https://raw.githubusercontent.com/Imads608/lazytailscale/main/install.sh | sh
```

To pin a version or change the target directory:

```bash
curl -fsSL https://raw.githubusercontent.com/Imads608/lazytailscale/main/install.sh | sh -s -- --version v0.1.0 --dir "$HOME/.local/bin"
```

### Manual Linux download

Versioned downloads are published on [GitHub Releases](https://github.com/Imads608/lazytailscale/releases).

Run `uname -m` to choose the archive:

| Machine | Archive suffix |
| --- | --- |
| `x86_64` (Intel/AMD PCs) | `_linux_amd64.tar.gz` |
| `aarch64` / `arm64` (64-bit ARM, including Raspberry Pi OS 64-bit) | `_linux_arm64.tar.gz` |

Download **one** archive and `checksums.txt` from the **same release** into a fresh
directory. From that directory, verify the download and install it for your user:

```bash
sha256sum --check --ignore-missing checksums.txt &&
tar -xzf lazytailscale_*_linux_*.tar.gz &&
install -Dm755 lazytailscale "$HOME/.local/bin/lazytailscale" &&
"$HOME/.local/bin/lazytailscale" --version
```

Ensure `~/.local/bin` is on your PATH; add this to your shell's startup file if needed:

```bash
export PATH="$HOME/.local/bin:$PATH"
```

Run `lazytailscale` without `sudo`. Individual privileged actions request elevation
when needed. SSH and browser actions use `ssh` and `xdg-open`, respectively.

To update, repeat the download and installation steps with a newer release.
To uninstall, remove `~/.local/bin/lazytailscale`; this does not change Tailscale.

### From source

Requires Go 1.26 or newer:

```bash
GOBIN="$HOME/.local/bin" go install github.com/Imads608/lazytailscale/cmd/lazytailscale@latest
```

From a local checkout, use `GOBIN="$HOME/.local/bin" go install ./cmd/lazytailscale`.

## Usage

```bash
lazytailscale                    # refresh every 3s, elevate with sudo
lazytailscale --interval 5s
lazytailscale --elevate doas     # or pkexec, or none if you are a Tailscale operator
lazytailscale --tailscale /usr/local/bin/tailscale
```

`LAZYTAILSCALE_ELEVATE` and `LAZYTAILSCALE_TAILSCALE` set the defaults for `--elevate` and `--tailscale`.

### Keys

| Keys | Action |
| --- | --- |
| `tab` / `shift+tab`, `h` / `l`, `1`–`5` | Move between panels |
| `j` / `k`, `g` / `G`, `pgup` / `pgdn` | Move within a panel |
| `enter` | Open the action menu for the selection |
| `/`, `esc` | Filter peers, clear the filter |
| `r` | Refresh now |
| `?` | Show all keys |
| `q`, `ctrl+c` | Quit |

Selection shortcuts:

| Selection | Keys |
| --- | --- |
| Peer | `p` ping · `s` SSH · `f` send file · `c` / `C` copy IP / DNS name · `e` / `x` use / stop using as exit node |
| Status | `n` netcheck · `u` connect (when stopped) · `d` disconnect · `o` open the login URL (when a login is needed) · `x` stop using exit node · `c` / `C` copy IP / DNS name |
| Serve | `t` test · `o` open in browser · `c` copy URL · `D` disable |
| Accounts | `L` load or reload accounts · `w` switch |
| Inbox | `I` check or refresh inbox · `s` receive file (save & remove) · `S` save copy · `D` delete from inbox |

## Privileges and safety

Everything you can view comes from unprivileged commands: `tailscale status --json` and `tailscale serve status --json`.

**Changes and root operations are plans first.** Before they run, you see the exact command, who it runs as, and its effect and risk. They run only after you press `y` (`enter` does not confirm). Read-only actions such as ping, netcheck, testing or opening a route, and copying run immediately, and their exact command is logged.

**lazytailscale never makes you a Tailscale operator.** Each privileged operation is elevated individually and must come from a fixed allowlist, where arguments are validated and never passed through a shell:

| Operation | Command |
| --- | --- |
| Connect / disconnect | `tailscale up` / `tailscale down` |
| Set / clear exit node | `tailscale set --exit-node=<peer IP>` / `tailscale set --exit-node=` |
| Disable a Serve route | `tailscale serve --https=<port> --set-path=<path> off` (web) or `tailscale serve --tcp=<port> off` |
| Send a file (Taildrop) | `tailscale file cp --name=<file name> - <peer>:` |
| Check / receive / delete Taildrop inbox | `tailscale debug localapi GET /localapi/v0/files/` · `GET /localapi/v0/files/<name>` · `DELETE /localapi/v0/files/<name>` |
| List / switch accounts | `tailscale switch --list --json` / `tailscale switch <profile ID>` |

Taildrop needs write access to `tailscaled`, so sending, listing, and receiving files are privileged too. When sending, lazytailscale opens the file as you and streams it to `tailscale file cp -` on stdin; when receiving, it streams the file from stdout and writes it to your chosen folder as you, so the root process never opens or writes paths in your directories. Disabling a web route always names its path; otherwise `tailscale serve` would remove every route on that port.

With `--elevate sudo` (the default), lazytailscale first tries `sudo -n`. If a password is needed, it opens an in-TUI masked password prompt and passes the password to `sudo -S` (with `ctrl+t` available to hand the terminal directly to `sudo` for hardware keys or custom PAM flows). `doas` hands over the terminal, `pkexec` prompts through polkit, and `none` skips elevation for users who already have operator rights.

The TUI also detects when you're connected over Tailscale, using `$SSH_CONNECTION`. In that case, disconnecting or switching accounts warns that your own session will be cut off.

### Passwordless sudo (optional)

If you want connect and disconnect to skip the password prompt, add exact-match rules with `sudo visudo -f /etc/sudoers.d/lazytailscale`:

```sudoers
alice ALL=(root) NOPASSWD: /usr/bin/tailscale up, /usr/bin/tailscale down, /usr/bin/tailscale switch --list --json
```

Don't use wildcards such as `/usr/bin/tailscale set *`. Sudoers wildcards also match spaces, so they would allow arbitrary extra flags.

## Launching from a bar or launcher

Launchers should only open the TUI. For example, a Hyprland keybinding:

```conf
bind = SUPER SHIFT, T, exec, kitty --class lazytailscale -e lazytailscale
```

or a Waybar `on-click` handler:

```json
"custom/tailscale": { "exec": "tailscale status --json | jq -r .BackendState", "interval": 10, "on-click": "kitty -e lazytailscale" }
```

## Development

```bash
go test -race ./...
go vet ./...
```

The code is split into modules:

- `internal/tailscale` parses CLI output.
- `internal/ops` is the privileged allowlist.
- `internal/elevate` holds the sudo, doas, pkexec and none strategies.
- `internal/actions` decides what each selection can do.
- `internal/ui` is the Bubble Tea interface and executor.

The throwaway UI prototype that led to the lazygit-style panes layout is kept on the [`prototype/ui-variants`](https://github.com/Imads608/lazytailscale/tree/prototype/ui-variants/prototype) branch.

### Linux releases

With GoReleaser v2.20.6 installed, build and verify the release packages locally:

```bash
goreleaser check
goreleaser release --snapshot --clean --skip=publish
bash scripts/test-release.sh
```

Snapshots stay in the ignored `dist/` directory and are not published. CI builds
the packages and tests installation natively on Linux x86_64 and ARM64. The smoke
test checks the archives' SHA256 hashes and starts an installed binary with no Go
or Tailscale on PATH; it does not modify a live tailnet.

To publish, merge the desired changes into `main`, then push an approved version
tag such as `v0.1.0`. The Release workflow reruns CI and publishes the Linux archives
and `checksums.txt` only if the tagged commit is on `main` and all checks pass.
The version embedded in `lazytailscale --version` matches the tag without its `v`
prefix. Tags with prerelease suffixes are marked as prereleases.

## License

[MIT](LICENSE)
