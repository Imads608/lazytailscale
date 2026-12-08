package ui

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"

	"github.com/Imads608/lazytailscale/internal/elevate"
	"github.com/Imads608/lazytailscale/internal/run"
	"github.com/Imads608/lazytailscale/internal/tailscale"
)

const bin = "/usr/bin/tailscale"

var now = time.Date(2026, 9, 24, 12, 0, 0, 0, time.UTC)

func readFixture(t *testing.T, name string) []byte {
	t.Helper()
	b, err := os.ReadFile(filepath.Join("..", "tailscale", "testdata", name))
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func fixtureSnapshot(t *testing.T) tailscale.Snapshot {
	t.Helper()
	s, err := tailscale.ParseStatus(readFixture(t, "status.json"))
	if err != nil {
		t.Fatal(err)
	}
	if s.Serve, err = tailscale.ParseServe(readFixture(t, "serve.json")); err != nil {
		t.Fatal(err)
	}
	s.TakenAt = now
	return s
}

type fakeSource struct {
	mu       sync.Mutex
	snap     tailscale.Snapshot
	err      error
	accounts []tailscale.Account
	accErr   error
	reads    int
}

func (f *fakeSource) Snapshot(context.Context) (tailscale.Snapshot, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.reads++
	return f.snap, f.err
}

func (f *fakeSource) Accounts(context.Context) ([]tailscale.Account, error) {
	return f.accounts, f.accErr
}

type response struct {
	out, errOut string
	err         error
}

type fakeRunner struct {
	mu    sync.Mutex
	calls []string
	stdin []string
	resp  map[string]response
}

func (r *fakeRunner) Run(_ context.Context, c run.Command) ([]byte, []byte, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	key := c.Name + " " + strings.Join(c.Args, " ")
	r.calls = append(r.calls, key)
	if c.Stdin != nil {
		b, _ := io.ReadAll(c.Stdin)
		r.stdin = append(r.stdin, string(b))
	}
	x, ok := r.resp[key]
	if !ok {
		return nil, []byte("unexpected command"), fmt.Errorf("unexpected command %s", key)
	}
	return []byte(x.out), []byte(x.errOut), x.err
}

type harness struct {
	t        *testing.T
	m        *Model
	src      *fakeSource
	runner   *fakeRunner
	launched []string
	msgs     []tea.Msg
}

func newHarness(t *testing.T) *harness {
	t.Helper()
	src := &fakeSource{snap: fixtureSnapshot(t), accErr: errors.New("Access denied")}
	r := &fakeRunner{resp: map[string]response{}}
	h := &harness{t: t, src: src, runner: r}
	m := New(Config{
		Source: src,
		Exec: &Executor{Bin: bin, Runner: r, Elev: elevate.Elevator{Method: elevate.Sudo, Bin: bin},
			Launch: func(argv []string) error { h.launched = append(h.launched, strings.Join(argv, " ")); return nil }},
		Interval: time.Millisecond,
		GOOS:     "linux",
		Now:      func() time.Time { return now },
	})
	h.m = m
	h.m.Update(tea.WindowSizeMsg{Width: 120, Height: 34})
	h.drive(m.Init())
	if !m.loaded {
		t.Fatal("initial snapshot not loaded")
	}
	return h
}

// drive runs commands synchronously, feeding their messages back into the
// model. Ticks are not followed, so refresh loops terminate.
func (h *harness) drive(cmd tea.Cmd) {
	h.t.Helper()
	queue := []tea.Cmd{cmd}
	for steps := 0; len(queue) > 0; steps++ {
		if steps > 200 {
			h.t.Fatal("command loop did not settle")
		}
		c := queue[0]
		queue = queue[1:]
		if c == nil {
			continue
		}
		switch msg := c().(type) {
		case nil, tickMsg:
		case tea.BatchMsg:
			queue = append(queue, msg...)
		default:
			h.msgs = append(h.msgs, msg)
			_, next := h.m.Update(msg)
			queue = append(queue, next)
		}
	}
}

func key(k string) tea.KeyPressMsg {
	named := map[string]tea.KeyPressMsg{
		"enter": {Code: tea.KeyEnter}, "esc": {Code: tea.KeyEscape}, "tab": {Code: tea.KeyTab},
		"shift+tab": {Code: tea.KeyTab, Mod: tea.ModShift}, "down": {Code: tea.KeyDown}, "up": {Code: tea.KeyUp},
		"backspace": {Code: tea.KeyBackspace},
	}
	if m, ok := named[k]; ok {
		return m
	}
	return tea.KeyPressMsg{Code: []rune(k)[0], Text: k}
}

func (h *harness) press(keys ...string) {
	h.t.Helper()
	for _, k := range keys {
		_, cmd := h.m.Update(key(k))
		h.drive(cmd)
	}
}

func (h *harness) screen() string { return ansi.Strip(h.m.render()) }

func (h *harness) logText() string {
	var b strings.Builder
	for _, e := range h.m.log {
		b.WriteString(e.text + "\n")
		for _, d := range e.detail {
			b.WriteString("  " + d + "\n")
		}
	}
	return b.String()
}

func (h *harness) selectPeer(name string) {
	h.t.Helper()
	h.press("2", "g")
	for i := 0; i < len(h.m.snap.Peers); i++ {
		if n, _ := h.m.selection(); n == name {
			return
		}
		h.press("j")
	}
	h.t.Fatalf("peer %s not found", name)
}

func assertDims(t *testing.T, out string, w, h int) {
	t.Helper()
	lines := strings.Split(out, "\n")
	if len(lines) != h {
		t.Fatalf("got %d lines, want %d", len(lines), h)
	}
	for i, l := range lines {
		if got := ansi.StringWidth(l); got != w {
			t.Fatalf("line %d is %d cells wide, want %d: %q", i, got, w, ansi.Strip(l))
		}
	}
}

func TestInitialRender(t *testing.T) {
	h := newHarness(t)
	out := h.screen()
	for _, want := range []string{"[1] Status", "● Running  desktop", "[2] Peers 3/4", "raspberrypi", "exit-ca (exit)",
		"[3] Serve", ":443/docs", "[4] Accounts", "user@example.com", "L load all accounts", "Command log", "▲ 1 health warning"} {
		if !strings.Contains(out, want) {
			t.Errorf("screen missing %q\n%s", want, out)
		}
	}
}

func TestRenderFitsExactlyAtManySizes(t *testing.T) {
	h := newHarness(t)
	for _, sz := range [][2]int{{80, 24}, {60, 16}, {100, 20}, {120, 34}, {220, 60}} {
		h.m.Update(tea.WindowSizeMsg{Width: sz[0], Height: sz[1]})
		assertDims(t, h.m.render(), sz[0], sz[1])
		h.press("enter") // action menu overlay
		assertDims(t, h.m.render(), sz[0], sz[1])
		h.press("esc")
	}
}

func TestUsableAt80x24(t *testing.T) {
	h := newHarness(t)
	h.m.Update(tea.WindowSizeMsg{Width: 80, Height: 24})
	out := h.screen()
	for _, name := range []string{"raspberrypi", "work-laptop", "exit-ca (exit)", "pixel"} {
		if !strings.Contains(out, name) {
			t.Errorf("peer name %q truncated or missing at 80x24\n%s", name, out)
		}
	}
}

func TestTooSmall(t *testing.T) {
	h := newHarness(t)
	h.m.Update(tea.WindowSizeMsg{Width: 50, Height: 10})
	if !strings.Contains(h.screen(), "needs at least 60×16") {
		t.Fatal(h.screen())
	}
}

func TestSelectionStaysOnSameItemAcrossRefresh(t *testing.T) {
	h := newHarness(t)
	h.selectPeer("raspberrypi")

	s := fixtureSnapshot(t)
	s.Peers = append([]tailscale.Node{{ID: "nNEW", Name: "aardvark", Online: true}}, s.Peers...)
	h.m.Update(snapshotMsg{snap: s})
	if n, _ := h.m.selection(); n != "raspberrypi" {
		t.Fatalf("selection moved to %q after a peer was added above it", n)
	}

	var without []tailscale.Node
	for _, p := range s.Peers {
		if p.Name != "raspberrypi" {
			without = append(without, p)
		}
	}
	s.Peers = without
	h.m.Update(snapshotMsg{snap: s})
	if n, _ := h.m.selection(); n == "" || n == "raspberrypi" {
		t.Fatalf("selection = %q after the selected peer disappeared", n)
	}
}

func TestMutatingActionNeedsExplicitConfirmation(t *testing.T) {
	h := newHarness(t)
	h.runner.resp["sudo -n -- /usr/bin/tailscale down"] = response{}
	reads := h.src.reads
	h.press("1", "d")
	if h.m.pop == nil || h.m.pop.kind != popPlan {
		t.Fatal("disconnect should open a plan")
	}
	out := h.screen()
	for _, want := range []string{"Plan · Disconnect", "sudo /usr/bin/tailscale down", "root via sudo", "Risk"} {
		if !strings.Contains(out, want) {
			t.Errorf("plan missing %q\n%s", want, out)
		}
	}
	h.press("enter")
	if len(h.runner.calls) != 0 || h.m.pop == nil {
		t.Fatal("enter must not confirm a plan")
	}
	h.press("y")
	if got := strings.Join(h.runner.calls, ";"); got != "sudo -n -- /usr/bin/tailscale down" {
		t.Fatalf("calls = %s", got)
	}
	if h.src.reads <= reads {
		t.Fatal("state-changing actions must trigger a refresh")
	}
	if !strings.Contains(h.logText(), "$ sudo /usr/bin/tailscale down") || !strings.Contains(h.logText(), "Disconnect: done") {
		t.Fatalf("log = %s", h.logText())
	}
}

func TestCancelledPlanRunsNothing(t *testing.T) {
	h := newHarness(t)
	h.press("1", "d", "esc")
	if h.m.pop != nil || len(h.runner.calls) != 0 {
		t.Fatal("esc must cancel without running")
	}
}

func TestPasswordPromptHandsTerminalToSudo(t *testing.T) {
	h := newHarness(t)
	h.runner.resp["sudo -n -- /usr/bin/tailscale down"] = response{errOut: "sudo: a password is required\n", err: errors.New("exit status 1")}
	h.press("1", "d", "y")
	if !strings.Contains(h.logText(), "sudo needs your password") {
		t.Fatalf("log = %s", h.logText())
	}
	var handedOver bool
	for _, msg := range h.msgs {
		if strings.HasSuffix(fmt.Sprintf("%T", msg), "execMsg") {
			handedOver = true
		}
	}
	if !handedOver {
		t.Fatal("expected the terminal to be handed to sudo")
	}
}

func TestFailureSurfacesStderr(t *testing.T) {
	h := newHarness(t)
	h.runner.resp["sudo -n -- /usr/bin/tailscale down"] = response{errOut: "backend error: busy\nsecond detail line\n", err: errors.New("exit status 1")}
	h.press("1", "d", "y")
	log := h.logText()
	if !strings.Contains(log, "Disconnect: backend error: busy") || !strings.Contains(log, "second detail line") {
		t.Fatalf("log = %s", log)
	}
	if out := h.screen(); !strings.Contains(out, "second detail line") {
		t.Fatalf("stderr detail not visible:\n%s", out)
	}
}

func TestReadOnlyActionRunsImmediatelyAndUpdatesPeer(t *testing.T) {
	h := newHarness(t)
	h.runner.resp["/usr/bin/tailscale ping --c 5 --timeout 3s 100.80.0.20"] = response{out: string(readFixture(t, "ping_direct.txt"))}
	h.selectPeer("raspberrypi")
	h.press("p")
	if h.m.pop != nil {
		t.Fatal("ping should not need confirmation")
	}
	if p := h.m.pings["nPI2CNTRL"]; !p.Replied || !p.Direct {
		t.Fatalf("ping result = %+v", p)
	}
	out := h.screen()
	if !strings.Contains(out, "3.4ms") || !strings.Contains(out, "Last ping") {
		t.Fatalf("ping latency not shown:\n%s", out)
	}
}

func TestRelayedPingCountsAsReplyDespiteExitStatus(t *testing.T) {
	h := newHarness(t)
	h.runner.resp["/usr/bin/tailscale ping --c 5 --timeout 3s 100.80.0.30"] = response{
		out: string(readFixture(t, "ping_relayed.txt")), errOut: "direct connection not established\n", err: errors.New("exit status 1")}
	h.selectPeer("pixel")
	h.press("p")
	if p := h.m.pings["nPHONE3CNTRL"]; !p.Replied || p.Direct {
		t.Fatalf("ping = %+v", p)
	}
	if !strings.Contains(h.logText(), "ping pixel: via DERP(sea) in 51ms") {
		t.Fatal(h.logText())
	}
}

func TestDisabledActionExplainsWhy(t *testing.T) {
	h := newHarness(t)
	h.selectPeer("work-laptop")
	h.press("f")
	if h.m.pop != nil || !strings.Contains(h.logText(), "Send file (Taildrop) is unavailable: peer is offline") {
		t.Fatalf("pop=%v log=%s", h.m.pop, h.logText())
	}
}

func TestMenuPlanAndBack(t *testing.T) {
	h := newHarness(t)
	h.selectPeer("raspberrypi")
	h.press("enter")
	if h.m.pop == nil || h.m.pop.kind != popMenu || !strings.Contains(h.screen(), "Actions · raspberrypi") {
		t.Fatal("enter should open the action menu")
	}
	h.press("e")
	if h.m.pop.kind != popPlan || !strings.Contains(h.screen(), "sudo /usr/bin/tailscale set --exit-node=100.80.0.20") {
		t.Fatalf("exit node plan missing:\n%s", h.screen())
	}
	h.press("esc")
	if h.m.pop == nil || h.m.pop.kind != popMenu {
		t.Fatal("esc from a plan should return to the menu")
	}
	h.press("esc")
	if h.m.pop != nil {
		t.Fatal("esc should close the menu")
	}
}

func TestCopyUsesClipboard(t *testing.T) {
	h := newHarness(t)
	h.selectPeer("raspberrypi")
	h.press("c")
	if !strings.Contains(h.logText(), "Copy IP: copied 100.80.0.20") || len(h.runner.calls) != 0 {
		t.Fatalf("log=%s calls=%v", h.logText(), h.runner.calls)
	}
}

func TestFilterPeers(t *testing.T) {
	h := newHarness(t)
	h.press("/", "p", "i", "x", "enter")
	if ps := h.m.peers(); len(ps) != 1 || ps[0].Name != "pixel" {
		t.Fatalf("filtered peers = %v", ps)
	}
	if !strings.Contains(h.screen(), "[2] Peers 3/4 /pix") {
		t.Fatal(h.screen())
	}
	h.press("esc")
	if len(h.m.peers()) != 4 {
		t.Fatal("esc should clear the filter")
	}
}

func TestLoadAccountsWithElevation(t *testing.T) {
	h := newHarness(t)
	h.runner.resp["sudo -n -- /usr/bin/tailscale switch --list --json"] = response{out: string(readFixture(t, "accounts.json"))}
	h.press("4", "L")
	if h.m.pop == nil || h.m.pop.kind != popPlan {
		t.Fatal("loading accounts uses root, so it must show a plan")
	}
	h.press("y")
	if !h.m.accountsLoaded || len(h.m.accounts) != 2 {
		t.Fatalf("accounts = %+v", h.m.accounts)
	}
	h.press("j")
	if !strings.Contains(h.screen(), "Work") {
		t.Fatal(h.screen())
	}
	h.press("w")
	if h.m.pop == nil || !strings.Contains(h.screen(), "sudo /usr/bin/tailscale switch c3d4") {
		t.Fatalf("switch plan missing:\n%s", h.screen())
	}
}

func TestSendFileAsksForPathThenPlans(t *testing.T) {
	h := newHarness(t)
	path := filepath.Join(t.TempDir(), "notes.txt")
	if err := os.WriteFile(path, []byte("hi"), 0o600); err != nil {
		t.Fatal(err)
	}
	h.runner.resp["sudo -n -- /usr/bin/tailscale file cp --name=notes.txt - 100.80.0.20:"] = response{}
	h.selectPeer("raspberrypi")
	h.press("f")
	if h.m.pop == nil || h.m.pop.kind != popInput {
		t.Fatal("send file should ask for a path")
	}
	h.press("enter")
	if !strings.Contains(h.screen(), "enter a file path") {
		t.Fatal("empty path should be rejected inline")
	}
	h.drive(func() tea.Msg { return tea.PasteMsg{Content: path} })
	h.press("enter")
	if h.m.pop == nil || h.m.pop.kind != popPlan || !strings.Contains(h.screen(), "notes.txt (2 B)") {
		t.Fatalf("expected a plan:\n%s", h.screen())
	}
	if cmd, _ := h.m.cfg.Exec.Describe(h.m.pop.plan); cmd != "sudo /usr/bin/tailscale file cp --name=notes.txt - 100.80.0.20: < "+path {
		t.Fatalf("plan command = %q", cmd)
	}
	h.press("y")
	if len(h.runner.calls) != 1 || !strings.Contains(h.logText(), "Send file (Taildrop): done") {
		t.Fatalf("calls=%v log=%s", h.runner.calls, h.logText())
	}
	if len(h.runner.stdin) != 1 || h.runner.stdin[0] != "hi" {
		t.Fatalf("file contents must be streamed on stdin, got %q", h.runner.stdin)
	}
}

func TestSwitchingAccountsMovesTheCheckmark(t *testing.T) {
	h := newHarness(t)
	h.runner.resp["sudo -n -- /usr/bin/tailscale switch --list --json"] = response{out: string(readFixture(t, "accounts.json"))}
	h.runner.resp["sudo -n -- /usr/bin/tailscale switch c3d4"] = response{out: "Switching to account \"c3d4\"\n"}
	h.press("4", "L", "y", "j", "w", "y")
	if h.m.accounts[0].Selected || !h.m.accounts[1].Selected {
		t.Fatalf("accounts after switch = %+v", h.m.accounts)
	}
	if _, acts := h.m.selection(); len(acts) != 1 || acts[0].Key != "L" {
		t.Fatalf("the new current account should only offer reload, got %+v", acts)
	}
	h.press("k")
	if _, acts := h.m.selection(); acts[0].Key != "w" {
		t.Fatal("the previous account should now offer switching back")
	}
}

func TestNeedsLoginShowsURLAndOpensIt(t *testing.T) {
	h := newHarness(t)
	s := fixtureSnapshot(t)
	s.Backend, s.AuthURL = "NeedsLogin", "https://login.tailscale.com/a/abc123"
	h.m.Update(snapshotMsg{snap: s})
	out := h.screen()
	if !strings.Contains(out, "login required") || !strings.Contains(out, "● NeedsLogin") {
		t.Fatal(out)
	}
	h.press("1")
	if !strings.Contains(h.screen(), "https://login.tailscale.com/a/abc123") {
		t.Fatal(h.screen())
	}
	h.press("o")
	if len(h.launched) != 1 || h.launched[0] != "xdg-open https://login.tailscale.com/a/abc123" || len(h.runner.calls) != 0 {
		t.Fatalf("launched=%v calls=%v", h.launched, h.runner.calls)
	}
}

func TestOpenRouteLaunchesDetached(t *testing.T) {
	h := newHarness(t)
	h.press("3", "j")
	h.press("o")
	if len(h.launched) != 1 || h.launched[0] != "xdg-open https://desktop.tail1234.ts.net/" || len(h.runner.calls) != 0 {
		t.Fatalf("launched=%v calls=%v", h.launched, h.runner.calls)
	}
	if !strings.Contains(h.logText(), "Open in browser: opened https://desktop.tail1234.ts.net/") {
		t.Fatal(h.logText())
	}
}

func TestUnreachableDaemonIsReportedOnce(t *testing.T) {
	h := newHarness(t)
	h.src.err = errors.New("failed to connect to local tailscaled")
	h.press("r")
	h.press("r")
	if n := strings.Count(h.logText(), "cannot read Tailscale state"); n != 1 {
		t.Fatalf("error logged %d times", n)
	}
	if !strings.Contains(h.screen(), "tailscaled unreachable") {
		t.Fatal(h.screen())
	}
	h.src.err = nil
	h.press("r")
	if !strings.Contains(h.logText(), "reading Tailscale state again") {
		t.Fatal(h.logText())
	}
}

func TestStaleTicksAreIgnored(t *testing.T) {
	h := newHarness(t)
	reads := h.src.reads
	_, cmd := h.m.Update(tickMsg{gen: h.m.gen - 1})
	if cmd != nil || h.src.reads != reads {
		t.Fatal("a tick from an old refresh chain must not start another fetch")
	}
}

func TestHelpPopup(t *testing.T) {
	h := newHarness(t)
	h.press("?")
	if !strings.Contains(h.screen(), "Navigation") {
		t.Fatal(h.screen())
	}
	h.press("esc")
	if h.m.pop != nil {
		t.Fatal("esc closes help")
	}
}

func TestPostMutationRefreshQueuesWhenFetchInFlight(t *testing.T) {
	h := newHarness(t)
	h.runner.resp["sudo -n -- /usr/bin/tailscale down"] = response{}
	// Simulate a periodic snapshot already in flight when the mutation finishes.
	inFlight := h.m.fetch()
	if inFlight == nil || !h.m.fetching {
		t.Fatal("expected fetch in flight")
	}
	readsBefore := h.src.reads
	h.press("1", "d", "y")
	if !h.m.refreshPending {
		t.Fatal("Refresh action completing mid-fetch must queue a trailing refresh")
	}
	if h.src.reads != readsBefore {
		t.Fatalf("expected no overlapping fetch, got %d reads", h.src.reads-readsBefore)
	}
	// Deliver the pre-mutation snapshot; the trailing refresh must run next.
	s := fixtureSnapshot(t)
	s.Backend = "Stopped"
	h.src.snap = s
	h.drive(inFlight)
	if h.m.refreshPending || h.m.fetching {
		t.Fatalf("expected trailing fetch to settle, pending=%v fetching=%v", h.m.refreshPending, h.m.fetching)
	}
	if h.src.reads != readsBefore+2 {
		t.Fatalf("reads = %d, want %d (in-flight + trailing)", h.src.reads, readsBefore+2)
	}
	if h.m.snap.Backend != "Stopped" {
		t.Fatalf("backend = %q, want Stopped from trailing refresh", h.m.snap.Backend)
	}
}

func TestOpenPlanCancelledWhenStateChanges(t *testing.T) {
	t.Run("exit node changed externally", func(t *testing.T) {
		h := newHarness(t)
		h.press("1", "x")
		if h.m.pop == nil || h.m.pop.kind != popPlan || !strings.Contains(h.screen(), "exit-ca") {
			t.Fatalf("expected clear exit-node plan:\n%s", h.screen())
		}
		s := fixtureSnapshot(t)
		for i := range s.Peers {
			s.Peers[i].ExitNode = s.Peers[i].Name == "raspberrypi"
		}
		h.m.Update(snapshotMsg{snap: s})
		if h.m.pop != nil {
			t.Fatal("plan must be cancelled when the active exit node changes")
		}
		if !strings.Contains(h.logText(), "cancelled Stop using exit node plan") {
			t.Fatalf("log = %s", h.logText())
		}
		h.press("y")
		if len(h.runner.calls) != 0 {
			t.Fatalf("cancelled plan must not run on y, calls=%v", h.runner.calls)
		}
	})

	t.Run("serve route changed externally", func(t *testing.T) {
		h := newHarness(t)
		h.press("3", "j", "D") // :443/
		if h.m.pop == nil || h.m.pop.kind != popPlan {
			t.Fatal("expected disable route plan")
		}
		s := fixtureSnapshot(t)
		s.Serve[1].Target = "http://127.0.0.1:9000"
		h.m.Update(snapshotMsg{snap: s})
		if h.m.pop != nil {
			t.Fatal("plan must be cancelled when the Serve route target changes")
		}
		h.press("y")
		if len(h.runner.calls) != 0 {
			t.Fatalf("cancelled plan must not run on y, calls=%v", h.runner.calls)
		}
	})

	t.Run("routine refresh keeps unchanged plan open", func(t *testing.T) {
		h := newHarness(t)
		h.runner.resp["sudo -n -- /usr/bin/tailscale down"] = response{}
		h.press("1", "d")
		s := fixtureSnapshot(t)
		s.Peers[0].RxBytes += 1024
		s.TakenAt = now.Add(3 * time.Second)
		h.m.Update(snapshotMsg{snap: s})
		if h.m.pop == nil || h.m.pop.kind != popPlan {
			t.Fatal("unchanged snapshot should not disrupt an open plan")
		}
		h.press("y")
		if len(h.runner.calls) != 1 {
			t.Fatalf("expected plan to execute on y, calls=%v", h.runner.calls)
		}
	})
}

func TestDescribeAndLogUseConfiguredTailscaleBinary(t *testing.T) {
	const customBin = "/opt/tailscale/bin/tailscale"
	h := newHarness(t)
	h.m.cfg.Exec.Bin = customBin
	h.m.cfg.Exec.Elev.Bin = customBin
	h.runner.resp[customBin+" ping --c 5 --timeout 3s 100.80.0.20"] = response{out: string(readFixture(t, "ping_direct.txt"))}
	h.runner.resp[customBin+" netcheck"] = response{out: string(readFixture(t, "netcheck.txt"))}

	h.selectPeer("raspberrypi")
	h.press("p")
	h.press("1", "n")

	log := h.logText()
	for _, want := range []string{
		"$ " + customBin + " ping --c 5 --timeout 3s 100.80.0.20",
		"$ " + customBin + " netcheck",
	} {
		if !strings.Contains(log, want) {
			t.Errorf("log missing %q:\n%s", want, log)
		}
	}
	if strings.Contains(log, "$ tailscale ") {
		t.Errorf("log leaked unsubstituted tailscale placeholder:\n%s", log)
	}
}

func TestNoEmojiCapableGlyphs(t *testing.T) {
	h := newHarness(t)
	h.runner.resp["/usr/bin/tailscale ping --c 5 --timeout 3s 100.80.0.20"] = response{out: string(readFixture(t, "ping_direct.txt"))}
	h.runner.resp["sudo -n -- /usr/bin/tailscale down"] = response{errOut: "backend error\n", err: errors.New("exit status 1")}

	h.src.snap.Health = nil
	h.selectPeer("raspberrypi")
	h.press("p")
	h.press("1", "d", "y")

	out := h.m.render()
	assertDims(t, out, 120, 34)
	stripped := ansi.Strip(out)
	if strings.ContainsAny(stripped, "✔✖") {
		t.Fatalf("screen contains emoji-capable glyph:\n%s", stripped)
	}
	for _, want := range []string{"✓ no health warnings", "✓ user@example.com", "✓ ping raspberrypi:", "✗ Disconnect:"} {
		if !strings.Contains(stripped, want) {
			t.Fatalf("expected %q in screen:\n%s", want, stripped)
		}
	}
}

func TestTCPFunnelRouteShowsExposureAndWarning(t *testing.T) {
	h := newHarness(t)
	h.press("3", "G") // :8443 tcp funnel
	out := h.screen()
	if !strings.Contains(out, "desktop.tail1234.ts.net") || !strings.Contains(out, "on · reachable from the public internet") {
		t.Fatalf("TCP funnel details missing public exposure:\n%s", out)
	}
	h.press("D")
	plan := h.screen()
	if h.m.pop == nil || h.m.pop.kind != popPlan || !strings.Contains(plan, "public via Funnel") {
		t.Fatalf("TCP funnel disable plan missing public warning:\n%s", plan)
	}
}
