// PROTOTYPE — throwaway. See README.md.
package main

import (
	"fmt"
	"os/user"
	"strings"
	"time"
)

// Every Action is only ever *described* and then simulated by the prototype.
type Action struct {
	Label, Key, Command, Via, Effect, Danger, Outcome string
}

var username = func() string {
	if u, err := user.Current(); err == nil {
		return u.Username
	}
	return "you"
}()

var asUser = "as " + username

func viaRoot(op string) string { return "root helper · op=" + op }

func (a Action) privileged() bool { return strings.HasPrefix(a.Via, "root helper") }

func peerActions(p Peer) []Action {
	ping := Action{Label: "Ping", Key: "p", Command: "tailscale ping --c 3 " + p.Name, Via: asUser,
		Effect: "Sends Tailscale-level pings and reports whether the path is direct or relayed via DERP."}
	switch p.path() {
	case "offline":
		ping.Outcome = "no reply from " + p.Name + ": peer is offline"
	case "direct":
		ping.Outcome = fmt.Sprintf("pong from %s (%s) via %s in %dms", p.Name, p.IPv4, p.CurAddr, max(p.LatencyMS, 1))
	default:
		ping.Outcome = fmt.Sprintf("pong from %s (%s) via DERP(%s) in %dms", p.Name, p.IPv4, p.Relay, max(p.LatencyMS, 30))
	}
	acts := []Action{
		ping,
		{Label: "SSH", Key: "s", Command: "ssh " + p.Name, Via: asUser,
			Effect:  "Suspends the console, opens an SSH session in this terminal, and returns here when it exits.",
			Outcome: "ssh session to " + p.Name + " closed (simulated)"},
		{Label: "Send file (Taildrop)", Key: "f", Command: "tailscale file cp <picked file> " + p.Name + ":", Via: asUser,
			Effect:  "Opens a file picker, then sends the file to " + p.Name + " over Taildrop.",
			Outcome: "sent 1 file to " + p.Name + " (simulated)"},
		{Label: "Copy IPv4", Key: "c", Command: "wl-copy " + p.IPv4, Via: asUser,
			Effect: "Copies " + p.IPv4 + " to the Wayland clipboard.", Outcome: "copied " + p.IPv4},
	}
	if p.ExitOption {
		acts = append(acts, Action{Label: "Use as exit node", Key: "e", Command: "tailscale set --exit-node=" + p.Name,
			Via: viaRoot("set-exit-node"), Effect: "All internet traffic from this desktop leaves via " + p.Name + ".",
			Danger:  "Changes this device's default route; local LAN access also breaks unless --exit-node-allow-lan-access is set.",
			Outcome: "exit node set to " + p.Name + " (simulated)"})
	}
	return acts
}

func selfActions(s Snapshot) []Action {
	acts := []Action{
		{Label: "Netcheck", Key: "n", Command: "tailscale netcheck", Via: asUser,
			Effect:  "Measures UDP reachability, NAT type and latency to every DERP region.",
			Outcome: "UDP: true · preferred DERP: sea (18ms) · PortMapping: UPnP (simulated)"},
		{Label: "Reconnect", Key: "u", Command: "tailscale up", Via: viaRoot("up"),
			Effect: "Brings the tailnet connection up using the saved preferences.", Outcome: "Backend Running (simulated)"},
		{Label: "Disconnect", Key: "d", Command: "tailscale down", Via: viaRoot("down"),
			Effect:  "Takes this desktop off the tailnet until reconnected.",
			Danger:  "Drops all inbound tailnet access to this device, including SSH, Serve routes and Taildrop.",
			Outcome: "Backend Stopped (simulated)"},
	}
	if ex := s.exitNode(); ex != "" {
		acts = append(acts, Action{Label: "Stop using exit node", Key: "x", Command: "tailscale set --exit-node=",
			Via: viaRoot("set-exit-node"), Effect: "Stops routing internet traffic via " + ex + ".", Outcome: "exit node cleared (simulated)"})
	}
	return acts
}

func serveActions(s Snapshot, r ServeRoute) []Action {
	url := fmt.Sprintf("https://%s:%d%s", s.Self.DNS, r.Port, r.Path)
	outcome := "HTTP 200 from " + url
	if r.Reach == "refused" {
		outcome = "502 Bad Gateway: " + r.Target + " refused the connection"
	}
	return []Action{
		{Label: "Test route", Key: "t", Command: "curl -sS -o /dev/null -w '%{http_code}' " + url, Via: asUser,
			Effect: "Requests the route over the tailnet, exactly as the phone would.", Outcome: outcome},
		{Label: "Open in browser", Key: "o", Command: "xdg-open " + url, Via: asUser,
			Effect: "Opens the tailnet URL in the default browser.", Outcome: "opened " + url + " (simulated)"},
		{Label: "Disable route", Key: "D", Command: fmt.Sprintf("tailscale serve --%s=%d off", r.Proto, r.Port),
			Via: viaRoot("serve-off"), Effect: fmt.Sprintf("Stops serving :%d → %s on the tailnet.", r.Port, r.Target),
			Danger:  "Devices using this URL lose access until the route is re-added.",
			Outcome: fmt.Sprintf("route :%d removed (simulated)", r.Port)},
	}
}

func accountActions(a Account) []Action {
	if a.Current {
		return []Action{{Label: "Show login", Key: "i", Command: "tailscale status --self --json", Via: asUser,
			Effect: "Shows the logged-in user and tailnet.", Outcome: "logged in as " + a.Name}}
	}
	return []Action{{Label: "Switch to " + a.Name, Key: "w", Command: "tailscale switch " + a.Name,
		Via: viaRoot("switch"), Effect: "Moves this desktop onto the " + a.Tailnet + " tailnet.",
		Danger:  "Devices on the current tailnet can't reach this device until you switch back.",
		Outcome: "switched to " + a.Name + " (simulated)"}}
}

