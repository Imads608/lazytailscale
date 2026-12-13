package actions

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Imads608/lazytailscale/internal/tailscale"
)

func snap(t *testing.T) tailscale.Snapshot {
	t.Helper()
	b, err := os.ReadFile("../tailscale/testdata/status.json")
	if err != nil {
		t.Fatal(err)
	}
	s, err := tailscale.ParseStatus(b)
	if err != nil {
		t.Fatal(err)
	}
	return s
}

func peer(t *testing.T, s tailscale.Snapshot, name string) tailscale.Node {
	t.Helper()
	for _, p := range s.Peers {
		if p.Name == name {
			return p
		}
	}
	t.Fatalf("no peer %s", name)
	return tailscale.Node{}
}

func byKey(acts []Action) map[string]Action {
	m := map[string]Action{}
	for _, a := range acts {
		m[a.Key] = a
	}
	return m
}

func TestMutatingAndElevatedActionsRequireConfirmation(t *testing.T) {
	s := snap(t)
	c := Context{Snap: s}
	var all []Action
	all = append(all, Self(c)...)
	for _, p := range s.Peers {
		all = append(all, Peer(c, p)...)
	}
	all = append(all, Serve(c, tailscale.ServeRoute{Proto: "https", Host: "h", Port: 443, Path: "/", Target: "x"})...)
	all = append(all, Account(c, tailscale.Account{ID: "c3d4", Login: "u@w", Tailnet: "w"})...)
	all = append(all, LoadInbox())
	all = append(all, InboxFile(c, tailscale.WaitingFile{Name: "report.pdf", Size: 1200})...)
	for _, a := range all {
		if a.Mode == Elevated && (!a.Confirm || !a.Op.Valid()) {
			t.Errorf("%s: elevated actions must confirm and carry a valid op", a.Label)
		}
		if a.Mode == Elevated && a.Op.Name() != "list-accounts" && a.Op.Name() != "list-inbox" &&
			a.Op.Name() != "delete-inbox-file" && !a.Refresh {
			t.Errorf("%s: state-changing actions must refresh afterwards", a.Label)
		}
	}
}

func TestSelfRunningVsStopped(t *testing.T) {
	s := snap(t)
	acts := byKey(Self(Context{Snap: s}))
	if acts["d"].Op.Name() != "down" || acts["u"].Label != "" {
		t.Fatalf("running node should offer disconnect only: %+v", acts)
	}
	if acts["x"].Op.Name() != "clear-exit-node" {
		t.Fatal("exit node in use should offer clearing it")
	}
	if acts["c"].Text != "100.80.0.10" || acts["C"].Text != "desktop.tail1234.ts.net" {
		t.Fatalf("copy actions = %+v %+v", acts["c"], acts["C"])
	}
	s.Backend = "Stopped"
	acts = byKey(Self(Context{Snap: s}))
	if acts["u"].Op.Name() != "up" || acts["d"].Label != "" {
		t.Fatalf("stopped node should offer connect only")
	}
}

func TestNeedsLoginOffersLoginURLInsteadOfBlockingUp(t *testing.T) {
	s := snap(t)
	s.Backend, s.AuthURL = "NeedsLogin", "https://login.tailscale.com/a/abc123"
	acts := byKey(Self(Context{Snap: s, GOOS: "linux"}))
	if acts["u"].Label != "" || acts["d"].Label != "" {
		t.Fatal("tailscale up blocks forever while a login is pending; do not offer it")
	}
	if o := acts["o"]; o.Mode != Launch || strings.Join(o.Argv, " ") != "xdg-open https://login.tailscale.com/a/abc123" {
		t.Fatalf("open login = %+v", o)
	}
	s.AuthURL = ""
	if o := byKey(Self(Context{Snap: s}))["o"]; o.Disabled == "" {
		t.Fatal("without a login URL the action should explain what to do")
	}
	s.Backend = "NeedsMachineAuth"
	if acts := byKey(Self(Context{Snap: s})); acts["u"].Label != "" || acts["o"].Label != "" {
		t.Fatal("awaiting approval: nothing to run")
	}
}

func TestDisconnectWarnsWhenSessionIsOverTailnet(t *testing.T) {
	s := snap(t)
	if strings.Contains(byKey(Self(Context{Snap: s}))["d"].Risk, "cut off") {
		t.Fatal("local session should not get the cut-off warning")
	}
	if !strings.Contains(byKey(Self(Context{Snap: s, OverTailnet: true}))["d"].Risk, "cut off") {
		t.Fatal("tailnet session must be warned")
	}
}

