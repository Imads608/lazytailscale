package tailscale

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Imads608/lazytailscale/internal/run"
)

func fixture(t *testing.T, name string) []byte {
	t.Helper()
	b, err := os.ReadFile(filepath.Join("testdata", name))
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func TestParseStatus(t *testing.T) {
	s, err := ParseStatus(fixture(t, "status.json"))
	if err != nil {
		t.Fatal(err)
	}
	if s.Backend != "Running" || s.Version != "1.102.3" || s.Tailnet != "user@example.com" ||
		s.MagicDNS != "tail1234.ts.net" || !s.MagicDNSOn || s.Login != "user@example.com" {
		t.Fatalf("unexpected header fields: %+v", s)
	}
	if s.Self.Name != "desktop" || s.Self.DNSName != "desktop.tail1234.ts.net" || s.Self.IPv4 != "100.80.0.10" ||
		s.Self.IPv6 != "fd7a:115c:a1e0::a" || s.Self.KeyExpiry == nil {
		t.Fatalf("unexpected self: %+v", s.Self)
	}
	if len(s.Health) != 1 {
		t.Fatalf("health = %v", s.Health)
	}

	var names []string
	for _, p := range s.Peers {
		names = append(names, p.Name)
	}
	if got := strings.Join(names, ","); got != "exit-ca,pixel,raspberrypi,work-laptop" {
		t.Fatalf("peer order = %s, want online first then by name", got)
	}

	byName := map[string]Node{}
	for _, p := range s.Peers {
		byName[p.Name] = p
	}
	pi := byName["raspberrypi"]
	if pi.Path() != Direct || pi.PathLabel() != "direct" || !pi.ExitNodeOption || !pi.TaildropOK ||
		pi.Owner != "user@example.com" || pi.Key() != "nPI2CNTRL" || pi.Host() != "raspberrypi.tail1234.ts.net" {
		t.Fatalf("raspberrypi = %+v", pi)
	}
	if px := byName["pixel"]; px.Path() != Relayed || px.PathLabel() != "relay sea" {
		t.Fatalf("pixel path = %v %q", px.Path(), px.PathLabel())
	}
	if wl := byName["work-laptop"]; wl.Path() != Offline || wl.TaildropOK || wl.LastSeen.IsZero() || wl.IPv6 != "" {
		t.Fatalf("work-laptop = %+v", wl)
	}
	ex := byName["exit-ca"]
	if !ex.ExitNode || ex.Owner != "" || len(ex.Tags) != 1 || ex.TaildropOK || ex.NoTaildrop != "owned by a different user" {
		t.Fatalf("exit-ca = %+v", ex)
	}
	if got, ok := s.ExitNode(); !ok || got.Name != "exit-ca" {
		t.Fatalf("ExitNode = %v %v", got.Name, ok)
	}
	if s.Online() != 3 {
		t.Fatalf("Online = %d", s.Online())
	}
}

func TestParseStatusStopped(t *testing.T) {
	s, err := ParseStatus([]byte(`{"BackendState":"Stopped","Version":"1.102.3","Self":{"HostName":"desktop","Online":false},"Peer":null}`))
	if err != nil {
		t.Fatal(err)
	}
	if s.Running() || len(s.Peers) != 0 || s.Self.Name != "desktop" {
		t.Fatalf("unexpected: %+v", s)
	}
}

func TestParseStatusRejectsGarbage(t *testing.T) {
	if _, err := ParseStatus([]byte("not json")); err == nil {
		t.Fatal("expected error")
	}
}

func TestParseServe(t *testing.T) {
	routes, err := ParseServe(fixture(t, "serve.json"))
	if err != nil {
		t.Fatal(err)
	}
	if len(routes) != 5 {
		t.Fatalf("routes = %+v", routes)
	}
	want := []struct {
		key, host, target, url string
		funnel                 bool
	}{
		{"http:80/", "desktop.tail1234.ts.net", "text", "http://desktop.tail1234.ts.net/", false},
		{"https:443/", "desktop.tail1234.ts.net", "http://127.0.0.1:3000", "https://desktop.tail1234.ts.net/", true},
		{"https:443/docs", "desktop.tail1234.ts.net", "/srv/docs", "https://desktop.tail1234.ts.net/docs", true},
		{"tcp:5432", "", "127.0.0.1:5432", "", false},
		{"tcp:8443", "desktop.tail1234.ts.net", "127.0.0.1:8443", "", true},
	}
	for i, w := range want {
		r := routes[i]
		if r.Key() != w.key || r.Host != w.host || r.Target != w.target || r.URL() != w.url || r.Funnel != w.funnel {
			t.Errorf("route %d = %+v (key %s url %s), want %+v", i, r, r.Key(), r.URL(), w)
		}
	}
}

func TestParseServeTCPFunnel(t *testing.T) {
	raw := `{
		"TCP": {
			"8443": {"TCPForward": "127.0.0.1:8443", "TerminateTLS": "node.tail1234.ts.net"},
			"9443": {"TCPForward": "127.0.0.1:9443", "TerminateTLS": "node.tail1234.ts.net"},
			"10000": {"TCPForward": "127.0.0.1:10000"}
		},
		"AllowFunnel": {
			"node.tail1234.ts.net:8443": true,
			"node.tail1234.ts.net:10000": false
		}
	}`
	routes, err := ParseServe([]byte(raw))
	if err != nil {
		t.Fatal(err)
	}
	if len(routes) != 3 {
		t.Fatalf("routes = %+v", routes)
	}
	if routes[0].Proto != "tls-terminated-tcp" || routes[0].Host != "node.tail1234.ts.net" || !routes[0].Funnel {
		t.Errorf("8443 = %+v", routes[0])
	}
	if routes[1].Proto != "tls-terminated-tcp" || routes[1].Host != "node.tail1234.ts.net" || routes[1].Funnel {
		t.Errorf("9443 = %+v", routes[1])
	}
	if routes[2].Proto != "tcp" || routes[2].Host != "node.tail1234.ts.net" || routes[2].Funnel {
		t.Errorf("10000 = %+v", routes[2])
	}
}

func TestParseServeEmpty(t *testing.T) {
	for _, in := range []string{"", "{}", "  \n"} {
		routes, err := ParseServe([]byte(in))
		if err != nil || len(routes) != 0 {
			t.Errorf("ParseServe(%q) = %v, %v", in, routes, err)
		}
	}
}

func TestServeURLNonDefaultPort(t *testing.T) {
	r := ServeRoute{Proto: "https", Host: "h.ts.net", Port: 8443, Path: "/"}
	if r.URL() != "https://h.ts.net:8443/" {
		t.Fatal(r.URL())
	}
}

func TestParseAccounts(t *testing.T) {
	accts, err := ParseAccounts(fixture(t, "accounts.json"))
	if err != nil {
		t.Fatal(err)
	}
	if len(accts) != 2 || !accts[0].Selected || accts[0].Label() != "user@example.com" || accts[1].Label() != "Work" || accts[1].ID != "c3d4" {
		t.Fatalf("accounts = %+v", accts)
	}
}

func TestParseWaitingFiles(t *testing.T) {
	files, err := ParseWaitingFiles([]byte(`[{"Name":"zeta.pdf","Size":2048},{"Name":"Alpha.txt","Size":12}]`))
	if err != nil {
		t.Fatal(err)
	}
	if len(files) != 2 || files[0].Name != "Alpha.txt" || files[0].Size != 12 || files[1].Name != "zeta.pdf" || files[1].Size != 2048 {
		t.Fatalf("files = %+v", files)
	}
	for _, empty := range []string{"", "  ", "null\n", "[]"} {
		got, err := ParseWaitingFiles([]byte(empty))
		if err != nil || len(got) != 0 {
			t.Errorf("ParseWaitingFiles(%q) = %v, %v", empty, got, err)
		}
	}
	if _, err := ParseWaitingFiles([]byte("not json")); err == nil {
		t.Fatal("expected error for invalid JSON")
	}
}

func TestParseNetcheck(t *testing.T) {
	nc, err := ParseNetcheck(string(fixture(t, "netcheck.txt")))
	if err != nil {
		t.Fatal(err)
	}
	if !nc.UDP || !nc.IPv4 || nc.IPv6 != "no" || nc.PortMapping != "UPnP, NAT-PMP" || nc.Nearest != "Seattle" {
		t.Fatalf("netcheck = %+v", nc)
	}
	if len(nc.Regions) != 4 || nc.Regions[1].Code != "sfo" || nc.Regions[1].Name != "San Francisco" ||
		nc.Regions[1].Latency != 21600*time.Microsecond || nc.Regions[3].Latency != 0 {
		t.Fatalf("regions = %+v", nc.Regions)
	}
	if r, ok := nc.Preferred(); !ok || r.Code != "sea" {
		t.Fatalf("preferred = %+v %v", r, ok)
	}
	if strings.Contains(nc.IPv6+nc.PortMapping, "198.51.100.9") {
		t.Fatal("public address leaked into parsed report")
	}
}

func TestParseNetcheckRejectsEmpty(t *testing.T) {
	if _, err := ParseNetcheck("garbage"); err == nil {
		t.Fatal("expected error")
	}
}

func TestParsePing(t *testing.T) {
	p := ParsePing(string(fixture(t, "ping_direct.txt")))
	if !p.Replied || !p.Direct || p.Via != "192.168.1.20:41641" || p.Latency != 3412*time.Microsecond {
		t.Fatalf("direct = %+v", p)
	}
	if p.Summary() != "direct via 192.168.1.20:41641 in 3.4ms" {
		t.Fatalf("summary = %q", p.Summary())
	}
	p = ParsePing(string(fixture(t, "ping_relayed.txt")))
	if !p.Replied || p.Direct || p.Via != "DERP(sea)" || p.Latency != 51*time.Millisecond || p.Summary() != "via DERP(sea) in 51ms" {
		t.Fatalf("relayed = %+v %q", p, p.Summary())
	}
	p = ParsePing(string(fixture(t, "ping_timeout.txt")))
	if p.Replied || p.Summary() != "timed out" {
		t.Fatalf("timeout = %+v", p)
	}
}

type fakeRunner map[string]struct {
	out string
	err error
}

func (f fakeRunner) Run(_ context.Context, c run.Command) ([]byte, []byte, error) {
	r, ok := f[strings.Join(c.Args, " ")]
	if !ok {
		return nil, nil, errors.New("unexpected command " + c.String())
	}
	return []byte(r.out), nil, r.err
}

func TestClientSnapshot(t *testing.T) {
	now := time.Date(2026, 9, 24, 12, 0, 0, 0, time.UTC)
	c := Client{Bin: "tailscale", Now: func() time.Time { return now }, Runner: fakeRunner{
		"status --json":       {out: string(fixture(t, "status.json"))},
		"serve status --json": {out: string(fixture(t, "serve.json"))},
	}}
	s, err := c.Snapshot(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	if len(s.Peers) != 4 || len(s.Serve) != 5 || s.ServeErr != "" || !s.TakenAt.Equal(now) {
		t.Fatalf("snapshot = %d peers %d routes err %q at %v", len(s.Peers), len(s.Serve), s.ServeErr, s.TakenAt)
	}
}

func TestClientSnapshotServeFailureIsNotFatal(t *testing.T) {
	c := Client{Bin: "tailscale", Runner: fakeRunner{
		"status --json":       {out: string(fixture(t, "status.json"))},
		"serve status --json": {err: errors.New("serve config denied")},
	}}
	s, err := c.Snapshot(context.Background())
	if err != nil || s.ServeErr != "serve config denied" || len(s.Peers) != 4 {
		t.Fatalf("s.ServeErr=%q err=%v", s.ServeErr, err)
	}
}

func TestClientSnapshotStatusFailure(t *testing.T) {
	c := Client{Bin: "tailscale", Runner: fakeRunner{"status --json": {err: errors.New("daemon not running")}}}
	if _, err := c.Snapshot(context.Background()); err == nil || !strings.Contains(err.Error(), "daemon not running") {
		t.Fatalf("err = %v", err)
	}
}
