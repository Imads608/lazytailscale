// Package ui is lazytailscale's Bubble Tea interface: lazygit-style panels on
// the left, the selection's details and a command log on the right.
package ui

import (
	"context"
	"fmt"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"charm.land/bubbles/v2/textinput"
	tea "charm.land/bubbletea/v2"

	"github.com/Imads608/lazytailscale/internal/actions"
	"github.com/Imads608/lazytailscale/internal/run"
	"github.com/Imads608/lazytailscale/internal/tailscale"
)

// Source reads Tailscale state without elevated privileges.
type Source interface {
	Snapshot(ctx context.Context) (tailscale.Snapshot, error)
	Accounts(ctx context.Context) ([]tailscale.Account, error)
	Inbox(ctx context.Context) ([]tailscale.WaitingFile, error)
}

type Config struct {
	Source      Source
	Exec        *Executor
	Interval    time.Duration // how often to re-read state
	OverTailnet bool          // this session itself arrives over Tailscale
	GOOS        string
	StartDir    string // initial directory for file pickers; empty uses cwd
	Now         func() time.Time
}

type panel int

const (
	pStatus panel = iota
	pPeers
	pServe
	pAccounts
	pInbox
	numPanels
)

var panelTitles = [numPanels]string{"Status", "Peers", "Serve", "Accounts", "Inbox"}

type entryKind int

const (
	eRun entryKind = iota
	eOK
	eFail
	eInfo
)

type logEntry struct {
	at     time.Time
	kind   entryKind
	text   string
	detail []string
}

type popKind int

const (
	popMenu popKind = iota
	popPlan
	popInput
	popFile
	popPassword
	popHelp
)

type planRef struct {
	panel       panel
	itemKey     string
	actionKey   string
	inputValue  string
	snapLogin   string
	snapTailnet string
}

type popup struct {
	kind       popKind
	title      string
	acts       []actions.Action
	cursor     int
	notice     string
	plan       actions.Action
	ref        planRef
	input      textinput.Model
	spec       *actions.Input
	inputErr   string
	busy       bool
	picker     *filePicker
	baseDir    string
	homeDir    string
	tabMatches []string
	tabBase    string
	tabIdx     int
	tabNotice  string
	back       *popup
}

type tickMsg struct{ gen int }
type snapshotMsg struct {
	snap tailscale.Snapshot
	err  error
}
type accountsMsg struct {
	accounts []tailscale.Account
	err      error
}
type inboxMsg struct {
	files []tailscale.WaitingFile
	err   error
}

// Model is the root Bubble Tea model.
type Model struct {
	cfg  Config
	w, h int

	snap           tailscale.Snapshot
	loaded         bool
	snapErr        string
	fetching       bool
	refreshPending bool
	gen            int

	netcheck       *tailscale.Netcheck
	pings          map[string]tailscale.Ping
	accounts       []tailscale.Account
	accountsLoaded bool
	inbox          []tailscale.WaitingFile
	inboxLoaded    bool
	inboxAutoPoll  bool

	focus  panel
	cursor [numPanels]int
	selKey [numPanels]string

	filter    string
	filtering bool
	filterIn  textinput.Model

	fileDir    string
	saveDir    string
	showHidden bool

	log     []logEntry
	running int
	pop     *popup
}

func New(cfg Config) *Model {
	if cfg.Interval <= 0 {
		cfg.Interval = 3 * time.Second
	}
	if cfg.Now == nil {
		cfg.Now = time.Now
	}
	m := &Model{cfg: cfg, pings: map[string]tailscale.Ping{}, focus: pPeers, fileDir: cfg.StartDir}
	m.filterIn = newInput("/", "filter peers")
	return m
}

// newInput builds a text input with a static cursor, so no blink timer runs.
func newInput(prompt, placeholder string) textinput.Model {
	in := textinput.New()
	in.Prompt, in.Placeholder = prompt, placeholder
	st := in.Styles()
	st.Cursor.Blink = false
	in.SetStyles(st)
	return in
}

func (m *Model) Init() tea.Cmd {
	return tea.Batch(m.fetch(), m.quietAccounts(), m.quietInbox())
}

func (m *Model) fetch() tea.Cmd {
	if m.fetching {
		return nil
	}
	m.fetching = true
	src := m.cfg.Source
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		s, err := src.Snapshot(ctx)
		return snapshotMsg{snap: s, err: err}
	}
}

// requestRefresh starts a snapshot immediately, or queues one trailing fetch
// when another snapshot is already in flight.
func (m *Model) requestRefresh() tea.Cmd {
	if m.fetching {
		m.refreshPending = true
		return nil
	}
	return m.fetch()
}

func (m *Model) quietAccounts() tea.Cmd {
	src := m.cfg.Source
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		a, err := src.Accounts(ctx)
		return accountsMsg{accounts: a, err: err}
	}
}

func (m *Model) quietInbox() tea.Cmd {
	src := m.cfg.Source
	return func() tea.Msg {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		files, err := src.Inbox(ctx)
		return inboxMsg{files: files, err: err}
	}
}

