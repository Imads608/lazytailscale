// Package tailscale reads local Tailscale state through the tailscale CLI's
// machine-readable output and turns it into lazytailscale's domain types.
package tailscale

import (
	"fmt"
	"strings"
	"time"
)

// Snapshot is one consistent read of the local node's view of the tailnet.
type Snapshot struct {
	Backend    string // Running, Stopped, NeedsLogin, NeedsMachineAuth, Starting, NoState
	AuthURL    string // where to log in, while Backend is NeedsLogin
	Version    string
	Tailnet    string
	MagicDNS   string // MagicDNS suffix, e.g. tail1234.ts.net
	MagicDNSOn bool
	Login      string // login name of the current account
	Self       Node
	Peers      []Node // online first, then by name
	Health     []string
	Serve      []ServeRoute
	ServeErr   string // Serve config could not be read; Serve is then empty
	TakenAt    time.Time
}

// Running reports whether the node is connected to the tailnet.
func (s Snapshot) Running() bool { return s.Backend == "Running" }

// ExitNode returns the peer currently used as an exit node.
func (s Snapshot) ExitNode() (Node, bool) {
	for _, p := range s.Peers {
		if p.ExitNode {
			return p, true
		}
	}
	return Node{}, false
}

// Online counts online peers.
func (s Snapshot) Online() int {
	n := 0
	for _, p := range s.Peers {
		if p.Online {
			n++
		}
	}
	return n
}

// Node is this device or one of its peers.
type Node struct {
	ID               string // stable node ID
	Name             string // host name
	DNSName          string // MagicDNS FQDN without the trailing dot
	OS               string
	IPv4, IPv6       string
	Online, Active   bool
	LastSeen         time.Time
	CurAddr          string // direct UDP endpoint, empty when not direct
	Relay            string // home DERP region code
	PeerRelay        string
	RxBytes, TxBytes int64
	ExitNode         bool // currently this device's exit node
	ExitNodeOption   bool // offers itself as an exit node
	Tags             []string
	Owner            string // login name of the owning user, if known
	TaildropOK       bool
	NoTaildrop       string // reason Taildrop is unavailable, if any
	KeyExpiry        *time.Time
}

// Key identifies the node across refreshes.
func (n Node) Key() string {
	if n.ID != "" {
		return n.ID
	}
	return n.Name
}

// Path classifies how traffic currently reaches the node.
type Path int

const (
	Offline Path = iota
	Idle         // online, no active connection
	Direct       // active, direct UDP path
	Relayed      // active, via DERP or a peer relay
)

func (n Node) Path() Path {
	switch {
	case !n.Online:
		return Offline
	case n.CurAddr != "":
		return Direct
	case n.Active:
		return Relayed
	default:
		return Idle
	}
}

// PathLabel describes Path for display, e.g. "direct" or "relay sea".
func (n Node) PathLabel() string {
	switch n.Path() {
	case Offline:
		return "offline"
	case Direct:
		return "direct"
	case Relayed:
		if n.PeerRelay != "" {
			return "peer relay"
		}
		if n.Relay != "" {
			return "relay " + n.Relay
		}
		return "relay"
	default:
		return "idle"
	}
}

// Address is the most specific address to reach the node: its IPv4, else IPv6.
func (n Node) Address() string {
	if n.IPv4 != "" {
		return n.IPv4
	}
	return n.IPv6
}

// Host is the name to use for SSH: the MagicDNS name when available.
func (n Node) Host() string {
	if n.DNSName != "" {
		return n.DNSName
	}
	return n.Address()
}

// ServeRoute is one entry of this node's Tailscale Serve configuration.
type ServeRoute struct {
	Proto  string // https, http, tcp or tls-terminated-tcp
	Host   string // tailnet host name the route is served on, when known
	Port   int
	Path   string // mount path for web routes, "/" by default
	Target string // proxied URL, file path, or "text"
	Funnel bool   // also exposed to the public internet
}

// Web reports whether the route is an HTTP(S) route.
func (r ServeRoute) Web() bool { return r.Proto == "https" || r.Proto == "http" }

func (r ServeRoute) Key() string { return fmt.Sprintf("%s:%d%s", r.Proto, r.Port, r.Path) }

// URL is where tailnet clients reach a web route.
func (r ServeRoute) URL() string {
	if !r.Web() {
		return ""
	}
	port := fmt.Sprintf(":%d", r.Port)
	if (r.Proto == "https" && r.Port == 443) || (r.Proto == "http" && r.Port == 80) {
		port = ""
	}
	return r.Proto + "://" + r.Host + port + r.Path
}

// Account is a Tailscale login profile known to this device.
type Account struct {
	ID       string
	Nickname string
	Tailnet  string
	Login    string
	Selected bool
}

// WaitingFile is a Taildrop file waiting in this device's inbox.
type WaitingFile struct {
	Name string
	Size int64
}

// Label is the account's display name.
func (a Account) Label() string {
	if a.Nickname != "" {
		return a.Nickname
	}
	return a.Login
}

// Netcheck summarizes `tailscale netcheck`.
type Netcheck struct {
	UDP         bool
	IPv4        bool
	IPv6        string // e.g. "yes", "no, but OS has support"
	PortMapping string
	Nearest     string // region name
	Regions     []Region
	At          time.Time
}

// Preferred returns the nearest region, if reported.
func (n Netcheck) Preferred() (Region, bool) {
	for _, r := range n.Regions {
		if r.Name == n.Nearest && r.Latency > 0 {
			return r, true
		}
	}
	return Region{}, false
}

type Region struct {
	Code, Name string
	Latency    time.Duration // zero when unreachable
}

// Ping is the outcome of `tailscale ping`.
type Ping struct {
	Replied bool
	Direct  bool
	Via     string // endpoint, DERP(code) or peer-relay(...)
	Latency time.Duration
	Error   string // why no reply was received
	At      time.Time
}

func (p Ping) Summary() string {
	if !p.Replied {
		if p.Error != "" {
			return p.Error
		}
		return "no reply"
	}
	route := "via " + p.Via
	if p.Direct {
		route = "direct via " + p.Via
	}
	return fmt.Sprintf("%s in %s", route, Round(p.Latency))
}

// Round formats a latency with sensible precision.
func Round(d time.Duration) string {
	if d >= 10*time.Millisecond {
		return d.Round(time.Millisecond).String()
	}
	return d.Round(100 * time.Microsecond).String()
}

func trimDot(s string) string { return strings.TrimSuffix(s, ".") }
