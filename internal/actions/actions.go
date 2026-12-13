// Package actions decides what can be done with each selection in the TUI and
// describes every action precisely enough to preview it before it runs.
package actions

import (
	"errors"
	"fmt"
	"net"
	"net/netip"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"

	"github.com/Imads608/lazytailscale/internal/ops"
	"github.com/Imads608/lazytailscale/internal/tailscale"
)

// Mode says how an action executes.
type Mode int

const (
	Run      Mode = iota // background process; output is captured
	Terminal             // hands the terminal to the process, e.g. ssh
	Elevated             // an allowlisted privileged op
	Copy                 // copies Text to the clipboard
	Probe                // HTTP GET of URL, or TCP connect to Addr
	Launch               // starts Argv detached without waiting, e.g. a browser
)

// Kind tells the UI how to interpret a result.
type Kind string

const (
	KindPing        Kind = "ping"
	KindNetcheck    Kind = "netcheck"
	KindAccounts    Kind = "accounts"
	KindSwitch      Kind = "switch" // Subject is the new account's profile ID
	KindInbox       Kind = "inbox"
	KindReceive     Kind = "receive"      // Subject is the waiting file name
	KindDeleteInbox Kind = "delete-inbox" // Subject is the waiting file name
)

// Tailscale in Argv[0] stands for the configured tailscale binary.
const Tailscale = "tailscale"

type Action struct {
	Label string
	Key   string // shortcut within the selection
	Kind  Kind
	Mode  Mode
	Argv  []string // Run, Terminal and Launch
	Op    ops.Op   // Elevated
	// StdinFile is opened by lazytailscale as the user and streamed to the
	// command's stdin, so an elevated process never opens the path itself.
	StdinFile string
	// StdoutFile is written by lazytailscale as the user from the command's
	// stdout, so an elevated process never creates or opens paths in the user's tree.
	StdoutFile string
	Text       string // Copy
	URL        string // Probe of a web route
	Addr       string // Probe of a TCP route, host:port
	Effect     string
	Risk       string
	Confirm    bool    // show the plan and require explicit confirmation
	Refresh    bool    // re-read state after success
	Long       bool    // may legitimately run for a long time, so is never timed out
	Subject    string  // key of the node/account/file the result belongs to
	Input      *Input  // ask for a value first, then build the real action
	FollowUp   *Action // optional next action to run after this one succeeds
	// Disabled explains why the action is unavailable; empty when available.
	Disabled string
}

// InputKind says what kind of value Input asks for, so the UI can choose an
// appropriate prompt (such as a file or directory browser).
type InputKind int

const (
	InputText InputKind = iota
	InputFile
	InputDir
)

// Input asks for a value before the action can be planned.
type Input struct {
	Kind                InputKind
	Prompt, Placeholder string
	Complete            func(value string) (Action, error)
}

// Context is what builders need beyond the selection itself.
type Context struct {
	Snap tailscale.Snapshot
	// OverTailnet is true when this session itself arrives over Tailscale, so
	// disconnecting would cut the user off.
	OverTailnet bool
	GOOS        string
}

const cutOff = " This session is connected over Tailscale and will be cut off."

func elevated(label, key string, op ops.Op, effect, risk string) Action {
	return Action{Label: label, Key: key, Mode: Elevated, Op: op, Effect: effect, Risk: risk, Confirm: true, Refresh: true}
}

func disabled(label, key, reason string) Action {
	return Action{Label: label, Key: key, Disabled: reason}
}