func (m *Model) addLog(kind entryKind, text string, detail ...string) {
	m.log = append(m.log, logEntry{at: m.cfg.Now(), kind: kind, text: text, detail: detail})
	if len(m.log) > 500 {
		m.log = m.log[len(m.log)-500:]
	}
}

func (m *Model) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		m.w, m.h = msg.Width, msg.Height
	case tickMsg:
		if msg.gen == m.gen {
			return m, m.fetch()
		}
	case snapshotMsg:
		return m, m.onSnapshot(msg)
	case accountsMsg:
		if msg.err == nil {
			m.accounts, m.accountsLoaded = msg.accounts, true
			m.resync()
			m.reconcilePopup()
		}
	case inboxMsg:
		if msg.err == nil {
			m.inbox, m.inboxLoaded, m.inboxAutoPoll = msg.files, true, true
			m.resync()
			m.reconcilePopup()
		}
	case resultMsg:
		if m.pop != nil && m.pop.kind == popPassword {
			m.pop.input.SetValue("")
			m.pop = nil
		}
		return m, m.onResult(msg)
	case needsAuthMsg:
		if !msg.terminal && m.cfg.Exec.Elev.CanPromptInline() {
			return m, m.openPasswordPrompt(msg.action, "")
		}
		if m.pop != nil && m.pop.kind == popPassword {
			m.pop.input.SetValue("")
			m.pop = nil
		}
		m.addLog(eInfo, fmt.Sprintf("%s needs your password; handing over the terminal", m.cfg.Exec.Elev.Method))
		return m, m.cfg.Exec.Interactive(msg.action)
	case authRetryMsg:
		return m, m.openPasswordPrompt(msg.action, msg.err)
	case tea.PasteMsg:
		return m, m.routeToInput(msg)
	case tea.KeyPressMsg:
		return m, m.onKey(msg)
	}
	return m, nil
}

func (m *Model) onSnapshot(msg snapshotMsg) tea.Cmd {
	m.fetching = false
	m.gen++
	next := func() tea.Cmd {
		if m.refreshPending {
			m.refreshPending = false
			return m.fetch()
		}
		gen := m.gen
		return tea.Tick(m.cfg.Interval, func(time.Time) tea.Msg { return tickMsg{gen: gen} })
	}
	if msg.err != nil {
		if e := msg.err.Error(); e != m.snapErr {
			m.snapErr = e
			m.addLog(eFail, "cannot read Tailscale state: "+e)
		}
		return next()
	}
	if m.snapErr != "" {
		m.addLog(eOK, "reading Tailscale state again")
	}
	m.snapErr = ""
	m.snap, m.loaded = msg.snap, true
	m.resync()
	m.reconcilePopup()
	if m.inboxAutoPoll {
		return tea.Batch(next(), m.quietInbox())
	}
	return next()
}

func (m *Model) onResult(msg resultMsg) tea.Cmd {
	m.running = max(0, m.running-1)
	a := msg.action
	switch a.Kind {
	case actions.KindPing:
		p := tailscale.ParsePing(string(msg.stdout))
		p.At = m.cfg.Now()
		if !p.Replied && p.Error == "" && msg.err != nil {
			p.Error = errText(msg)
		}
		m.pings[a.Subject] = p
		name := m.nodeName(a.Subject)
		if p.Replied {
			m.addLog(eOK, "ping "+name+": "+p.Summary())
		} else {
			m.addLog(eFail, "ping "+name+": "+p.Summary(), stderrLines(msg)...)
		}
	case actions.KindNetcheck:
		if msg.err != nil {
			m.addLog(eFail, "netcheck: "+errText(msg), stderrLines(msg)...)
			break
		}
		nc, err := tailscale.ParseNetcheck(string(msg.stdout))
		if err != nil {
			m.addLog(eFail, "netcheck: "+err.Error())
			break
		}
		nc.At = m.cfg.Now()
		m.netcheck = &nc
		m.addLog(eOK, "netcheck: "+netcheckSummary(nc))
	case actions.KindAccounts:
		if msg.err != nil {
			m.addLog(eFail, "load accounts: "+errText(msg), stderrLines(msg)...)
			break
		}
		accts, err := tailscale.ParseAccounts(msg.stdout)
		if err != nil {
			m.addLog(eFail, "load accounts: "+err.Error())
			break
		}
		m.accounts, m.accountsLoaded = accts, true
		m.resync()
		m.reconcilePopup()
		m.addLog(eOK, fmt.Sprintf("loaded %d accounts", len(accts)))
	case actions.KindSwitch:
		if msg.err != nil {
			m.addLog(eFail, a.Label+": "+errText(msg), stderrLines(msg)...)
			break
		}
		for i := range m.accounts {
			m.accounts[i].Selected = m.accounts[i].ID == a.Subject
		}
		m.resync()
		m.reconcilePopup()
		m.addLog(eOK, a.Label+": done")
	case actions.KindInbox:
		if msg.err != nil {
			m.addLog(eFail, "check inbox: "+errText(msg), stderrLines(msg)...)
			break
		}
		files, err := tailscale.ParseWaitingFiles(msg.stdout)
		if err != nil {
			m.addLog(eFail, "check inbox: "+err.Error())
			break
		}
		m.inbox, m.inboxLoaded = files, true
		m.resync()
		m.reconcilePopup()
		if len(files) == 0 {
			m.addLog(eOK, "inbox: no files waiting")
		} else {
			m.addLog(eOK, fmt.Sprintf("inbox: %d file%s waiting", len(files), plural(len(files))))
		}
	case actions.KindReceive:
		if msg.err != nil {
			m.addLog(eFail, a.Label+": "+errText(msg), stderrLines(msg)...)
			break
		}
		note := msg.note
		if note == "" {
			note = "done"
		}
		m.addLog(eOK, a.Label+": "+note)
		if a.FollowUp != nil {
			return m.start(*a.FollowUp)
		}
	case actions.KindDeleteInbox:
		if msg.err != nil {
			m.addLog(eFail, a.Label+": "+errText(msg), stderrLines(msg)...)
			break
		}
		m.removeInboxFile(a.Subject)
		m.resync()
		m.reconcilePopup()
		m.addLog(eOK, a.Label+": removed "+a.Subject)
	default:
		if msg.err != nil {
			m.addLog(eFail, a.Label+": "+errText(msg), stderrLines(msg)...)
		} else {
			note := msg.note
			if note == "" {
				note = run.FirstLine(string(msg.stdout))
			}
			if note == "" {
				note = "done"
			}
			m.addLog(eOK, a.Label+": "+note)
		}
	}
	if a.Refresh {
		return m.requestRefresh()
	}
	return nil
}

