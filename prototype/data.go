// PROTOTYPE — throwaway. See README.md.
package main

import (
	"encoding/json"
	"fmt"
	"net"
	"net/url"
	"os/exec"
	"sort"
	"strconv"
	"strings"
	"time"
)

type Peer struct {
	Name, DNS, OS, IPv4, IPv6 string
	Online, Active            bool
	LastSeen                  time.Time
	CurAddr, Relay            string
	LatencyMS                 int
	Rx, Tx                    int64
	ExitOption, ExitActive    bool
	Role                      string
}

func (p Peer) path() string {
	switch {
	case !p.Online:
		return "offline"
	case p.CurAddr != "":
		return "direct"
	case p.Active && p.Relay != "":
		return "relay " + p.Relay
	default:
		return "idle"
	}
}

func (p Peer) status() string {
	switch p.path() {
	case "offline":
		return "off"
	case "direct", "idle":
		return "ok"
	default:
		return "warn"
	}
}

type ServeRoute struct {
	Port                 int
	Proto, Path, Target  string
	Label, Reach         string
	Funnel               bool
}

func (r ServeRoute) name() string {
	if r.Label != "" {
		return r.Label
	}
	return r.Target
}

type Account struct {
	Name, Tailnet string
	Current       bool
}

type Region struct {
	Code, Name string
	LatencyMS  int
	Preferred  bool
}

type Snapshot struct {
	Source, Backend, Tailnet, MagicDNS, Version string
	Self                                        Peer
	KeyExpiry                                   *time.Time
	Peers                                       []Peer
	Serve                                       []ServeRoute
	Accounts                                    []Account
	AccountsNote                                string
	Regions                                     []Region
	Health                                      []string
	At                                          time.Time
}

func (s Snapshot) exitNode() string {
	for _, p := range s.Peers {
		if p.ExitActive {
			return p.Name
		}
	}
	return ""
}

func (s Snapshot) online() int {
	n := 0
	for _, p := range s.Peers {
		if p.Online {
			n++
		}
	}
	return n
}

func fixture() Snapshot {
	now := time.Now()
	exp := now.Add(142 * 24 * time.Hour)
	dns := "tail1234.ts.net"
	return Snapshot{
		Source: "fixture", Backend: "Running", Tailnet: "user@example.com", MagicDNS: dns, Version: "1.102.3",
		Self: Peer{Name: "arch-desktop", DNS: "arch-desktop." + dns, OS: "linux", IPv4: "100.80.0.10",
			IPv6: "fd7a:115c:a1e0::a", Online: true},
		KeyExpiry: &exp,
		Peers: []Peer{
			{Name: "raspberrypi", DNS: "raspberrypi." + dns, OS: "linux", IPv4: "100.80.0.20", IPv6: "fd7a:115c:a1e0::14",
				Online: true, Active: true, CurAddr: "192.168.1.20:41641", Relay: "sea", LatencyMS: 3,
				Rx: 1_900_000_000, Tx: 420_000_000, ExitOption: true, Role: "home server · exit node"},
			{Name: "pixel", DNS: "pixel." + dns, OS: "android", IPv4: "100.80.0.30", IPv6: "fd7a:115c:a1e0::1e",
				Online: true, Active: true, Relay: "sea", LatencyMS: 48, Rx: 88_000_000, Tx: 610_000_000, Role: "phone"},
			{Name: "work-laptop", DNS: "work-laptop." + dns, OS: "macOS", IPv4: "100.80.0.40", Relay: "sfo",
				LastSeen: now.Add(-73 * time.Hour)},
			{Name: "ipad", DNS: "ipad." + dns, OS: "iOS", IPv4: "100.80.0.50", Relay: "sea",
				LastSeen: now.Add(-19 * 24 * time.Hour)},
		},
		Serve: []ServeRoute{
			{Port: 443, Proto: "https", Path: "/", Target: "http://127.0.0.1:3000", Label: "Dashboard", Reach: "up"},
			{Port: 8443, Proto: "https", Path: "/", Target: "http://127.0.0.1:8080", Label: "Wiki", Reach: "refused"},
		},
		Accounts: []Account{
			{Name: "user@example.com", Tailnet: "example.com", Current: true},
			{Name: "user@work.example", Tailnet: "work.example"},
		},
		Regions: []Region{
			{Code: "sea", Name: "Seattle", LatencyMS: 18, Preferred: true},
			{Code: "sfo", Name: "San Francisco", LatencyMS: 27},
			{Code: "den", Name: "Denver", LatencyMS: 41},
		},
		At: now,
	}
}

// Live mode is strictly read-only: status queries, systemctl queries and a
// local TCP connect to Serve targets on loopback.
type tsNode struct {
	HostName, DNSName, OS    string
	TailscaleIPs             []string
	Online, Active           bool
	LastSeen                 time.Time
	CurAddr, Relay           string
	RxBytes, TxBytes         int64
	ExitNode, ExitNodeOption bool
	KeyExpiry                *time.Time
}