// Self lists actions for this device.
func Self(c Context) []Action {
	s := c.Snap
	acts := []Action{{Label: "Netcheck", Key: "n", Kind: KindNetcheck, Mode: Run, Argv: []string{Tailscale, "netcheck"},
		Effect: "Measures UDP reachability, NAT port mapping and latency to every DERP relay region."}}
	switch s.Backend {
	case "Running":
		risk := "Takes this device off the tailnet: inbound SSH, Serve routes and Taildrop stop until you reconnect."
		if c.OverTailnet {
			risk += cutOff
		}
		acts = append(acts, elevated("Disconnect", "d", ops.Down(), "Runs `tailscale down`, keeping all settings.", risk))
	case "Stopped":
		acts = append(acts, elevated("Connect", "u", ops.Up(),
			"Brings this device back onto the tailnet without changing any settings.", ""))
	case "NeedsLogin":
		// `tailscale up` would block waiting for a browser login, so offer the URL instead.
		if s.AuthURL != "" {
			acts = append(acts, Action{Label: "Open login URL", Key: "o", Mode: Launch, Argv: []string{opener(c.GOOS), s.AuthURL},
				Effect: "Opens " + s.AuthURL + " in the default browser to log this device in."})
		} else {
			acts = append(acts, disabled("Log in", "o", "run `tailscale login` in a terminal to start a login"))
		}
	}
	if ex, ok := s.ExitNode(); ok {
		a := elevated("Stop using exit node", "x", ops.ClearExitNode(),
			"Stops routing internet traffic through "+ex.Name+".", "")
		a.Subject = ex.Key()
		acts = append(acts, a)
	}
	acts = append(acts, copyAddr(s.Self)...)
	return acts
}

func copyAddr(n tailscale.Node) []Action {
	var acts []Action
	if a := n.Address(); a != "" {
		acts = append(acts, Action{Label: "Copy IP", Key: "c", Mode: Copy, Text: a, Effect: "Copies " + a + " to the clipboard."})
	}
	if n.DNSName != "" {
		acts = append(acts, Action{Label: "Copy DNS name", Key: "C", Mode: Copy, Text: n.DNSName,
			Effect: "Copies " + n.DNSName + " to the clipboard."})
	}
	return acts
}

// Peer lists actions for another node.
func Peer(c Context, n tailscale.Node) []Action {
	addr := n.Address()
	acts := []Action{
		{Label: "Ping", Key: "p", Kind: KindPing, Mode: Run, Subject: n.Key(),
			Argv:   []string{Tailscale, "ping", "--c", "5", "--timeout", "3s", addr},
			Effect: "Pings " + n.Name + " at the Tailscale layer and reports whether the path is direct or relayed."},
		{Label: "SSH", Key: "s", Mode: Terminal, Argv: []string{"ssh", n.Host()},
			Effect: "Opens an SSH session in this terminal; lazytailscale resumes when it exits."},
		sendFile(n),
	}
	acts = append(acts, copyAddr(n)...)
	switch {
	case n.ExitNode:
		a := elevated("Stop using as exit node", "x", ops.ClearExitNode(),
			"Stops routing internet traffic through "+n.Name+".", "")
		a.Subject = n.Key()
		acts = append(acts, a)
	case n.ExitNodeOption:
		if op, err := ops.SetExitNode(addr); err != nil {
			acts = append(acts, disabled("Use as exit node", "e", err.Error()))
		} else {
			risk := "Routes all internet traffic from this device through " + n.Name +
				". Local network access is blocked unless exit-node LAN access is allowed."
			if !n.Online {
				risk += " " + n.Name + " is offline, so internet access will fail until it returns."
			}
			a := elevated("Use as exit node", "e", op, "Sets "+n.Name+" as this device's exit node.", risk)
			a.Subject = n.Key()
			acts = append(acts, a)
		}
	}
	return acts
}

func sendFile(n tailscale.Node) Action {
	const label, key = "Send file (Taildrop)", "f"
	if !n.TaildropOK {
		reason := n.NoTaildrop
		if !n.Online {
			reason = "peer is offline"
		} else if reason == "" {
			reason = "not a Taildrop target"
		}
		return disabled(label, key, reason)
	}
	target := n.IPv4
	if target == "" {
		target = n.DNSName
	}
	return Action{Label: label, Key: key, Input: &Input{
		Kind:        InputFile,
		Prompt:      "File to send to " + n.Name,
		Placeholder: "~/path/to/file",
		Complete: func(value string) (Action, error) {
			path, info, err := regularFile(value)
			if err != nil {
				return Action{}, err
			}
			op, err := ops.SendFile(target, filepath.Base(path))
			if err != nil {
				return Action{}, err
			}
			return Action{Label: label, Key: key, Mode: Elevated, Op: op, StdinFile: path, Confirm: true, Long: true,
				Effect: fmt.Sprintf("Sends %s (%s) to %s over Taildrop. lazytailscale reads the file as you and streams it; "+
					"the privileged process never opens the path.", filepath.Base(path), Bytes(info.Size()), n.Name)}, nil
		},
	}}
}