func (m *Model) removeInboxFile(name string) {
	kept := m.inbox[:0]
	for _, f := range m.inbox {
		if f.Name != name {
			kept = append(kept, f)
		}
	}
	m.inbox = kept
}

// cleanStderrLines returns non-empty trimmed stderr lines, skipping the
// diagnostic banners printed by `tailscale debug localapi`.
func cleanStderrLines(stderr []byte) []string {
	var out []string
	for _, l := range strings.Split(string(stderr), "\n") {
		l = strings.TrimSpace(l)
		if l == "" || strings.HasPrefix(l, "# doing request ") || strings.HasPrefix(l, "# Response status ") {
			continue
		}
		out = append(out, l)
	}
	return out
}

func errText(msg resultMsg) string {
	var base string
	if lines := cleanStderrLines(msg.stderr); len(lines) > 0 {
		base = lines[0]
	} else if msg.err != nil {
		base = msg.err.Error()
	} else {
		base = "failed"
	}
	switch msg.action.Kind {
	case actions.KindInbox, actions.KindReceive, actions.KindDeleteInbox:
		if body := run.FirstLine(string(msg.stdout)); body != "" && !strings.Contains(base, body) {
			return base + ": " + body
		}
	}
	return base
}

// stderrLines returns stderr lines after the first, which errText already shows.
func stderrLines(msg resultMsg) []string {
	lines := cleanStderrLines(msg.stderr)
	if len(lines) <= 1 {
		return nil
	}
	if len(lines) > 9 {
		lines = lines[:9]
	}
	return lines[1:]
}

func netcheckSummary(nc tailscale.Netcheck) string {
	udp := "UDP blocked"
	if nc.UDP {
		udp = "UDP ok"
	}
	s := udp
	if r, ok := nc.Preferred(); ok {
		s += fmt.Sprintf(" · nearest DERP %s (%s)", r.Name, tailscale.Round(r.Latency))
	} else if nc.Nearest != "" {
		s += " · nearest DERP " + nc.Nearest
	}
	return s
}

func (m *Model) nodeName(key string) string {
	for _, p := range m.snap.Peers {
		if p.Key() == key {
			return p.Name
		}
	}
	return key
}

// --- selection --------------------------------------------------------------

func (m *Model) peers() []tailscale.Node {
	if m.filter == "" {
		return m.snap.Peers
	}
	q := strings.ToLower(m.filter)
	var out []tailscale.Node
	for _, p := range m.snap.Peers {
		hay := strings.ToLower(strings.Join([]string{p.Name, p.DNSName, p.IPv4, p.IPv6, p.OS, p.Owner, strings.Join(p.Tags, " ")}, " "))
		if strings.Contains(hay, q) {
			out = append(out, p)
		}
	}
	return out
}

// accountItems are the loaded accounts, or just the current one when the full
// list has not been read.
func (m *Model) accountItems() []tailscale.Account {
	if m.accountsLoaded {
		return m.accounts
	}
	if m.snap.Login == "" && m.snap.Tailnet == "" {
		return nil
	}
	return []tailscale.Account{{Login: m.snap.Login, Tailnet: m.snap.Tailnet, Selected: true}}
}

