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
	inbox    []tailscale.WaitingFile
	inboxErr error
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

func (f *fakeSource) Inbox(context.Context) ([]tailscale.WaitingFile, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.inbox, f.inboxErr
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
	seq   map[string][]response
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
	var x response
	var ok bool
	if q := r.seq[key]; len(q) > 0 {
		x, r.seq[key], ok = q[0], q[1:], true
	} else {
		x, ok = r.resp[key]
	}
	if !ok {
		return nil, []byte("unexpected command"), fmt.Errorf("unexpected command %s", key)
	}
	if c.Stdout != nil {
		_, _ = c.Stdout.Write([]byte(x.out))
		return nil, []byte(x.errOut), x.err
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
	src := &fakeSource{snap: fixtureSnapshot(t), accErr: errors.New("Access denied"), inboxErr: errors.New("file access denied")}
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

func TestPasswordPromptInTUIForSudo(t *testing.T) {
	h := newHarness(t)
	h.runner.seq = map[string][]response{
		"sudo -n -- /usr/bin/tailscale down": {
			{errOut: "sudo: a password is required\n", err: errors.New("exit status 1")},
		},
		"sudo -S -p  -- /usr/bin/tailscale down": {
			{errOut: "Sorry, try again.\nsudo: 1 incorrect password attempt\n", err: errors.New("exit status 1")},
			{},
		},
	}

	h.press("1", "d", "y")
	if h.m.pop == nil || h.m.pop.kind != popPassword {
		t.Fatalf("sudo should open inline password prompt, got %+v", h.m.pop)
	}
	if !strings.Contains(h.screen(), "Authenticate · Disconnect") || !strings.Contains(h.screen(), "sudo /usr/bin/tailscale down") {
		t.Fatalf("password prompt missing command context:\n%s", h.screen())
	}

	// Empty submission rejected inline without calling sudo.
	h.press("enter")
	if !strings.Contains(h.screen(), "enter your password") {
		t.Fatalf("empty password should warn inline:\n%s", h.screen())
	}

	// Typed password must be masked and never appear in the rendered screen.
	h.press("b", "a", "d")
	screen := h.screen()
	if strings.Contains(screen, "bad") || !strings.Contains(screen, "***") {
		t.Fatalf("password must be masked in screen:\n%s", screen)
	}
	assertDims(t, h.m.render(), 120, 34)

	// Wrong password keeps prompt open with inline error.
	h.press("enter")
	if h.m.pop == nil || h.m.pop.kind != popPassword || !strings.Contains(h.screen(), "incorrect password") {
		t.Fatalf("wrong password should stay open for retry:\n%s", h.screen())
	}

	// Correct password succeeds, closes popup, never logs the secret, and resets running count.
	h.press("s", "e", "c", "r", "e", "t", "enter")
	if h.m.pop != nil || h.m.running != 0 {
		t.Fatalf("expected clean finish, pop=%+v running=%d", h.m.pop, h.m.running)
	}
	if !strings.Contains(h.logText(), "Disconnect: done") {
		t.Fatalf("log = %s", h.logText())
	}
	if strings.Contains(h.logText(), "secret") || strings.Contains(h.logText(), "bad") {
		t.Fatalf("password must never appear in log: %s", h.logText())
	}
	if len(h.runner.stdin) != 2 || h.runner.stdin[0] != "bad\n" || h.runner.stdin[1] != "secret\n" {
		t.Fatalf("stdin = %q", h.runner.stdin)
	}
}

func TestPasswordPromptCancelResetsRunning(t *testing.T) {
	h := newHarness(t)
	h.runner.resp["sudo -n -- /usr/bin/tailscale down"] = response{errOut: "sudo: a password is required\n", err: errors.New("exit status 1")}
	h.press("1", "d", "y")
	if h.m.pop == nil || h.m.pop.kind != popPassword || h.m.running != 1 {
		t.Fatalf("expected password prompt with running=1, pop=%+v running=%d", h.m.pop, h.m.running)
	}
	h.press("esc")
	if h.m.pop != nil || h.m.running != 0 || !strings.Contains(h.logText(), "Disconnect: authentication cancelled") {
		t.Fatalf("cancel failed: pop=%+v running=%d log=%s", h.m.pop, h.m.running, h.logText())
	}
}

func TestSendFileInTUIPasswordValidatesThenStreamsFile(t *testing.T) {
	h := newHarness(t)
	dir := t.TempDir()
	path := filepath.Join(dir, "notes.txt")
	if err := os.WriteFile(path, []byte("file-body"), 0o600); err != nil {
		t.Fatal(err)
	}
	h.m.fileDir = dir
	h.runner.seq = map[string][]response{
		"sudo -n -- /usr/bin/tailscale file cp --name=notes.txt - 100.80.0.20:": {
			{errOut: "sudo: a password is required\n", err: errors.New("exit status 1")},
			{},
		},
		"sudo -v -S -p ": {
			{},
		},
	}

	h.selectPeer("raspberrypi")
	h.press("f", "enter", "y")
	if h.m.pop == nil || h.m.pop.kind != popPassword {
		t.Fatalf("expected password prompt for Taildrop send, got %+v", h.m.pop)
	}
	h.press("p", "w", "enter")
	if h.m.pop != nil || h.m.running != 0 || !strings.Contains(h.logText(), "Send file (Taildrop): done") {
		t.Fatalf("pop=%+v running=%d log=%s", h.m.pop, h.m.running, h.logText())
	}
	if len(h.runner.stdin) != 3 || h.runner.stdin[1] != "pw\n" || h.runner.stdin[2] != "file-body" {
		t.Fatalf("expected password sent to sudo -v and file streamed to tailscale, got %q", h.runner.stdin)
	}
}

func TestDoasHandsTerminalOver(t *testing.T) {
	h := newHarness(t)
	h.m.cfg.Exec.Elev.Method = elevate.Doas
	h.runner.resp["doas -n /usr/bin/tailscale down"] = response{errOut: "doas: Authorization required\n", err: errors.New("exit status 1")}
	h.press("1", "d", "y")
	if !strings.Contains(h.logText(), "doas needs your password") {
		t.Fatalf("log = %s", h.logText())
	}
	var handedOver bool
	for _, msg := range h.msgs {
		if strings.HasSuffix(fmt.Sprintf("%T", msg), "execMsg") {
			handedOver = true
		}
	}
	if !handedOver {
		t.Fatal("expected the terminal to be handed to doas")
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
	dir := t.TempDir()
	path := filepath.Join(dir, "notes.txt")
	if err := os.WriteFile(path, []byte("hi"), 0o600); err != nil {
		t.Fatal(err)
	}
	h.m.fileDir = dir
	h.runner.resp["sudo -n -- /usr/bin/tailscale file cp --name=notes.txt - 100.80.0.20:"] = response{}
	h.selectPeer("raspberrypi")
	h.press("f")
	if h.m.pop == nil || h.m.pop.kind != popFile {
		t.Fatalf("send file should open the file picker, got %+v", h.m.pop)
	}
	// Switch to manual path entry with 'i' and validate empty input + pasted path.
	h.press("i")
	if h.m.pop == nil || h.m.pop.kind != popInput {
		t.Fatal("i should open manual path input")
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

func TestFilePickerBrowseFilterHiddenAndRememberDir(t *testing.T) {
	root := t.TempDir()
	sub := filepath.Join(root, "docs")
	if err := os.Mkdir(sub, 0o755); err != nil {
		t.Fatal(err)
	}
	report := filepath.Join(sub, "report.pdf")
	secret := filepath.Join(sub, ".env")
	alpha := filepath.Join(root, "alpha.txt")
	for p, body := range map[string]string{report: "pdfdata", secret: "k=v", alpha: "a"} {
		if err := os.WriteFile(p, []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}

	h := newHarness(t)
	h.m.fileDir = root
	h.runner.resp["sudo -n -- /usr/bin/tailscale file cp --name=report.pdf - 100.80.0.20:"] = response{}
	h.selectPeer("raspberrypi")
	h.press("f")
	if h.m.pop == nil || h.m.pop.kind != popFile {
		t.Fatal("expected file picker")
	}

	// Verify exact dimensions with file picker open across sizes.
	for _, sz := range [][2]int{{60, 16}, {80, 24}, {120, 34}} {
		h.m.Update(tea.WindowSizeMsg{Width: sz[0], Height: sz[1]})
		assertDims(t, h.m.render(), sz[0], sz[1])
	}
	h.m.Update(tea.WindowSizeMsg{Width: 120, Height: 34})

	// Directories sort before files, so cursor 0 is docs/.
	if e, ok := h.m.pop.picker.selected(); !ok || !e.isDir || e.name != "docs" {
		t.Fatalf("first entry = %+v, want docs/", e)
	}
	// Enter docs/, check dotfiles are hidden by default.
	h.press("enter")
	if h.m.pop.picker.dir != sub {
		t.Fatalf("dir = %q, want %q", h.m.pop.picker.dir, sub)
	}
	if strings.Contains(h.screen(), ".env") {
		t.Fatalf("dotfiles should be hidden by default:\n%s", h.screen())
	}
	// Toggle dotfiles with '.', verify .env appears.
	h.press(".")
	if !strings.Contains(h.screen(), ".env") {
		t.Fatalf("expected .env after toggling hidden:\n%s", h.screen())
	}
	// Go up with 'h' and verify cursor lands back on docs/.
	h.press("h")
	if h.m.pop.picker.dir != root {
		t.Fatalf("dir after h = %q, want %q", h.m.pop.picker.dir, root)
	}
	if e, ok := h.m.pop.picker.selected(); !ok || e.name != "docs" {
		t.Fatalf("cursor after h = %+v, want docs", e)
	}
	// Re-enter docs/, filter for "rep", pick report.pdf.
	h.press("l", "/", "r", "e", "p", "enter")
	if vis := h.m.pop.picker.visible(); len(vis) != 1 || vis[0].name != "report.pdf" {
		t.Fatalf("filtered entries = %+v", vis)
	}
	h.press("enter")
	if h.m.pop == nil || h.m.pop.kind != popPlan || !strings.Contains(h.screen(), "report.pdf (7 B)") {
		t.Fatalf("expected plan for report.pdf:\n%s", h.screen())
	}
	// Esc from plan returns to the file picker, then enter + y sends it.
	h.press("esc")
	if h.m.pop == nil || h.m.pop.kind != popFile {
		t.Fatalf("esc from plan should return to file picker, got %+v", h.m.pop)
	}
	h.press("enter", "y")
	if len(h.runner.stdin) != 1 || h.runner.stdin[0] != "pdfdata" {
		t.Fatalf("stdin = %q, want pdfdata", h.runner.stdin)
	}
	// Next 'f' remembers the last directory (docs) and hidden toggle.
	h.press("f")
	if h.m.pop == nil || h.m.pop.kind != popFile || h.m.pop.picker.dir != sub || !h.m.pop.picker.showHidden {
		t.Fatalf("picker did not remember last dir/hidden: %+v", h.m.pop.picker)
	}
}

func TestFilePickerPasteDragAndDrop(t *testing.T) {
	root := t.TempDir()
	sub := filepath.Join(root, "dropdir")
	if err := os.Mkdir(sub, 0o755); err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(sub, "my photo.png")
	if err := os.WriteFile(file, []byte("PNG"), 0o600); err != nil {
		t.Fatal(err)
	}

	h := newHarness(t)
	h.m.fileDir = root
	h.selectPeer("raspberrypi")
	h.press("f")

	// Dropping a directory navigates into it.
	h.drive(func() tea.Msg { return tea.PasteMsg{Content: "'" + sub + "'\n"} })
	if h.m.pop == nil || h.m.pop.kind != popFile || h.m.pop.picker.dir != sub {
		t.Fatalf("dropping a directory should navigate into it: %+v", h.m.pop)
	}

	// Dropping a file:// URI jumps straight into the Plan popup.
	uri := "file://" + strings.ReplaceAll(file, " ", "%20") + "\n"
	h.drive(func() tea.Msg { return tea.PasteMsg{Content: uri} })
	if h.m.pop == nil || h.m.pop.kind != popPlan || h.m.pop.plan.StdinFile != file {
		t.Fatalf("dropping a file URI should open Plan for %q, got %+v", file, h.m.pop)
	}
}

func TestPathInputTabCompletion(t *testing.T) {
	root := t.TempDir()
	sub := filepath.Join(root, "reports")
	if err := os.Mkdir(sub, 0o755); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"report-a.txt", "report-b.txt"} {
		if err := os.WriteFile(filepath.Join(sub, name), []byte("x"), 0o600); err != nil {
			t.Fatal(err)
		}
	}

	h := newHarness(t)
	h.m.fileDir = root
	h.selectPeer("raspberrypi")
	h.press("f", "i")
	if h.m.pop == nil || h.m.pop.kind != popInput {
		t.Fatal("expected popInput")
	}

	// Single match completes directory with trailing '/'.
	h.press("r", "e", "p", "tab")
	if got := h.m.pop.input.Value(); got != "reports/" {
		t.Fatalf("after single-match tab = %q, want reports/", got)
	}
	// Multiple matches extend to longest common prefix and show candidates.
	h.press("tab")
	if got := h.m.pop.input.Value(); got != "reports/report-" {
		t.Fatalf("after LCP tab = %q, want reports/report-", got)
	}
	if !strings.Contains(h.screen(), "report-a.txt") || !strings.Contains(h.screen(), "report-b.txt") {
		t.Fatalf("expected candidates preview:\n%s", h.screen())
	}
	// Repeated Tab cycles candidates; enter resolves relative to picker baseDir.
	h.press("tab")
	if got := h.m.pop.input.Value(); got != "reports/report-a.txt" {
		t.Fatalf("after cycle tab 1 = %q", got)
	}
	h.press("tab")
	if got := h.m.pop.input.Value(); got != "reports/report-b.txt" {
		t.Fatalf("after cycle tab 2 = %q", got)
	}
	h.press("enter")
	want := filepath.Join(sub, "report-b.txt")
	if h.m.pop == nil || h.m.pop.kind != popPlan || h.m.pop.plan.StdinFile != want {
		t.Fatalf("expected plan for %q, got %+v", want, h.m.pop)
	}
}

func TestFilePickerCancelledWhenPeerGoesOffline(t *testing.T) {
	h := newHarness(t)
	h.m.fileDir = t.TempDir()
	h.selectPeer("raspberrypi")
	h.press("f")
	if h.m.pop == nil || h.m.pop.kind != popFile {
		t.Fatal("expected file picker")
	}

	s := fixtureSnapshot(t)
	for i := range s.Peers {
		if s.Peers[i].Name == "raspberrypi" {
			s.Peers[i].Online = false
			s.Peers[i].TaildropOK = false
		}
	}
	h.m.Update(snapshotMsg{snap: s})
	if h.m.pop != nil {
		t.Fatalf("file picker must close when peer goes offline, got %+v", h.m.pop)
	}
	if !strings.Contains(h.logText(), "cancelled File to send to raspberrypi: Tailscale state changed") {
		t.Fatalf("log = %s", h.logText())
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

func TestInboxCheckReceiveAndDelete(t *testing.T) {
	h := newHarness(t)
	destDir := t.TempDir()
	h.m.saveDir = destDir

	h.runner.resp["sudo -n -- /usr/bin/tailscale debug localapi GET /localapi/v0/files/"] = response{
		out:    `[{"Name":"photo.jpg","Size":6},{"Name":"notes.txt","Size":11}]`,
		errOut: "# doing request GET /localapi/v0/files/\n",
	}
	h.runner.resp["sudo -n -- /usr/bin/tailscale debug localapi GET /localapi/v0/files/notes.txt"] = response{
		out:    "hello inbox",
		errOut: "# doing request GET /localapi/v0/files/notes.txt\n",
	}
	h.runner.resp["sudo -n -- /usr/bin/tailscale debug localapi DELETE /localapi/v0/files/notes.txt"] = response{
		errOut: "# doing request DELETE /localapi/v0/files/notes.txt\n",
	}
	h.runner.resp["sudo -n -- /usr/bin/tailscale debug localapi DELETE /localapi/v0/files/photo.jpg"] = response{
		errOut: "# doing request DELETE /localapi/v0/files/photo.jpg\n",
	}

	// Initially [5] Inbox offers 'I check inbox'.
	if !strings.Contains(h.screen(), "[5] Inbox") || !strings.Contains(h.screen(), "I check inbox") {
		t.Fatalf("expected Inbox panel before loading:\n%s", h.screen())
	}

	// Press 5 -> I -> confirm plan with y.
	h.press("5", "I")
	if h.m.pop == nil || h.m.pop.kind != popPlan || !strings.Contains(h.screen(), "/localapi/v0/files/") {
		t.Fatalf("expected Check inbox plan:\n%s", h.screen())
	}
	h.press("y")
	if !h.m.inboxLoaded || len(h.m.inbox) != 2 {
		t.Fatalf("inbox = %+v loaded=%v", h.m.inbox, h.m.inboxLoaded)
	}
	if !strings.Contains(h.screen(), "[5] Inbox 2") || !strings.Contains(h.screen(), "notes.txt") {
		t.Fatalf("expected waiting files rendered:\n%s", h.screen())
	}

	// Receive notes.txt (sorted first): press s -> directory picker -> enter on '.' -> plan shows GET + Then DELETE -> y.
	h.press("s")
	if h.m.pop == nil || h.m.pop.kind != popFile || !h.m.pop.picker.dirOnly {
		t.Fatalf("expected directory picker, got %+v", h.m.pop)
	}
	if !strings.Contains(h.screen(), ". (save in this folder)") {
		t.Fatalf("expected save-here entry:\n%s", h.screen())
	}
	h.press("enter")
	if h.m.pop == nil || h.m.pop.kind != popPlan {
		t.Fatalf("expected Receive file plan, got %+v", h.m.pop)
	}
	planScreen := h.screen()
	if !strings.Contains(planScreen, "Then") || !strings.Contains(planScreen, "DELETE") ||
		!strings.Contains(planScreen, "/localapi/v0/files/notes.txt") {
		t.Fatalf("receive plan must show both GET and follow-up DELETE:\n%s", planScreen)
	}
	if followCmd, _ := h.m.cfg.Exec.Describe(*h.m.pop.plan.FollowUp); followCmd != "sudo /usr/bin/tailscale debug localapi DELETE /localapi/v0/files/notes.txt" {
		t.Fatalf("follow-up command = %q", followCmd)
	}
	// Verify exact dimensions with Inbox populated and Receive plan open at multiple sizes.
	for _, sz := range [][2]int{{60, 16}, {80, 24}, {120, 34}} {
		h.m.Update(tea.WindowSizeMsg{Width: sz[0], Height: sz[1]})
		assertDims(t, h.m.render(), sz[0], sz[1])
	}
	h.m.Update(tea.WindowSizeMsg{Width: 120, Height: 34})
	h.press("y")

	// Verify file was written as user with exact content, and removed from inbox.
	savedPath := filepath.Join(destDir, "notes.txt")
	got, err := os.ReadFile(savedPath)
	if err != nil || string(got) != "hello inbox" {
		t.Fatalf("saved file = %q err=%v; log:\n%s", got, err, h.logText())
	}
	if len(h.m.inbox) != 1 || h.m.inbox[0].Name != "photo.jpg" {
		t.Fatalf("expected notes.txt removed from inbox, got %+v", h.m.inbox)
	}

	// Delete photo.jpg directly without saving.
	h.press("D", "y")
	if len(h.m.inbox) != 0 || !strings.Contains(h.screen(), "no files waiting") {
		t.Fatalf("expected empty inbox after delete, got %+v\n%s", h.m.inbox, h.screen())
	}
}

func TestInboxReceiveFailureCleansStagingAndSkipsDelete(t *testing.T) {
	h := newHarness(t)
	destDir := t.TempDir()
	h.m.saveDir = destDir
	h.m.inbox = []tailscale.WaitingFile{{Name: "broken.bin", Size: 100}}
	h.m.inboxLoaded = true
	h.m.resync()

	h.runner.resp["sudo -n -- /usr/bin/tailscale debug localapi GET /localapi/v0/files/broken.bin"] = response{
		out:    "file not found\n",
		errOut: "# doing request GET /localapi/v0/files/broken.bin\n# Response status 404 Not Found\n404 Not Found\n",
		err:    errors.New("exit status 1"),
	}

	h.press("5", "s", "s", "y") // 5 -> s (receive) -> s (save here) -> y (confirm)

	entries, err := os.ReadDir(destDir)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 0 {
		t.Fatalf("failed receive must not leave target or staging files behind: %v", entries)
	}
	if len(h.runner.calls) != 1 {
		t.Fatalf("failed receive must not run follow-up DELETE, calls=%v", h.runner.calls)
	}
	if len(h.m.inbox) != 1 {
		t.Fatalf("file must remain in inbox when download fails, got %+v", h.m.inbox)
	}
	// Error log should skip '# doing request / # Response status' chatter and surface status + response body.
	if !strings.Contains(h.logText(), "Receive file: 404 Not Found: file not found") {
		t.Fatalf("unexpected error log:\n%s", h.logText())
	}
}

func TestInboxAutoLoadsForOperators(t *testing.T) {
	src := &fakeSource{
		snap:   fixtureSnapshot(t),
		accErr: errors.New("Access denied"),
		inbox:  []tailscale.WaitingFile{{Name: "doc.pdf", Size: 4096}},
	}
	r := &fakeRunner{resp: map[string]response{}}
	h := &harness{t: t, src: src, runner: r}
	h.m = New(Config{
		Source:   src,
		Exec:     &Executor{Bin: bin, Runner: r, Elev: elevate.Elevator{Method: elevate.None, Bin: bin}},
		Interval: time.Millisecond,
		GOOS:     "linux",
		Now:      func() time.Time { return now },
	})
	h.m.Update(tea.WindowSizeMsg{Width: 120, Height: 34})
	h.drive(h.m.Init())

	if !h.m.inboxLoaded || !h.m.inboxAutoPoll || len(h.m.inbox) != 1 {
		t.Fatalf("operator setup should auto-load inbox: loaded=%v auto=%v files=%+v", h.m.inboxLoaded, h.m.inboxAutoPoll, h.m.inbox)
	}
	if !strings.Contains(h.screen(), "[5] Inbox 1") || !strings.Contains(h.screen(), "doc.pdf") {
		t.Fatalf("expected auto-loaded inbox in screen:\n%s", h.screen())
	}
}