// NormalizePath cleans up pasted or drag-and-dropped paths such as file:// URIs,
// shell-quoted strings, and backslash-escaped spaces.
func NormalizePath(raw string) string {
	s := strings.TrimSpace(raw)
	if s == "" {
		return ""
	}
	if strings.HasPrefix(s, "file://") {
		if u, err := url.Parse(s); err == nil && u.Scheme == "file" && (u.Host == "" || u.Host == "localhost") && u.Path != "" {
			return u.Path
		}
	}
	if unq, ok := unquoteShellPath(s); ok {
		return unq
	}
	return s
}

func unquoteShellPath(s string) (string, bool) {
	var b strings.Builder
	b.Grow(len(s))
	inSingle, inDouble, escaped := false, false, false
	for i := 0; i < len(s); i++ {
		c := s[i]
		switch {
		case escaped:
			if inDouble && c != '"' && c != '\\' && c != '$' && c != '`' {
				b.WriteByte('\\')
			}
			b.WriteByte(c)
			escaped = false
		case inSingle:
			if c == '\'' {
				inSingle = false
			} else {
				b.WriteByte(c)
			}
		case inDouble:
			switch c {
			case '"':
				inDouble = false
			case '\\':
				escaped = true
			default:
				b.WriteByte(c)
			}
		default:
			switch c {
			case '\'':
				inSingle = true
			case '"':
				inDouble = true
			case '\\':
				escaped = true
			default:
				b.WriteByte(c)
			}
		}
	}
	if inSingle || inDouble || escaped {
		return s, false
	}
	return b.String(), true
}

func expandHome(p string) (string, error) {
	if p == "~" || strings.HasPrefix(p, "~/") {
		home, err := os.UserHomeDir()
		if err != nil {
			return "", err
		}
		return filepath.Join(home, strings.TrimPrefix(p, "~")), nil
	}
	return p, nil
}

func regularFile(value string) (string, os.FileInfo, error) {
	raw := strings.TrimSpace(value)
	if raw == "" {
		return "", nil, errors.New("enter a file path")
	}
	// Try the literal path first so filenames containing quotes or backslashes still work.
	if lit, err := expandHome(raw); err == nil {
		if abs, err := filepath.Abs(lit); err == nil {
			if info, err := os.Stat(abs); err == nil {
				if !info.Mode().IsRegular() {
					return "", nil, fmt.Errorf("%s is not a regular file", abs)
				}
				return abs, info, nil
			}
		}
	}
	p := NormalizePath(raw)
	if p == "" {
		return "", nil, errors.New("enter a file path")
	}
	p, err := expandHome(p)
	if err != nil {
		return "", nil, err
	}
	p, err = filepath.Abs(p)
	if err != nil {
		return "", nil, err
	}
	info, err := os.Stat(p)
	if err != nil {
		return "", nil, fmt.Errorf("cannot read %s", p)
	}
	if !info.Mode().IsRegular() {
		return "", nil, fmt.Errorf("%s is not a regular file", p)
	}
	return p, info, nil
}

// Serve lists actions for one Serve route on this device.
func Serve(c Context, r tailscale.ServeRoute) []Action {
	var acts []Action
	if r.Web() {
		url := r.URL()
		acts = append(acts,
			Action{Label: "Test route", Key: "t", Mode: Probe, URL: url,
				Effect: "Requests " + url + " from this device through its tailnet address."},
			Action{Label: "Open in browser", Key: "o", Mode: Launch, Argv: []string{opener(c.GOOS), url},
				Effect: "Opens " + url + " in the default browser."},
			Action{Label: "Copy URL", Key: "c", Mode: Copy, Text: url, Effect: "Copies " + url + " to the clipboard."},
		)
	} else if a := c.Snap.Self.Address(); a != "" {
		addr := net.JoinHostPort(a, strconv.Itoa(r.Port))
		acts = append(acts, Action{Label: "Test route", Key: "t", Mode: Probe, Addr: addr,
			Effect: "Opens a TCP connection to " + addr + " from this device."})
	}
	op, err := ops.ServeOff(r.Proto, r.Port, r.Path)
	if err != nil {
		return append(acts, disabled("Disable route", "D", err.Error()))
	}
	where := "this route"
	if url := r.URL(); url != "" {
		where = url
	} else if r.Host != "" {
		where = net.JoinHostPort(r.Host, strconv.Itoa(r.Port))
	}
	risk := "Devices using " + where + " lose access until the route is re-added."
	if r.Funnel {
		risk += " It is also public via Funnel."
	}
	return append(acts, elevated("Disable route", "D", op,
		fmt.Sprintf("Stops serving %s port %d → %s.", r.Proto, r.Port, r.Target), risk))
}