func (m *Model) keys(p panel) []string {
	var ks []string
	switch p {
	case pStatus:
		ks = []string{"self"}
	case pPeers:
		for _, n := range m.peers() {
			ks = append(ks, n.Key())
		}
	case pServe:
		for _, r := range m.snap.Serve {
			ks = append(ks, r.Key())
		}
	case pAccounts:
		for _, a := range m.accountItems() {
			ks = append(ks, a.ID+"|"+a.Login)
		}
	case pInbox:
		for _, f := range m.inbox {
			ks = append(ks, f.Name)
		}
	}
	return ks
}

// resync keeps each panel's selection on the same item across refreshes.
func (m *Model) resync() {
	for p := panel(0); p < numPanels; p++ {
		ks := m.keys(p)
		if len(ks) == 0 {
			m.cursor[p], m.selKey[p] = 0, ""
			continue
		}
		for i, k := range ks {
			if k == m.selKey[p] {
				m.cursor[p] = i
				break
			}
		}
		m.cursor[p] = max(0, min(m.cursor[p], len(ks)-1))
		m.selKey[p] = ks[m.cursor[p]]
	}
}

func (m *Model) move(d int) {
	ks := m.keys(m.focus)
	if len(ks) == 0 {
		return
	}
	m.cursor[m.focus] = max(0, min(m.cursor[m.focus]+d, len(ks)-1))
	m.selKey[m.focus] = ks[m.cursor[m.focus]]
}

func (m *Model) actx() actions.Context {
	return actions.Context{Snap: m.snap, OverTailnet: m.cfg.OverTailnet, GOOS: m.cfg.GOOS}
}

// selection returns the focused item's name and its actions.
func (m *Model) selection() (string, []actions.Action) {
	if !m.loaded {
		return "", nil
	}
	c := m.cursor[m.focus]
	switch m.focus {
	case pStatus:
		return m.snap.Self.Name, actions.Self(m.actx())
	case pPeers:
		if ps := m.peers(); c < len(ps) {
			return ps[c].Name, actions.Peer(m.actx(), ps[c])
		}
	case pServe:
		if c < len(m.snap.Serve) {
			r := m.snap.Serve[c]
			return fmt.Sprintf(":%d%s", r.Port, r.Path), actions.Serve(m.actx(), r)
		}
	case pAccounts:
		items := m.accountItems()
		if !m.accountsLoaded {
			name := ""
			if len(items) > 0 {
				name = items[0].Login
			}
			return name, []actions.Action{actions.LoadAccounts()}
		}
		if c < len(items) {
			return items[c].Label(), actions.Account(m.actx(), items[c])
		}
	case pInbox:
		if !m.inboxLoaded {
			return "", []actions.Action{actions.LoadInbox()}
		}
		if len(m.inbox) == 0 {
			refresh := actions.LoadInbox()
			refresh.Label = "Refresh inbox"
			return "", []actions.Action{refresh}
		}
		if c < len(m.inbox) {
			return m.inbox[c].Name, actions.InboxFile(m.actx(), m.inbox[c])
		}
	}
	return "", nil
}

// --- keys ---------------------------------------------------------------------

func (m *Model) onKey(msg tea.KeyPressMsg) tea.Cmd {
	k := msg.String()
	if k == "ctrl+c" {
		return tea.Quit
	}
	if m.pop != nil {
		return m.popupKey(msg)
	}
	if m.filtering {
		return m.filterKey(msg)
	}
	switch k {
	case "q":
		return tea.Quit
	case "tab", "l", "right":
		m.focus = (m.focus + 1) % numPanels
	case "shift+tab", "h", "left":
		m.focus = (m.focus + numPanels - 1) % numPanels
	case "1", "2", "3", "4", "5":
		m.focus = panel(k[0] - '1')
	case "j", "down":
		m.move(1)
	case "k", "up":
		m.move(-1)
	case "pgdown", "ctrl+d":
		m.move(10)
	case "pgup", "ctrl+u":
		m.move(-10)
	case "g", "home":
		m.move(-1 << 20)
	case "G", "end":
		m.move(1 << 20)
	case "r":
		if m.fetching {
			if !m.refreshPending {
				m.refreshPending = true
				m.addLog(eInfo, "refreshing")
			}
			return nil
		}
		m.addLog(eInfo, "refreshing")
		return m.fetch()
	case "/":
		m.focus, m.filtering = pPeers, true
		m.filterIn.SetValue(m.filter)
		m.filterIn.CursorEnd()
		return m.filterIn.Focus()
	case "esc":
		if m.filter != "" {
			m.filter = ""
			m.resync()
		}
	case "?":
		m.pop = &popup{kind: popHelp, title: "Keys"}
	case "enter", "space", " ":
		name, acts := m.selection()
		if len(acts) > 0 {
			if name == "" {
				name = panelTitles[m.focus]
			}
			m.pop = &popup{kind: popMenu, title: "Actions · " + name, acts: acts, ref: m.currentRef("")}
		}
	default:
		_, acts := m.selection()
		for _, a := range acts {
			if a.Key == k {
				return m.trigger(a, nil, m.currentRef(a.Key))
			}
		}
	}
	return nil
}

