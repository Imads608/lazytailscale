package tailscale

import (
	"bufio"
	"encoding/json"
	"fmt"
	"net"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"
)

type statusJSON struct {
	Version        string
	BackendState   string
	AuthURL        string
	Health         []string
	MagicDNSSuffix string
	CurrentTailnet *struct {
		Name            string
		MagicDNSSuffix  string
		MagicDNSEnabled bool
	}
	Self *nodeJSON
	Peer map[string]*nodeJSON
	User map[string]struct {
		LoginName   string
		DisplayName string
	}
}

type nodeJSON struct {
	ID                  string
	HostName            string
	DNSName             string
	OS                  string
	UserID              int64
	TailscaleIPs        []string
	Tags                []string
	CurAddr             string
	Relay               string
	PeerRelay           string
	RxBytes, TxBytes    int64
	LastSeen            time.Time
	Online, Active      bool
	ExitNode            bool
	ExitNodeOption      bool
	TaildropTarget      int
	NoFileSharingReason string
	KeyExpiry           *time.Time
}

const taildropAvailable = 1

// ParseStatus parses `tailscale status --json`. Serve routes are not included.
func ParseStatus(b []byte) (Snapshot, error) {
	var st statusJSON
	if err := json.Unmarshal(b, &st); err != nil {
		return Snapshot{}, fmt.Errorf("parse tailscale status: %w", err)
	}
	s := Snapshot{
		Backend:  st.BackendState,
		AuthURL:  st.AuthURL,
		Version:  strings.SplitN(st.Version, "-", 2)[0],
		Health:   st.Health,
		MagicDNS: trimDot(st.MagicDNSSuffix),
	}
	if t := st.CurrentTailnet; t != nil {
		s.Tailnet, s.MagicDNSOn = t.Name, t.MagicDNSEnabled
		if t.MagicDNSSuffix != "" {
			s.MagicDNS = trimDot(t.MagicDNSSuffix)
		}
	}
	login := func(id int64) string { return st.User[strconv.FormatInt(id, 10)].LoginName }
	if st.Self != nil {
		s.Self = st.Self.node(login)
		s.Login = login(st.Self.UserID)
	}
	for _, p := range st.Peer {
		if p != nil {
			s.Peers = append(s.Peers, p.node(login))
		}
	}
	sort.Slice(s.Peers, func(i, j int) bool {
		a, b := s.Peers[i], s.Peers[j]
		if a.Online != b.Online {
			return a.Online
		}
		if an, bn := strings.ToLower(a.Name), strings.ToLower(b.Name); an != bn {
			return an < bn
		}
		return a.Key() < b.Key()
	})
	return s, nil
}

func (n *nodeJSON) node(login func(int64) string) Node {
	out := Node{
		ID: n.ID, Name: n.HostName, DNSName: trimDot(n.DNSName), OS: n.OS,
		Online: n.Online, Active: n.Active, LastSeen: n.LastSeen, CurAddr: n.CurAddr,
		Relay: n.Relay, PeerRelay: n.PeerRelay, RxBytes: n.RxBytes, TxBytes: n.TxBytes,
		ExitNode: n.ExitNode, ExitNodeOption: n.ExitNodeOption, Tags: n.Tags,
		TaildropOK: n.TaildropTarget == taildropAvailable, NoTaildrop: n.NoFileSharingReason,
		KeyExpiry: n.KeyExpiry,
	}
	if len(n.Tags) == 0 {
		out.Owner = login(n.UserID)
	}
	if out.Name == "" {
		out.Name = strings.SplitN(out.DNSName, ".", 2)[0]
	}
	for _, ip := range n.TailscaleIPs {
		if strings.Contains(ip, ":") {
			if out.IPv6 == "" {
				out.IPv6 = ip
			}
		} else if out.IPv4 == "" {
			out.IPv4 = ip
		}
	}
	if !out.TaildropOK && out.NoTaildrop == "" && n.Online {
		out.NoTaildrop = "not a Taildrop target"
	}
	return out
}

type serveJSON struct {
	TCP map[string]struct {
		HTTPS, HTTP  bool
		TCPForward   string
		TerminateTLS string
	}
	Web map[string]struct {
		Handlers map[string]struct {
			Proxy, Path, Text string
		}
	}
	AllowFunnel map[string]bool
}

// ParseServe parses `tailscale serve status --json`.
func ParseServe(b []byte) ([]ServeRoute, error) {
	if len(strings.TrimSpace(string(b))) == 0 {
		return nil, nil
	}
	var sc serveJSON
	if err := json.Unmarshal(b, &sc); err != nil {
		return nil, fmt.Errorf("parse tailscale serve status: %w", err)
	}
	var routes []ServeRoute
	for hostPort, web := range sc.Web {
		host, portStr, err := net.SplitHostPort(hostPort)
		if err != nil {
			continue
		}
		port, _ := strconv.Atoi(portStr)
		proto := "https"
		if tcp, ok := sc.TCP[portStr]; ok && tcp.HTTP && !tcp.HTTPS {
			proto = "http"
		}
		for path, h := range web.Handlers {
			target := h.Proxy
			switch {
			case target != "":
			case h.Path != "":
				target = h.Path
			default:
				target = "text"
			}
			routes = append(routes, ServeRoute{Proto: proto, Host: host, Port: port, Path: path,
				Target: target, Funnel: sc.AllowFunnel[hostPort]})
		}
	}
	for portStr, tcp := range sc.TCP {
		if tcp.TCPForward == "" {
			continue
		}
		port, _ := strconv.Atoi(portStr)
		proto := "tcp"
		if tcp.TerminateTLS != "" {
			proto = "tls-terminated-tcp"
		}
		host, funnel := tcpFunnel(sc.AllowFunnel, portStr, tcp.TerminateTLS)
		routes = append(routes, ServeRoute{Proto: proto, Host: host, Port: port, Target: tcp.TCPForward, Funnel: funnel})
	}
	sort.Slice(routes, func(i, j int) bool {
		if routes[i].Port != routes[j].Port {
			return routes[i].Port < routes[j].Port
		}
		return routes[i].Path < routes[j].Path
	})
	return routes, nil
}