func TestPeerActions(t *testing.T) {
	s := snap(t)
	c := Context{Snap: s}

	pi := byKey(Peer(c, peer(t, s, "raspberrypi")))
	if strings.Join(pi["p"].Argv, " ") != "tailscale ping --c 5 --timeout 3s 100.80.0.20" || pi["p"].Kind != KindPing || pi["p"].Subject != "nPI2CNTRL" {
		t.Fatalf("ping = %+v", pi["p"])
	}
	if strings.Join(pi["s"].Argv, " ") != "ssh raspberrypi.tail1234.ts.net" || pi["s"].Mode != Terminal {
		t.Fatalf("ssh = %+v", pi["s"])
	}
	if strings.Join(pi["e"].Op.Args(), " ") != "set --exit-node=100.80.0.20" || pi["x"].Label != "" {
		t.Fatalf("exit node option = %+v", pi["e"])
	}
	if pi["f"].Disabled != "" || pi["f"].Input == nil {
		t.Fatal("Taildrop target should offer send file")
	}

	ex := byKey(Peer(c, peer(t, s, "exit-ca")))
	if ex["x"].Op.Name() != "clear-exit-node" || ex["e"].Label != "" {
		t.Fatal("current exit node should offer stopping, not setting")
	}
	if ex["f"].Disabled != "owned by a different user" {
		t.Fatalf("send file disabled reason = %q", ex["f"].Disabled)
	}
	if wl := byKey(Peer(c, peer(t, s, "work-laptop"))); wl["f"].Disabled != "peer is offline" || wl["e"].Label != "" {
		t.Fatalf("offline peer = %+v", wl["f"])
	}
}

func TestSendFileValidatesAndPlans(t *testing.T) {
	s := snap(t)
	send := byKey(Peer(Context{Snap: s}, peer(t, s, "raspberrypi")))["f"]
	if send.Input == nil || send.Input.Kind != InputFile {
		t.Fatalf("send file input kind = %+v, want InputFile", send.Input)
	}
	dir := t.TempDir()
	path := filepath.Join(dir, "report one.txt")
	if err := os.WriteFile(path, []byte("hello"), 0o600); err != nil {
		t.Fatal(err)
	}
	quoted := "'" + path + "' \n"
	escaped := strings.ReplaceAll(path, " ", `\ `)
	fileURI := "file://" + strings.ReplaceAll(path, " ", "%20")
	for _, variant := range []string{path, quoted, `"` + path + `"`, escaped, fileURI} {
		a, err := send.Input.Complete(variant)
		if err != nil {
			t.Fatalf("Complete(%q): %v", variant, err)
		}
		// Taildrop needs tailscaled write access, so the send is elevated, but
		// the file is streamed from stdin so root never opens the user's path.
		if !a.Confirm || !a.Long || a.Mode != Elevated || a.StdinFile != path ||
			strings.Join(a.Op.Args(), "|") != "file|cp|--name=report one.txt|-|100.80.0.20:" ||
			!strings.Contains(a.Effect, "report one.txt (5 B)") {
			t.Fatalf("planned(%q) = %+v", variant, a)
		}
	}
	for _, bad := range []string{"", dir, filepath.Join(dir, "missing")} {
		if _, err := send.Input.Complete(bad); err == nil {
			t.Errorf("Complete(%q) should fail", bad)
		}
	}
}

func TestNormalizePath(t *testing.T) {
	cases := map[string]string{
		"  '/tmp/my file.txt' \n":          "/tmp/my file.txt",
		`'/tmp/it'\''s here.txt'`:          "/tmp/it's here.txt",
		`"/tmp/a \"quoted\" file.txt"`:     `/tmp/a "quoted" file.txt`,
		`/tmp/my\ file\ \(1\).txt`:         "/tmp/my file (1).txt",
		"file:///tmp/report%20one+2.txt":   "/tmp/report one+2.txt",
		"file://localhost/tmp/a%20b.txt\n": "/tmp/a b.txt",
		"'~/Downloads/pic 1.png'":          "~/Downloads/pic 1.png",
		"   ":                              "",
	}
	for in, want := range cases {
		if got := NormalizePath(in); got != want {
			t.Errorf("NormalizePath(%q) = %q, want %q", in, got, want)
		}
	}
}

func TestServeActions(t *testing.T) {
	c := Context{Snap: snap(t), GOOS: "linux"}
	web := byKey(Serve(c, tailscale.ServeRoute{Proto: "https", Host: "desktop.tail1234.ts.net", Port: 443, Path: "/docs", Target: "/srv/docs", Funnel: true}))
	if web["t"].URL != "https://desktop.tail1234.ts.net/docs" || web["o"].Mode != Launch || strings.Join(web["o"].Argv, " ") != "xdg-open https://desktop.tail1234.ts.net/docs" {
		t.Fatalf("web = %+v", web)
	}
	if strings.Join(web["D"].Op.Args(), " ") != "serve --https=443 --set-path=/docs off" || !strings.Contains(web["D"].Risk, "Funnel") {
		t.Fatalf("disable = %+v", web["D"])
	}
	tcp := byKey(Serve(c, tailscale.ServeRoute{Proto: "tcp", Port: 5432, Target: "127.0.0.1:5432"}))
	if tcp["t"].Addr != "100.80.0.10:5432" || tcp["o"].Label != "" || strings.Join(tcp["D"].Op.Args(), " ") != "serve --tcp=5432 off" {
		t.Fatalf("tcp = %+v", tcp)
	}
	tcpFunnel := byKey(Serve(c, tailscale.ServeRoute{Proto: "tcp", Host: "desktop.tail1234.ts.net", Port: 8443, Target: "127.0.0.1:8443", Funnel: true}))
	if !strings.Contains(tcpFunnel["D"].Risk, "desktop.tail1234.ts.net:8443") || !strings.Contains(tcpFunnel["D"].Risk, "Funnel") {
		t.Fatalf("tcp funnel disable risk = %q", tcpFunnel["D"].Risk)
	}
	if mac := byKey(Serve(Context{Snap: c.Snap, GOOS: "darwin"}, tailscale.ServeRoute{Proto: "http", Host: "h", Port: 80, Path: "/"})); mac["o"].Argv[0] != "open" {
		t.Fatal("macOS should use open")
	}
}