func (m *Model) currentRef(actionKey string) planRef {
	return planRef{
		panel:       m.focus,
		itemKey:     m.selKey[m.focus],
		actionKey:   actionKey,
		snapLogin:   m.snap.Login,
		snapTailnet: m.snap.Tailnet,
	}
}

func (m *Model) actionsFor(p panel, itemKey string) (string, []actions.Action, bool) {
	if !m.loaded {
		return "", nil, false
	}
	switch p {
	case pStatus:
		if itemKey != "self" {
			return "", nil, false
		}
		return m.snap.Self.Name, actions.Self(m.actx()), true
	case pPeers:
		for _, peer := range m.snap.Peers {
			if peer.Key() == itemKey {
				return peer.Name, actions.Peer(m.actx(), peer), true
			}
		}
	case pServe:
		for _, r := range m.snap.Serve {
			if r.Key() == itemKey {
				return fmt.Sprintf(":%d%s", r.Port, r.Path), actions.Serve(m.actx(), r), true
			}
		}
	case pAccounts:
		items := m.accountItems()
		if !m.accountsLoaded {
			if len(items) == 0 {
				if itemKey == "" {
					return "", []actions.Action{actions.LoadAccounts()}, true
				}
				return "", nil, false
			}
			if items[0].ID+"|"+items[0].Login == itemKey {
				return items[0].Login, []actions.Action{actions.LoadAccounts()}, true
			}
			return "", nil, false
		}
		for _, a := range items {
			if a.ID+"|"+a.Login == itemKey {
				return a.Label(), actions.Account(m.actx(), a), true
			}
		}
	case pInbox:
		if !m.inboxLoaded {
			if itemKey == "" {
				return panelTitles[pInbox], []actions.Action{actions.LoadInbox()}, true
			}
			return "", nil, false
		}
		if len(m.inbox) == 0 {
			if itemKey == "" {
				refresh := actions.LoadInbox()
				refresh.Label = "Refresh inbox"
				return panelTitles[pInbox], []actions.Action{refresh}, true
			}
			return "", nil, false
		}
		for _, f := range m.inbox {
			if f.Name == itemKey {
				return f.Name, actions.InboxFile(m.actx(), f), true
			}
		}
	}
	return "", nil, false
}

func (m *Model) lookupAction(ref planRef) (actions.Action, bool) {
	_, acts, ok := m.actionsFor(ref.panel, ref.itemKey)
	if !ok {
		return actions.Action{}, false
	}
	for _, a := range acts {
		if a.Key == ref.actionKey {
			return a, true
		}
	}
	return actions.Action{}, false
}

func (m *Model) planStillValid(p *popup) bool {
	if p.ref.snapLogin != m.snap.Login || p.ref.snapTailnet != m.snap.Tailnet {
		return false
	}
	a, ok := m.lookupAction(p.ref)
	if !ok || a.Disabled != "" {
		return false
	}
	if p.ref.inputValue != "" {
		if a.Input == nil {
			return false
		}
		var err error
		a, err = a.Input.Complete(p.ref.inputValue)
		if err != nil {
			return false
		}
	}
	return samePlan(p.plan, a)
}

func samePlan(a, b actions.Action) bool {
	if (a.FollowUp == nil) != (b.FollowUp == nil) {
		return false
	}
	if a.FollowUp != nil && !samePlan(*a.FollowUp, *b.FollowUp) {
		return false
	}
	return a.Label == b.Label &&
		a.Key == b.Key &&
		a.Kind == b.Kind &&
		a.Mode == b.Mode &&
		a.Subject == b.Subject &&
		a.Op.Name() == b.Op.Name() &&
		slices.Equal(a.Op.Args(), b.Op.Args()) &&
		slices.Equal(a.Argv, b.Argv) &&
		a.StdinFile == b.StdinFile &&
		a.StdoutFile == b.StdoutFile &&
		a.Text == b.Text &&
		a.URL == b.URL &&
		a.Addr == b.Addr &&
		a.Effect == b.Effect &&
		a.Risk == b.Risk &&
		a.Confirm == b.Confirm &&
		a.Refresh == b.Refresh &&
		a.Long == b.Long &&
		a.Disabled == b.Disabled
}

func (m *Model) refreshMenu(menu *popup) bool {
	name, acts, ok := m.actionsFor(menu.ref.panel, menu.ref.itemKey)
	if !ok || len(acts) == 0 {
		return false
	}
	var selKey string
	if menu.cursor >= 0 && menu.cursor < len(menu.acts) {
		selKey = menu.acts[menu.cursor].Key
	}
	menu.title = "Actions · " + name
	menu.acts = acts
	menu.ref.snapLogin, menu.ref.snapTailnet = m.snap.Login, m.snap.Tailnet
	if selKey != "" {
		for i, a := range acts {
			if a.Key == selKey {
				menu.cursor = i
				return true
			}
		}
	}
	menu.cursor = max(0, min(menu.cursor, len(acts)-1))
	return true
}

func (m *Model) cancelPlan(p *popup) {
	m.pop = nil
	m.addLog(eInfo, fmt.Sprintf("cancelled %s plan: Tailscale state changed", p.plan.Label))
}