// tcpFunnel resolves the host and Funnel exposure for a TCP Serve port from
// AllowFunnel (which is keyed by host:port).
func tcpFunnel(allowFunnel map[string]bool, portStr, terminateTLS string) (host string, funnel bool) {
	preferred := trimDot(terminateTLS)
	if preferred != "" {
		if allowed, ok := allowFunnel[net.JoinHostPort(preferred, portStr)]; ok {
			return preferred, allowed
		}
	}
	keys := make([]string, 0, len(allowFunnel))
	for k := range allowFunnel {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	var anyHost string
	for _, hostPort := range keys {
		h, p, err := net.SplitHostPort(hostPort)
		if err != nil || p != portStr {
			continue
		}
		h = trimDot(h)
		if allowFunnel[hostPort] {
			return h, true
		}
		if anyHost == "" {
			anyHost = h
		}
	}
	if preferred != "" {
		return preferred, false
	}
	return anyHost, false
}

// ParseAccounts parses `tailscale switch --list --json`.
func ParseAccounts(b []byte) ([]Account, error) {
	var raw []struct {
		ID       string `json:"id"`
		Nickname string `json:"nickname"`
		Tailnet  string `json:"tailnet"`
		Account  string `json:"account"`
		Selected bool   `json:"selected"`
	}
	if err := json.Unmarshal(b, &raw); err != nil {
		return nil, fmt.Errorf("parse tailscale accounts: %w", err)
	}
	accts := make([]Account, 0, len(raw))
	for _, r := range raw {
		accts = append(accts, Account{ID: r.ID, Nickname: r.Nickname, Tailnet: r.Tailnet, Login: r.Account, Selected: r.Selected})
	}
	return accts, nil
}

// ParseWaitingFiles parses the JSON array from LocalAPI GET /localapi/v0/files/.
func ParseWaitingFiles(b []byte) ([]WaitingFile, error) {
	if len(strings.TrimSpace(string(b))) == 0 {
		return nil, nil
	}
	var files []WaitingFile
	if err := json.Unmarshal(b, &files); err != nil {
		return nil, fmt.Errorf("parse taildrop inbox: %w", err)
	}
	sort.Slice(files, func(i, j int) bool {
		li, lj := strings.ToLower(files[i].Name), strings.ToLower(files[j].Name)
		if li != lj {
			return li < lj
		}
		return files[i].Name < files[j].Name
	})
	return files, nil
}

var regionLine = regexp.MustCompile(`^-\s*([A-Za-z0-9-]+):\s*(\S*)\s*\((?:derp\d+,\s*)?(.*)\)$`)

// ParseNetcheck parses the human-readable report of `tailscale netcheck`.
// The JSON format identifies regions only by number and is documented as
// unstable, so the text report is the more useful source.
func ParseNetcheck(text string) (Netcheck, error) {
	var nc Netcheck
	found := false
	sc := bufio.NewScanner(strings.NewReader(text))
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if m := regionLine.FindStringSubmatch(line); m != nil {
			r := Region{Code: m[1], Name: strings.TrimSpace(m[3])}
			if m[2] != "" {
				r.Latency, _ = time.ParseDuration(m[2])
			}
			nc.Regions = append(nc.Regions, r)
			continue
		}
		key, val, ok := strings.Cut(strings.TrimPrefix(line, "* "), ": ")
		if !ok || !strings.HasPrefix(line, "* ") {
			continue
		}
		found = true
		switch key {
		case "UDP":
			nc.UDP = val == "true"
		case "IPv4":
			nc.IPv4 = strings.HasPrefix(val, "yes")
		case "IPv6":
			// Drop the public address: the TUI only shows availability.
			nc.IPv6, _, _ = strings.Cut(val, ",")
		case "PortMapping":
			nc.PortMapping = val
		case "Nearest DERP":
			nc.Nearest = val
		}
	}
	if !found {
		return nc, fmt.Errorf("parse tailscale netcheck: no report found")
	}
	return nc, nil
}

var pongLine = regexp.MustCompile(`^pong from \S+ \([^)]*\) via (.+) in (\S+)$`)

// ParsePing parses `tailscale ping` output, using the last pong received.
// A relayed-only result makes the CLI exit non-zero, so callers should parse
// output regardless of the exit status.
func ParsePing(text string) Ping {
	var p Ping
	for _, line := range strings.Split(text, "\n") {
		line = strings.TrimSpace(line)
		m := pongLine.FindStringSubmatch(line)
		if m == nil {
			if strings.HasSuffix(line, "timed out") && !p.Replied {
				p.Error = "timed out"
			}
			continue
		}
		d, err := time.ParseDuration(m[2])
		if err != nil {
			continue
		}
		p.Replied, p.Via, p.Latency = true, m[1], d
		p.Direct = !strings.HasPrefix(m[1], "DERP(") && !strings.HasPrefix(m[1], "peer-relay(")
		p.Error = ""
	}
	return p
}