type Check struct {
	Group, Name, Status, Detail, Why string
	Peer                             string
	Fix                              *Action
}

func buildChecks(s Snapshot) []Check {
	var cs []Check
	add := func(c Check) { cs = append(cs, c) }
	self := selfActions(s)

	switch s.Backend {
	case "Running":
		add(Check{Group: "Daemon", Name: "tailscaled", Status: "ok", Detail: "Running · v" + s.Version})
	case "NeedsLogin":
		add(Check{Group: "Daemon", Name: "tailscaled", Status: "warn", Detail: "needs login",
			Why: "The node key is missing or expired.", Fix: &self[1]})
	default:
		add(Check{Group: "Daemon", Name: "tailscaled", Status: "fail", Detail: s.Backend,
			Why: "This desktop is off the tailnet.", Fix: &self[1]})
	}
	switch {
	case s.KeyExpiry == nil:
		add(Check{Group: "Daemon", Name: "Node key", Status: "ok", Detail: "expiry disabled"})
	case time.Until(*s.KeyExpiry) < 14*24*time.Hour:
		add(Check{Group: "Daemon", Name: "Node key", Status: "warn", Detail: "expires in " + until(*s.KeyExpiry),
			Why: "When the key expires the desktop silently drops off the tailnet. Re-authenticate or disable expiry in the admin console."})
	default:
		add(Check{Group: "Daemon", Name: "Node key", Status: "ok", Detail: "expires in " + until(*s.KeyExpiry)})
	}
	if len(s.Health) == 0 {
		add(Check{Group: "Daemon", Name: "Health", Status: "ok", Detail: "no warnings"})
	}
	for _, h := range s.Health {
		add(Check{Group: "Daemon", Name: "Health", Status: "warn", Detail: h, Why: h})
	}

	if len(s.Regions) == 0 {
		add(Check{Group: "Connectivity", Name: "DERP", Status: "unknown", Detail: "not measured",
			Why: "Run netcheck to measure UDP reachability and relay latency.", Fix: &self[0]})
	}
	for _, r := range s.Regions {
		if r.Preferred {
			add(Check{Group: "Connectivity", Name: "DERP", Status: "ok", Detail: fmt.Sprintf("%s %dms · UDP ok", r.Code, r.LatencyMS)})
		}
	}
	if ex := s.exitNode(); ex != "" {
		add(Check{Group: "Connectivity", Name: "Exit node", Status: "ok", Detail: "via " + ex})
	} else {
		add(Check{Group: "Connectivity", Name: "Exit node", Status: "ok", Detail: "not in use"})
	}

	for _, p := range s.Peers {
		c := Check{Group: "Paths", Name: p.Name, Status: p.status(), Peer: p.Name}
		ping := peerActions(p)[0]
		switch p.path() {
		case "offline":
			c.Detail = "offline " + ago(p.LastSeen)
		case "direct":
			c.Detail = "direct" + ms(p.LatencyMS)
		case "idle":
			c.Detail = "idle · home DERP " + p.Relay
		default:
			c.Detail = "relay " + p.Relay + ms(p.LatencyMS)
			c.Why = "Traffic is relayed through DERP " + p.Relay + " instead of a direct UDP path. " +
				"Normal when the device is on cellular or behind CGNAT; on home Wi-Fi it suggests UDP 41641 is blocked."
			c.Fix = &ping
		}
		add(c)
	}

	for _, r := range s.Serve {
		c := Check{Group: "Serve", Name: fmt.Sprintf(":%d %s", r.Port, r.name()), Detail: r.Reach}
		acts := serveActions(s, r)
		switch r.Reach {
		case "up":
			c.Status = "ok"
		case "refused":
			c.Status, c.Detail = "fail", "target refused"
			c.Why = r.Target + " is not accepting connections, so tailnet clients get 502. Start the service, or disable the route."
			c.Fix = &acts[0]
		default:
			c.Status = "unknown"
		}
		add(c)
	}
	return cs
}

func tally(cs []Check) (ok, warn, fail int) {
	for _, c := range cs {
		switch c.Status {
		case "ok":
			ok++
		case "warn":
			warn++
		case "fail":
			fail++
		}
	}
	return
}

func ms(v int) string {
	if v <= 0 {
		return ""
	}
	return fmt.Sprintf(" · %dms", v)
}

func ago(t time.Time) string {
	if t.IsZero() || t.Year() < 2000 {
		return "never"
	}
	d := time.Since(t)
	switch {
	case d < time.Minute:
		return "now"
	case d < time.Hour:
		return fmt.Sprintf("%dm", int(d.Minutes()))
	case d < 48*time.Hour:
		return fmt.Sprintf("%dh", int(d.Hours()))
	default:
		return fmt.Sprintf("%dd", int(d.Hours()/24))
	}
}

func until(t time.Time) string {
	return fmt.Sprintf("%dd", int(time.Until(t).Hours()/24))
}

func bytes(n int64) string {
	switch {
	case n >= 1e9:
		return fmt.Sprintf("%.1f GB", float64(n)/1e9)
	case n >= 1e6:
		return fmt.Sprintf("%.0f MB", float64(n)/1e6)
	case n >= 1e3:
		return fmt.Sprintf("%.0f KB", float64(n)/1e3)
	default:
		return fmt.Sprintf("%d B", n)
	}
}