// reconcileBack refreshes any ancestor popup in a stack (e.g. menu <- picker <- plan).
func (m *Model) reconcileBack(back *popup) *popup {
	if back == nil {
		return nil
	}
	switch back.kind {
	case popMenu:
		if !m.refreshMenu(back) {
			return nil
		}
		return back
	case popFile, popInput:
		a, ok := m.lookupAction(back.ref)
		if !ok || a.Disabled != "" || a.Input == nil {
			return nil
		}
		back.spec = a.Input
		back.back = m.reconcileBack(back.back)
		return back
	default:
		return back
	}
}

// reconcilePopup keeps open popups aligned with newly arrived state and
// cancels any plan whose preconditions, target, or effect changed.
func (m *Model) reconcilePopup() {
	p := m.pop
	if p == nil {
		return
	}
	switch p.kind {
	case popMenu:
		if !m.refreshMenu(p) {
			m.pop = nil
			m.addLog(eInfo, "closed actions menu: selection no longer exists")
		}
	case popFile, popInput:
		a, ok := m.lookupAction(p.ref)
		if !ok || a.Disabled != "" || a.Input == nil {
			m.pop = nil
			m.addLog(eInfo, fmt.Sprintf("cancelled %s: Tailscale state changed", p.title))
			return
		}
		p.spec = a.Input
		p.back = m.reconcileBack(p.back)
	case popPlan:
		if !m.planStillValid(p) {
			m.cancelPlan(p)
			return
		}
		p.back = m.reconcileBack(p.back)
	}
}

func (m *Model) filterKey(msg tea.KeyPressMsg) tea.Cmd {
	switch msg.String() {
	case "esc":
		m.filtering, m.filter = false, ""
		m.filterIn.Blur()
	case "enter":
		m.filtering = false
		m.filterIn.Blur()
	default:
		var cmd tea.Cmd
		m.filterIn, cmd = m.filterIn.Update(msg)
		m.filter = strings.TrimSpace(m.filterIn.Value())
		m.cursor[pPeers] = 0
		m.resync()
		return cmd
	}
	m.resync()
	return nil
}

func (m *Model) routeToInput(msg tea.Msg) tea.Cmd {
	var cmd tea.Cmd
	switch {
	case m.pop != nil && m.pop.kind == popFile:
		fp := m.pop.picker
		if fp.filtering {
			fp.filterIn, cmd = fp.filterIn.Update(msg)
			fp.filter = strings.TrimSpace(fp.filterIn.Value())
			fp.cursor = 0
			fp.err = ""
			return cmd
		}
		if paste, ok := msg.(tea.PasteMsg); ok {
			resolved, isDir := resolvePath(paste.Content, fp.dir, fp.home)
			if resolved == "" {
				return nil
			}
			if isDir {
				if err := fp.load(resolved, ""); err == nil {
					m.rememberPickerDir(fp)
				}
				return nil
			}
			if fp.dirOnly {
				fp.err = resolved + " is not a folder"
				return nil
			}
			return m.pickFile(m.pop, resolved, m.pop)
		}
	case m.pop != nil && m.pop.kind == popPassword:
		if !m.pop.busy {
			m.pop.input, cmd = m.pop.input.Update(msg)
			m.pop.inputErr = ""
		}
	case m.pop != nil && m.pop.kind == popInput:
		m.pop.input, cmd = m.pop.input.Update(msg)
		m.pop.inputErr = ""
		m.pop.tabMatches = nil
		m.pop.tabIdx = -1
		m.pop.tabNotice = ""
	case m.filtering:
		m.filterIn, cmd = m.filterIn.Update(msg)
		m.filter = strings.TrimSpace(m.filterIn.Value())
		m.resync()
	}
	return cmd
}

// trigger decides whether an action needs input, a plan, or can start now.
func (m *Model) trigger(a actions.Action, back *popup, ref planRef) tea.Cmd {
	switch {
	case a.Disabled != "":
		if back != nil {
			back.notice = a.Label + " is unavailable: " + a.Disabled
			m.pop = back
		} else {
			m.addLog(eInfo, a.Label+" is unavailable: "+a.Disabled)
		}
		return nil
	case a.Input != nil && (a.Input.Kind == actions.InputFile || a.Input.Kind == actions.InputDir):
		var fp *filePicker
		if a.Input.Kind == actions.InputDir {
			fp = newDirPicker(m.saveDir, m.showHidden)
		} else {
			fp = newFilePicker(m.fileDir, m.showHidden)
		}
		m.rememberPickerDir(fp)
		m.pop = &popup{kind: popFile, title: a.Input.Prompt, spec: a.Input, picker: fp, ref: ref, back: back}
		return nil
	case a.Input != nil:
		in := newInput("> ", a.Input.Placeholder)
		in.SetWidth(max(10, min(m.w-12, 64)))
		m.pop = &popup{kind: popInput, title: a.Label, spec: a.Input, input: in, ref: ref, tabIdx: -1, back: back}
		return m.pop.input.Focus()
	case a.Confirm:
		m.pop = &popup{kind: popPlan, plan: a, ref: ref, back: back}
		return nil
	default:
		m.pop = nil
		return m.start(a)
	}
}