// LoadAccounts lists every login profile, which needs elevation unless the
// user is a Tailscale operator.
func LoadAccounts() Action {
	return Action{Label: "Load accounts", Key: "L", Kind: KindAccounts, Mode: Elevated, Op: ops.ListAccounts(), Confirm: true,
		Effect: "Lists every Tailscale account logged in on this device. Changes nothing."}
}

// Account lists actions for a login profile.
func Account(c Context, a tailscale.Account) []Action {
	var acts []Action
	if !a.Selected {
		if op, err := ops.SwitchAccount(a.ID); err != nil {
			acts = append(acts, disabled("Switch to "+a.Label(), "w", err.Error()))
		} else {
			risk := "Peers on " + c.Snap.Tailnet + " can no longer reach this device until you switch back."
			if c.OverTailnet {
				risk += cutOff
			}
			sw := elevated("Switch to "+a.Label(), "w", op, "Moves this device onto the "+a.Tailnet+" tailnet as "+a.Login+".", risk)
			sw.Kind, sw.Subject = KindSwitch, a.ID
			acts = append(acts, sw)
		}
	}
	reload := LoadAccounts()
	reload.Label = "Reload accounts"
	return append(acts, reload)
}

// LoadInbox lists Taildrop files waiting on this device, which needs elevation
// unless the user is a Tailscale operator.
func LoadInbox() Action {
	return Action{Label: "Check inbox", Key: "I", Kind: KindInbox, Mode: Elevated, Op: ops.ListInbox(), Confirm: true,
		Effect: "Lists Taildrop files waiting in this device's inbox. Changes nothing."}
}

// InboxFile lists actions for one waiting Taildrop file.
func InboxFile(_ Context, f tailscale.WaitingFile) []Action {
	var acts []Action
	getOp, getErr := ops.GetInboxFile(f.Name)
	delOp, delErr := ops.DeleteInboxFile(f.Name)

	saveAction := func(label, key string, removeAfter bool) Action {
		if getErr != nil {
			return disabled(label, key, getErr.Error())
		}
		if removeAfter && delErr != nil {
			return disabled(label, key, delErr.Error())
		}
		return Action{Label: label, Key: key, Input: &Input{
			Kind:        InputDir,
			Prompt:      "Save " + f.Name + " to folder",
			Placeholder: "~/Downloads",
			Complete: func(value string) (Action, error) {
				dir, err := existingDir(value)
				if err != nil {
					return Action{}, err
				}
				dest, renamed, err := UniqueDestPath(dir, f.Name)
				if err != nil {
					return Action{}, err
				}
				effect := fmt.Sprintf("Saves %s (%s) to %s as you", f.Name, Bytes(f.Size), dest)
				if renamed {
					effect += " (renamed to avoid overwriting an existing file)"
				}
				var follow *Action
				if removeAfter {
					effect += ", then removes it from the Taildrop inbox."
					follow = &Action{
						Label:   "Remove from inbox",
						Kind:    KindDeleteInbox,
						Mode:    Elevated,
						Op:      delOp,
						Subject: f.Name,
						Confirm: true,
						Effect:  fmt.Sprintf("Removes %s from this device's Taildrop inbox.", f.Name),
					}
				} else {
					effect += " and keeps it in the Taildrop inbox."
				}
				effect += " lazytailscale writes the file as you; the privileged process never opens your folder."
				return Action{
					Label:      label,
					Key:        key,
					Kind:       KindReceive,
					Mode:       Elevated,
					Op:         getOp,
					StdoutFile: dest,
					Subject:    f.Name,
					Confirm:    true,
					Long:       true,
					Effect:     effect,
					FollowUp:   follow,
				}, nil
			},
		}}
	}

	acts = append(acts,
		saveAction("Receive file", "s", true),
		saveAction("Save copy (keep in inbox)", "S", false),
	)
	if delErr != nil {
		acts = append(acts, disabled("Delete from inbox", "D", delErr.Error()))
	} else {
		acts = append(acts, Action{
			Label:   "Delete from inbox",
			Key:     "D",
			Kind:    KindDeleteInbox,
			Mode:    Elevated,
			Op:      delOp,
			Subject: f.Name,
			Confirm: true,
			Effect:  fmt.Sprintf("Removes %s (%s) from this device's Taildrop inbox.", f.Name, Bytes(f.Size)),
			Risk:    "The file is deleted from the inbox without saving it.",
		})
	}
	refresh := LoadInbox()
	refresh.Label = "Refresh inbox"
	return append(acts, refresh)
}