func (n tsNode) peer() Peer {
	p := Peer{Name: n.HostName, DNS: strings.TrimSuffix(n.DNSName, "."), OS: n.OS, Online: n.Online,
		Active: n.Active, LastSeen: n.LastSeen, CurAddr: n.CurAddr, Relay: n.Relay, Rx: n.RxBytes,
		Tx: n.TxBytes, ExitOption: n.ExitNodeOption, ExitActive: n.ExitNode}
	for _, ip := range n.TailscaleIPs {
		if strings.Contains(ip, ":") {
			p.IPv6 = ip
		} else {
			p.IPv4 = ip
		}
	}
	return p
}

func loadLive() (Snapshot, error) {
	out, err := exec.Command("tailscale", "status", "--json").Output()
	if err != nil {
		return Snapshot{}, fmt.Errorf("tailscale status: %w", err)
	}
	var st struct {
		BackendState, Version, MagicDNSSuffix string
		Health                                []string
		CurrentTailnet                        *struct{ Name string }
		Self                                  tsNode
		Peer                                  map[string]tsNode
	}
	if err := json.Unmarshal(out, &st); err != nil {
		return Snapshot{}, fmt.Errorf("parse status: %w", err)
	}
	s := Snapshot{Source: "live", Backend: st.BackendState, Version: strings.SplitN(st.Version, "-", 2)[0],
		MagicDNS: st.MagicDNSSuffix, Health: st.Health, At: time.Now(), Self: st.Self.peer(),
		KeyExpiry: st.Self.KeyExpiry}
	if st.CurrentTailnet != nil {
		s.Tailnet = st.CurrentTailnet.Name
	}
	for _, n := range st.Peer {
		s.Peers = append(s.Peers, n.peer())
	}
	sort.Slice(s.Peers, func(i, j int) bool {
		if s.Peers[i].Online != s.Peers[j].Online {
			return s.Peers[i].Online
		}
		return s.Peers[i].Name < s.Peers[j].Name
	})
	s.Serve = liveServe()
	s.Accounts, s.AccountsNote = liveAccounts()
	return s, nil
}

func liveServe() []ServeRoute {
	out, err := exec.Command("tailscale", "serve", "status", "--json").Output()
	if err != nil {
		return nil
	}
	var sc struct {
		TCP map[string]struct {
			HTTPS, HTTP bool
			TCPForward  string
		}
		Web map[string]struct {
			Handlers map[string]struct{ Proxy, Path, Text string }
		}
		AllowFunnel map[string]bool
	}
	if json.Unmarshal(out, &sc) != nil {
		return nil
	}
	var rs []ServeRoute
	for hp, web := range sc.Web {
		port, _ := strconv.Atoi(hp[strings.LastIndex(hp, ":")+1:])
		for path, h := range web.Handlers {
			target := h.Proxy
			if target == "" {
				target = h.Path
			}
			if target == "" {
				target = "static text"
			}
			rs = append(rs, ServeRoute{Port: port, Proto: "https", Path: path, Target: target,
				Funnel: sc.AllowFunnel[hp], Reach: probe(target)})
		}
	}
	for p, t := range sc.TCP {
		if t.TCPForward != "" {
			port, _ := strconv.Atoi(p)
			rs = append(rs, ServeRoute{Port: port, Proto: "tcp", Path: "-", Target: t.TCPForward, Reach: probe(t.TCPForward)})
		}
	}
	sort.Slice(rs, func(i, j int) bool { return rs[i].Port < rs[j].Port })
	return rs
}

func probe(target string) string {
	host := target
	if u, err := url.Parse(target); err == nil && u.Host != "" {
		host = u.Host
		if u.Port() == "" && u.Scheme == "https" {
			host += ":443"
		} else if u.Port() == "" {
			host += ":80"
		}
	}
	if !(strings.HasPrefix(host, "127.0.0.1:") || strings.HasPrefix(host, "localhost:") || strings.HasPrefix(host, "[::1]:")) {
		return "unknown"
	}
	c, err := net.DialTimeout("tcp", host, 300*time.Millisecond)
	if err != nil {
		return "refused"
	}
	c.Close()
	return "up"
}

func liveAccounts() ([]Account, string) {
	out, err := exec.Command("tailscale", "switch", "--list").Output()
	if err != nil {
		return nil, "listing accounts needs the root helper (tailscale switch --list)"
	}
	var as []Account
	for i, line := range strings.Split(strings.TrimSpace(string(out)), "\n") {
		f := strings.Fields(line)
		if i == 0 || len(f) < 3 {
			continue
		}
		name := f[len(f)-1]
		as = append(as, Account{Name: strings.TrimSuffix(name, "*"), Tailnet: f[1], Current: strings.HasSuffix(name, "*")})
	}
	return as, ""
}