func (m *Model) rememberPickerDir(fp *filePicker) {
	if fp.dirOnly {
		m.saveDir = fp.dir
	} else {
		m.fileDir = fp.dir
	}
}

func (m *Model) openPathInput(p *popup) tea.Cmd {
	in := newInput("> ", p.spec.Placeholder)
	in.SetWidth(max(10, min(m.w-12, 64)))
	title := "Enter file path"
	if p.spec.Kind == actions.InputDir {
		title = "Enter destination folder"
	}
	m.pop = &popup{
		kind:    popInput,
		title:   title,
		spec:    p.spec,
		input:   in,
		ref:     p.ref,
		baseDir: p.picker.dir,
		homeDir: p.picker.home,
		tabIdx:  -1,
		back:    p,
	}
	return m.pop.input.Focus()
}

func (m *Model) pickFile(p *popup, val string, back *popup) tea.Cmd {
	a, err := p.spec.Complete(val)
	if err != nil {
		if p.kind == popFile {
			p.picker.err = err.Error()
		} else {
			p.inputErr = err.Error()
		}
		return nil
	}
	if a.StdinFile != "" {
		m.fileDir = filepath.Dir(a.StdinFile)
	}
	if a.StdoutFile != "" {
		m.saveDir = filepath.Dir(a.StdoutFile)
	}
	ref := p.ref
	ref.inputValue = val
	ref.snapLogin, ref.snapTailnet = m.snap.Login, m.snap.Tailnet
	return m.trigger(a, back, ref)
}

func (m *Model) openPasswordPrompt(a actions.Action, errMsg string) tea.Cmd {
	in := newInput("> ", "sudo password")
	in.EchoMode = textinput.EchoPassword
	in.EchoCharacter = '*'
	in.SetWidth(max(10, min(m.w-12, 64)))
	m.pop = &popup{
		kind:     popPassword,
		title:    "Authenticate · " + a.Label,
		plan:     a,
		input:    in,
		inputErr: errMsg,
	}
	return m.pop.input.Focus()
}

func (m *Model) passwordKey(p *popup, msg tea.KeyPressMsg) tea.Cmd {
	if p.busy {
		return nil
	}
	switch msg.String() {
	case "esc":
		a := p.plan
		p.input.SetValue("")
		m.pop = nil
		m.running = max(0, m.running-1)
		m.addLog(eInfo, a.Label+": authentication cancelled")
		return nil
	case "ctrl+t":
		a := p.plan
		p.input.SetValue("")
		m.pop = nil
		m.addLog(eInfo, fmt.Sprintf("%s needs your password; handing over the terminal", m.cfg.Exec.Elev.Method))
		return m.cfg.Exec.Interactive(a)
	case "enter":
		pw := []byte(p.input.Value())
		p.input.SetValue("")
		if len(pw) == 0 {
			p.inputErr = "enter your password"
			return nil
		}
		p.busy = true
		p.inputErr = ""
		return m.cfg.Exec.StartWithPassword(p.plan, pw)
	default:
		var cmd tea.Cmd
		p.input, cmd = p.input.Update(msg)
		p.inputErr = ""
		return cmd
	}
}

func (m *Model) start(a actions.Action) tea.Cmd {
	m.running++
	if a.Mode != actions.Copy {
		cmd, _ := m.cfg.Exec.Describe(a)
		m.addLog(eRun, "$ "+cmd)
	}
	return m.cfg.Exec.Start(a)
}

func (m *Model) popupKey(msg tea.KeyPressMsg) tea.Cmd {
	p, k := m.pop, msg.String()
	switch p.kind {
	case popHelp:
		if k == "esc" || k == "q" || k == "?" || k == "enter" {
			m.pop = nil
		}
	case popMenu:
		switch k {
		case "j", "down":
			p.cursor, p.notice = min(p.cursor+1, len(p.acts)-1), ""
		case "k", "up":
			p.cursor, p.notice = max(p.cursor-1, 0), ""
		case "enter", "space", " ", "l", "right":
			a := p.acts[p.cursor]
			ref := p.ref
			ref.actionKey = a.Key
			ref.snapLogin, ref.snapTailnet = m.snap.Login, m.snap.Tailnet
			return m.trigger(a, p, ref)
		case "esc", "q", "h", "left":
			m.pop = nil
		default:
			for i, a := range p.acts {
				if a.Key == k {
					p.cursor = i
					ref := p.ref
					ref.actionKey = a.Key
					ref.snapLogin, ref.snapTailnet = m.snap.Login, m.snap.Tailnet
					return m.trigger(a, p, ref)
				}
			}
		}
	case popPlan:
		switch k {
		case "y", "Y":
			if !m.planStillValid(p) {
				m.cancelPlan(p)
				return nil
			}
			a := p.plan
			m.pop = nil
			return m.start(a)
		case "n", "esc", "q", "h", "left":
			m.pop = p.back
		}
	case popFile:
		return m.filePickerKey(p, msg)
	case popPassword:
		return m.passwordKey(p, msg)
	case popInput:
		return m.inputKey(p, msg)
	}
	return nil
}