func TestAccountActions(t *testing.T) {
	c := Context{Snap: snap(t)}
	cur := byKey(Account(c, tailscale.Account{ID: "a1b2", Login: "user@example.com", Selected: true}))
	if cur["w"].Label != "" || cur["L"].Kind != KindAccounts {
		t.Fatal("current account offers only reload")
	}
	other := byKey(Account(c, tailscale.Account{ID: "c3d4", Nickname: "Work", Login: "user@work.example", Tailnet: "work.example"}))
	if strings.Join(other["w"].Op.Args(), " ") != "switch c3d4" || other["w"].Label != "Switch to Work" ||
		other["w"].Kind != KindSwitch || other["w"].Subject != "c3d4" {
		t.Fatalf("switch = %+v", other["w"])
	}
	if bad := byKey(Account(c, tailscale.Account{ID: "--bad"})); bad["w"].Disabled == "" {
		t.Fatal("invalid account ids must disable switching")
	}
}

func TestInboxFileActionsAndUniqueDest(t *testing.T) {
	c := Context{Snap: snap(t)}
	acts := byKey(InboxFile(c, tailscale.WaitingFile{Name: "report #1.pdf", Size: 2048}))
	if acts["s"].Input == nil || acts["s"].Input.Kind != InputDir {
		t.Fatalf("receive should ask for a folder: %+v", acts["s"])
	}
	if acts["S"].Input == nil || acts["S"].Input.Kind != InputDir {
		t.Fatalf("save copy should ask for a folder: %+v", acts["S"])
	}
	if strings.Join(acts["D"].Op.Args(), " ") != "debug localapi DELETE /localapi/v0/files/report%20%231.pdf" || !acts["D"].Confirm {
		t.Fatalf("delete = %+v", acts["D"])
	}
	if acts["I"].Op.Name() != "list-inbox" {
		t.Fatalf("refresh = %+v", acts["I"])
	}

	dir := t.TempDir()
	recv, err := acts["s"].Input.Complete(dir)
	if err != nil {
		t.Fatal(err)
	}
	wantDest := filepath.Join(dir, "report #1.pdf")
	if recv.Mode != Elevated || !recv.Confirm || !recv.Long || recv.StdoutFile != wantDest ||
		strings.Join(recv.Op.Args(), " ") != "debug localapi GET /localapi/v0/files/report%20%231.pdf" ||
		recv.FollowUp == nil || recv.FollowUp.Op.Name() != "delete-inbox-file" {
		t.Fatalf("receive plan = %+v", recv)
	}

	// Existing file causes non-clobbering rename in the plan.
	if err := os.WriteFile(wantDest, []byte("existing"), 0o600); err != nil {
		t.Fatal(err)
	}
	copyAct, err := acts["S"].Input.Complete("'" + dir + "'\n")
	if err != nil {
		t.Fatal(err)
	}
	if copyAct.StdoutFile != filepath.Join(dir, "report #1 (1).pdf") || copyAct.FollowUp != nil || !strings.Contains(copyAct.Effect, "renamed") {
		t.Fatalf("save copy plan = %+v", copyAct)
	}

	// Invalid file names disable save and delete.
	bad := byKey(InboxFile(c, tailscale.WaitingFile{Name: "../evil"}))
	if bad["s"].Disabled == "" || bad["S"].Disabled == "" || bad["D"].Disabled == "" {
		t.Fatalf("invalid file name must disable actions: %+v", bad)
	}
	for _, badDir := range []string{"", wantDest, filepath.Join(dir, "missing")} {
		if _, err := acts["s"].Input.Complete(badDir); err == nil {
			t.Errorf("Complete(%q) should fail", badDir)
		}
	}
}

func TestOverTailnet(t *testing.T) {
	cases := map[string]bool{
		"100.80.0.30 51234 100.80.0.10 22":              true,
		"fd7a:115c:a1e0::1e 51234 fd7a:115c:a1e0::a 22": true,
		"192.168.1.44 51234 192.168.1.10 22":            false,
		"":                                              false,
		"garbage":                                       false,
	}
	for in, want := range cases {
		if got := OverTailnet(in); got != want {
			t.Errorf("OverTailnet(%q) = %v", in, got)
		}
	}
}