func existingDir(value string) (string, error) {
	raw := strings.TrimSpace(value)
	if raw == "" {
		return "", errors.New("enter a folder path")
	}
	if lit, err := expandHome(raw); err == nil {
		if abs, err := filepath.Abs(lit); err == nil {
			if info, err := os.Stat(abs); err == nil {
				if !info.IsDir() {
					return "", fmt.Errorf("%s is not a folder", abs)
				}
				return abs, nil
			}
		}
	}
	p := NormalizePath(raw)
	if p == "" {
		return "", errors.New("enter a folder path")
	}
	p, err := expandHome(p)
	if err != nil {
		return "", err
	}
	p, err = filepath.Abs(p)
	if err != nil {
		return "", err
	}
	info, err := os.Stat(p)
	if err != nil {
		return "", fmt.Errorf("cannot read %s", p)
	}
	if !info.IsDir() {
		return "", fmt.Errorf("%s is not a folder", p)
	}
	return p, nil
}

// UniqueDestPath returns dir/name if unused, or dir/<stem> (N)<ext> so saving
// never overwrites an existing file.
func UniqueDestPath(dir, name string) (string, bool, error) {
	cand := filepath.Join(dir, name)
	if _, err := os.Lstat(cand); errors.Is(err, os.ErrNotExist) {
		return cand, false, nil
	} else if err != nil {
		return "", false, err
	}
	ext := filepath.Ext(name)
	stem := strings.TrimSuffix(name, ext)
	if stem == "" {
		stem, ext = name, ""
	}
	for n := 1; n < 10000; n++ {
		cand = filepath.Join(dir, fmt.Sprintf("%s (%d)%s", stem, n, ext))
		if _, err := os.Lstat(cand); errors.Is(err, os.ErrNotExist) {
			return cand, true, nil
		} else if err != nil {
			return "", false, err
		}
	}
	return "", false, fmt.Errorf("too many existing files named %s in %s", name, dir)
}

func opener(goos string) string {
	if goos == "darwin" {
		return "open"
	}
	return "xdg-open"
}

var tailnetRanges = []netip.Prefix{
	netip.MustParsePrefix("100.64.0.0/10"),
	netip.MustParsePrefix("fd7a:115c:a1e0::/48"),
}

// OverTailnet reports whether $SSH_CONNECTION shows a client on a Tailscale address.
func OverTailnet(sshConnection string) bool {
	f := strings.Fields(sshConnection)
	if len(f) == 0 {
		return false
	}
	ip, err := netip.ParseAddr(f[0])
	if err != nil {
		return false
	}
	ip = ip.Unmap()
	for _, p := range tailnetRanges {
		if p.Contains(ip) {
			return true
		}
	}
	return false
}

// Bytes formats a byte count for display.
func Bytes(n int64) string {
	switch {
	case n >= 1e9:
		return fmt.Sprintf("%.1f GB", float64(n)/1e9)
	case n >= 1e6:
		return fmt.Sprintf("%.1f MB", float64(n)/1e6)
	case n >= 1e3:
		return fmt.Sprintf("%.1f KB", float64(n)/1e3)
	default:
		return fmt.Sprintf("%d B", n)
	}
}