func (m *Model) filePickerKey(p *popup, msg tea.KeyPressMsg) tea.Cmd {
	fp, k := p.picker, msg.String()
	if fp.filtering {
		switch k {
		case "esc":
			fp.filtering, fp.filter = false, ""
			fp.filterIn.SetValue("")
			fp.filterIn.Blur()
			fp.cursor = 0
		case "enter":
			fp.filtering = false
			fp.filterIn.Blur()
		default:
			var cmd tea.Cmd
			fp.filterIn, cmd = fp.filterIn.Update(msg)
			fp.filter = strings.TrimSpace(fp.filterIn.Value())
			fp.cursor = 0
			fp.err = ""
			return cmd
		}
		return nil
	}
	switch k {
	case "j", "down":
		fp.move(1)
	case "k", "up":
		fp.move(-1)
	case "pgdown", "ctrl+d":
		fp.move(10)
	case "pgup", "ctrl+u":
		fp.move(-10)
	case "g", "home":
		fp.move(-1 << 20)
	case "G", "end":
		fp.move(1 << 20)
	case "h", "left", "backspace":
		fp.parent()
		m.rememberPickerDir(fp)
	case "l", "right":
		if e, ok := fp.selected(); ok && e.isDir && !e.saveHere {
			if err := fp.load(e.path, ""); err == nil {
				m.rememberPickerDir(fp)
			}
		}
	case "s":
		if fp.dirOnly {
			m.rememberPickerDir(fp)
			return m.pickFile(p, fp.dir, p)
		}
	case "enter", "space", " ":
		e, ok := fp.selected()
		if !ok {
			return nil
		}
		if e.saveHere {
			m.rememberPickerDir(fp)
			return m.pickFile(p, fp.dir, p)
		}
		if e.isDir {
			if err := fp.load(e.path, ""); err == nil {
				m.rememberPickerDir(fp)
			}
			return nil
		}
		m.rememberPickerDir(fp)
		return m.pickFile(p, e.path, p)
	case ".":
		fp.toggleHidden()
		m.showHidden = fp.showHidden
	case "~":
		fp.goHome()
		m.rememberPickerDir(fp)
	case "/":
		fp.filtering = true
		fp.filterIn.SetValue(fp.filter)
		fp.filterIn.CursorEnd()
		return fp.filterIn.Focus()
	case "i":
		return m.openPathInput(p)
	case "esc":
		if fp.filter != "" {
			fp.filter = ""
			fp.filterIn.SetValue("")
			fp.cursor = 0
			return nil
		}
		m.pop = p.back
	case "q":
		m.pop = p.back
	}
	return nil
}

func (m *Model) inputKey(p *popup, msg tea.KeyPressMsg) tea.Cmd {
	k := msg.String()
	isPath := p.spec.Kind == actions.InputFile || p.spec.Kind == actions.InputDir
	switch k {
	case "esc":
		m.pop = p.back
	case "tab":
		if isPath {
			m.completeInputTab(p, 1)
		}
	case "shift+tab":
		if isPath && len(p.tabMatches) > 0 {
			m.completeInputTab(p, -1)
		}
	case "enter":
		val := p.input.Value()
		if isPath && strings.TrimSpace(val) != "" {
			val, _ = resolvePath(val, p.baseDir, p.homeDir)
		}
		return m.pickFile(p, val, p.back)
	default:
		var cmd tea.Cmd
		p.input, cmd = p.input.Update(msg)
		p.inputErr = ""
		p.tabMatches = nil
		p.tabIdx = -1
		p.tabNotice = ""
		return cmd
	}
	return nil
}

func (m *Model) completeInputTab(p *popup, dir int) {
	p.inputErr = ""
	if len(p.tabMatches) > 0 {
		if dir > 0 {
			if p.tabIdx < 0 {
				p.tabIdx = 0
			} else {
				p.tabIdx = (p.tabIdx + 1) % len(p.tabMatches)
			}
		} else {
			if p.tabIdx <= 0 {
				p.tabIdx = len(p.tabMatches) - 1
			} else {
				p.tabIdx--
			}
		}
		p.input.SetValue(p.tabBase + p.tabMatches[p.tabIdx])
		p.input.CursorEnd()
		p.tabNotice = ""
		return
	}
	cur := p.input.Value()
	completed, base, matches, notice := completePath(cur, p.baseDir, p.homeDir, p.spec.Kind == actions.InputDir)
	p.tabNotice = notice
	if len(matches) == 0 {
		p.input.SetValue(completed)
		p.input.CursorEnd()
		p.tabMatches = nil
		p.tabIdx = -1
		return
	}
	p.tabMatches = matches
	p.tabBase = base
	if completed != cur {
		p.input.SetValue(completed)
		p.input.CursorEnd()
		p.tabIdx = -1
		return
	}
	p.tabIdx = 0
	p.input.SetValue(base + matches[0])
	p.input.CursorEnd()
}
