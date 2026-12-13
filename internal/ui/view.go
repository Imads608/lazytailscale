package ui

import (
	"fmt"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"
	"charm.land/lipgloss/v2"

	"github.com/Imads608/lazytailscale/internal/actions"
	"github.com/Imads608/lazytailscale/internal/elevate"
	"github.com/Imads608/lazytailscale/internal/tailscale"
)

const minW, minH = 60, 16

func (m *Model) View() tea.View {
	v := tea.NewView(m.render())
	v.AltScreen = true
	v.WindowTitle = "lazytailscale"
	return v
}

func (m *Model) render() string {
	if m.w < minW || m.h < minH {
		msg := fmt.Sprintf("lazytailscale needs at least %d×%d (now %d×%d)", minW, minH, m.w, m.h)
		return lipgloss.Place(max(m.w, 1), max(m.h, 1), lipgloss.Center, lipgloss.Center, msg)
	}
	avail := m.h - 1
	l := m.layout(avail)
	left := lipgloss.JoinVertical(lipgloss.Left,
		m.statusPanel(l.leftW, l.statusH),
		m.peersPanel(l.leftW, l.peersH),
		m.servePanel(l.leftW, l.serveH),
		m.accountsPanel(l.leftW, l.acctH),
		m.inboxPanel(l.leftW, l.inboxH),
	)
	right := lipgloss.JoinVertical(lipgloss.Left,
		m.detailsPanel(l.rightW, l.detH),
		m.logPanel(l.rightW, l.logH),
	)
	screen := fit(lipgloss.JoinHorizontal(lipgloss.Top, fit(left, l.leftW, avail), fit(right, l.rightW, avail)), m.w, avail) +
		"\n" + m.bar()
	if m.pop != nil {
		// The compositor trims trailing blanks, so restore the exact frame size.
		screen = fit(overlay(screen, m.renderPopup(), m.w, m.h), m.w, m.h)
	}
	return screen
}

type layout struct {
	leftW, rightW                          int
	statusH, peersH, serveH, acctH, inboxH int
	detH, logH                             int
}

func (m *Model) layout(avail int) layout {
	l := layout{leftW: max(30, min(50, m.w*38/100)), statusH: 6}
	l.rightW = m.w - l.leftW
	capRows := max(1, (avail-l.statusH)/6)
	acctRows := len(m.accountItems())
	if !m.accountsLoaded {
		acctRows++
	}
	l.serveH = min(max(1, len(m.snap.Serve)), capRows) + 2
	l.acctH = min(max(1, acctRows), capRows) + 2
	l.inboxH = min(max(1, len(m.inbox)), capRows) + 2
	l.peersH = avail - l.statusH - l.serveH - l.acctH - l.inboxH
	if l.peersH < 5 {
		l.serveH, l.acctH, l.inboxH = 3, 3, 3
		l.peersH = avail - l.statusH - 9
	}
	if l.peersH < 3 {
		l.statusH = max(3, avail-12)
		l.peersH = avail - l.statusH - 9
	}
	l.logH = max(5, min(12, avail/3))
	l.detH = avail - l.logH
	return l
}

// row renders a list row, highlighting the selection.
func row(plain, styled string, iw int, selected, focused bool) string {
	switch {
	case selected && focused:
		return stSel.Render(pad(plain, iw))
	case selected:
		return stBold.Render(pad(plain, iw))
	default:
		return styled
	}
}

func (m *Model) title(p panel, extra string) string {
	return fmt.Sprintf("[%d] %s%s", p+1, panelTitles[p], extra)
}

func backendStyle(backend string) lipgloss.Style {
	switch backend {
	case "Running":
		return stOK
	case "Starting", "NeedsLogin", "NeedsMachineAuth":
		return stWarn
	default:
		return stFail
	}
}

func (m *Model) statusPanel(w, h int) string {
	iw := w - 2
	s := m.snap
	var lines []string
	switch {
	case !m.loaded && m.snapErr == "":
		lines = []string{stDim.Render("reading tailscale status…")}
	case !m.loaded:
		lines = []string{stFail.Render("✗ tailscaled unreachable")}
		lines = append(lines, wrap(stDim.Render(m.snapErr), iw)...)
	default:
		plain := fmt.Sprintf("● %s  %s", s.Backend, s.Self.Name)
		styled := backendStyle(s.Backend).Render("● "+s.Backend) + "  " + stBold.Render(s.Self.Name)
		account := s.Login
		if account == "" {
			account = s.Tailnet
		}
		exit := "none"
		if ex, ok := s.ExitNode(); ok {
			exit = ex.Name
		}
		health := stOK.Render("✓ no health warnings")
		switch {
		case m.snapErr != "":
			health = stFail.Render("✗ " + m.snapErr)
		case s.Backend == "NeedsLogin":
			health = stWarn.Render("▲ login required")
		case s.Backend == "NeedsMachineAuth":
			health = stWarn.Render("▲ awaiting admin approval")
		case len(s.Health) > 0:
			health = stWarn.Render(fmt.Sprintf("▲ %d health warning%s", len(s.Health), plural(len(s.Health))))
		}
		lines = []string{
			row(plain, styled, iw, true, m.focus == pStatus),
			"  " + account,
			"  " + s.Self.Address() + stDim.Render(" · exit ") + exit,
			"  " + health,
		}
	}
	return box(m.title(pStatus, ""), lines, w, h, m.focus == pStatus)
}

func pathDot(n tailscale.Node) (string, lipgloss.Style) {
	switch n.Path() {
	case tailscale.Direct:
		return "●", stOK
	case tailscale.Relayed:
		return "●", stWarn
	case tailscale.Idle:
		return "◌", stOK
	default:
		return "○", stDim
	}
}

func (m *Model) latency(n tailscale.Node) string {
	if !n.Online {
		return ago(n.LastSeen, m.cfg.Now())
	}
	if p, ok := m.pings[n.Key()]; ok && p.Replied {
		return tailscale.Round(p.Latency)
	}
	return ""
}

func (m *Model) peersPanel(w, h int) string {
	iw := w - 2
	peers := m.peers()
	extra := fmt.Sprintf(" %d/%d", m.snap.Online(), len(m.snap.Peers))
	if m.filter != "" {
		extra += " /" + m.filter
	}
	wide := iw >= 40
	nameW := iw - 9
	if wide {
		nameW = iw - 20
	}
	var lines []string
	for i, p := range peers {
		dot, st := pathDot(p)
		name := p.Name
		if p.ExitNode {
			name += " (exit)"
		}
		rest := " " + pad(name, nameW)
		if wide {
			rest += " " + pad(p.PathLabel(), 10)
		}
		rest += " " + rpad(m.latency(p), 6)
		lines = append(lines, row(dot+rest, st.Render(dot)+rest, iw, i == m.cursor[pPeers], m.focus == pPeers))
	}
	if len(lines) == 0 {
		msg := "no peers"
		switch {
		case !m.loaded:
			msg = ""
		case m.filter != "":
			msg = "no peers match /" + m.filter
		}
		lines = []string{stDim.Render(msg)}
	}
	return box(m.title(pPeers, extra), window(lines, m.cursor[pPeers], h-2), w, h, m.focus == pPeers)
}

func (m *Model) servePanel(w, h int) string {
	iw := w - 2
	var lines []string
	for i, r := range m.snap.Serve {
		where := fmt.Sprintf(":%d%s", r.Port, r.Path)
		if !r.Web() {
			where = fmt.Sprintf(":%d %s", r.Port, r.Proto)
		}
		lw := min(14, iw/2)
		plain := pad(where, lw) + " → " + shortTarget(r.Target)
		styled := pad(where, lw) + stDim.Render(" → ") + shortTarget(r.Target)
		if r.Funnel {
			styled = stWarn.Render(pad(where, lw)) + stDim.Render(" → ") + shortTarget(r.Target)
		}
		lines = append(lines, row(plain, styled, iw, i == m.cursor[pServe], m.focus == pServe))
	}
	if len(lines) == 0 {
		msg := "no Serve routes"
		if m.snap.ServeErr != "" {
			msg = "Serve config unreadable"
		}
		if !m.loaded {
			msg = ""
		}
		lines = []string{stDim.Render(msg)}
	}
	return box(m.title(pServe, ""), window(lines, m.cursor[pServe], h-2), w, h, m.focus == pServe)
}

func shortTarget(t string) string {
	for _, p := range []string{"http://", "https+insecure://"} {
		t = strings.TrimPrefix(t, p)
	}
	return t
}

func (m *Model) accountsPanel(w, h int) string {
	iw := w - 2
	var lines []string
	for i, a := range m.accountItems() {
		mark := "  "
		if a.Selected {
			mark = "✓ "
		}
		label := a.Label()
		plain := mark + label + " " + a.Tailnet
		styled := stOK.Render(mark) + label + stDim.Render(" "+a.Tailnet)
		if !m.accountsLoaded {
			plain, styled = mark+label, stOK.Render(mark)+label
		}
		lines = append(lines, row(plain, styled, iw, i == m.cursor[pAccounts], m.focus == pAccounts))
	}
	if !m.accountsLoaded && m.loaded {
		lines = append(lines, stDim.Render("  L load all accounts"))
	}
	return box(m.title(pAccounts, ""), window(lines, m.cursor[pAccounts], h-2), w, h, m.focus == pAccounts)
}

func (m *Model) inboxPanel(w, h int) string {
	iw := w - 2
	var extra string
	if m.inboxLoaded && len(m.inbox) > 0 {
		extra = fmt.Sprintf(" %d", len(m.inbox))
	}
	var lines []string
	const sizeW = 8
	nameW := max(8, iw-sizeW-1)
	for i, f := range m.inbox {
		sz := actions.Bytes(f.Size)
		plain := pad(f.Name, nameW) + " " + rpad(sz, sizeW)
		styled := pad(f.Name, nameW) + " " + stDim.Render(rpad(sz, sizeW))
		lines = append(lines, row(plain, styled, iw, i == m.cursor[pInbox], m.focus == pInbox))
	}
	if len(lines) == 0 {
		msg := ""
		switch {
		case !m.loaded:
			msg = ""
		case !m.inboxLoaded:
			msg = "I check inbox"
		default:
			msg = "no files waiting"
		}
		lines = []string{stDim.Render(msg)}
	}
	return box(m.title(pInbox, extra), window(lines, m.cursor[pInbox], h-2), w, h, m.focus == pInbox)
}

// --- details ------------------------------------------------------------------

func (m *Model) detailsPanel(w, h int) string {
	dw := w - 4
	name, acts := m.selection()
	var d []string
	switch {
	case !m.loaded:
		d = []string{stDim.Render("Waiting for tailscale status…")}
	case m.focus == pStatus:
		d = m.statusDetails(dw)
	case m.focus == pPeers:
		if ps := m.peers(); m.cursor[pPeers] < len(ps) {
			d = m.peerDetails(ps[m.cursor[pPeers]], dw)
		}
	case m.focus == pServe:
		if c := m.cursor[pServe]; c < len(m.snap.Serve) {
			d = m.serveDetails(m.snap.Serve[c], dw)
		} else if m.snap.ServeErr != "" {
			d = wrap("Serve configuration could not be read: "+m.snap.ServeErr, dw)
		} else {
			d = wrap("This device has no Tailscale Serve routes. Add one with `tailscale serve --bg <port>`.", dw)
		}
	case m.focus == pAccounts:
		d = m.accountDetails(dw)
	case m.focus == pInbox:
		d = m.inboxDetails(dw)
	}
	if len(acts) > 0 {
		pairs := []string{"enter", "actions"}
		for _, a := range acts {
			if a.Disabled == "" && a.Key != "" {
				pairs = append(pairs, a.Key, strings.ToLower(a.Label))
			}
		}
		// Keep the key hints visible at the bottom when the details overflow.
		room := h - 4
		if len(d) > room {
			d = d[:max(0, room)]
		}
		d = append(d, "", hints(pairs...))
	}
	for i := range d {
		d[i] = " " + d[i]
	}
	title := [numPanels]string{"Status", "Peer", "Serve route", "Account", "Inbox"}[m.focus]
	if name != "" {
		title += " · " + name
	}
	return box(title, d, w, h, false)
}

func (m *Model) statusDetails(w int) []string {
	s := m.snap
	d := []string{stBold.Render(s.Self.Name) + stDim.Render("  this device"), ""}
	add := func(k, v string) { d = append(d, kv(k, v, w)...) }
	add("Backend", s.Backend+" · v"+s.Version)
	switch s.Backend {
	case "NeedsLogin":
		if s.AuthURL != "" {
			d = append(d, styledKV("Log in at", s.AuthURL, w, stWarn)...)
		} else {
			d = append(d, styledKV("Login", "required: run `tailscale login` in a terminal", w, stWarn)...)
		}
	case "NeedsMachineAuth":
		d = append(d, styledKV("Approval", "waiting for a tailnet admin to approve this device", w, stWarn)...)
	}
	add("Tailnet", s.Tailnet)
	if s.Login != "" {
		add("Account", s.Login)
	}
	add("Addresses", strings.TrimSpace(s.Self.IPv4+"  "+s.Self.IPv6))
	if s.Self.DNSName != "" {
		add("DNS name", s.Self.DNSName)
	}
	magic := "off"
	if s.MagicDNSOn {
		magic = "on · " + s.MagicDNS
	}
	add("MagicDNS", magic)
	add("Key", keyExpiry(s.Self.KeyExpiry, m.cfg.Now()))
	exit := "none"
	if ex, ok := s.ExitNode(); ok {
		exit = ex.Name + " (" + ex.Address() + ")"
	}
	add("Exit node", exit)
	for _, h := range s.Health {
		d = append(d, styledKV("Health", h, w, stWarn)...)
	}
	if s.ServeErr != "" {
		add("Serve", "unreadable: "+s.ServeErr)
	}
	if m.inboxLoaded && len(m.inbox) > 0 {
		d = append(d, kvStyled("Inbox", stAccent.Render(fmt.Sprintf("%d file%s waiting", len(m.inbox), plural(len(m.inbox))))))
	}
	d = append(d, "")
	nc := m.netcheck
	if nc == nil {
		return append(d, stDim.Render("Press n to run netcheck."))
	}
	d = append(d, stAccent.Render("Netcheck")+stDim.Render(" · "+since(nc.At, m.cfg.Now())))
	d = append(d, kvStyled("UDP", yesNo(nc.UDP)), kvStyled("IPv4", yesNo(nc.IPv4)))
	add("IPv6", nc.IPv6)
	add("Port map", nc.PortMapping)
	add("Nearest", nc.Nearest)
	for i, r := range nc.Regions {
		if i == 6 {
			break
		}
		lat := stDim.Render("—")
		if r.Latency > 0 {
			lat = tailscale.Round(r.Latency)
		}
		mark := "  "
		if r.Name == nc.Nearest {
			mark = stOK.Render("★ ")
		}
		d = append(d, strings.Repeat(" ", labelW)+mark+pad(r.Code, 5)+pad(r.Name, 16)+lat)
	}
	return d
}

func yesNo(b bool) string {
	if b {
		return stOK.Render("yes")
	}
	return stFail.Render("no")
}

func keyExpiry(t *time.Time, now time.Time) string {
	if t == nil {
		return "expiry disabled"
	}
	if d := t.Sub(now); d > 0 {
		return "expires in " + duration(d)
	}
	return "expired " + duration(now.Sub(*t)) + " ago"
}

func (m *Model) peerDetails(p tailscale.Node, w int) []string {
	now := m.cfg.Now()
	who := p.Owner
	if len(p.Tags) > 0 {
		who = strings.Join(p.Tags, " ")
	}
	d := []string{stBold.Render(p.Name) + stDim.Render("  "+who), ""}
	add := func(k, v string) { d = append(d, kv(k, v, w)...) }
	dot, st := pathDot(p)
	if p.Online {
		d = append(d, kvStyled("Status", st.Render(dot+" online")))
	} else {
		d = append(d, kvStyled("Status", stDim.Render(dot+" offline · last seen "+since(p.LastSeen, now))))
	}
	path := p.PathLabel()
	switch p.Path() {
	case tailscale.Direct:
		path += " · " + p.CurAddr
	case tailscale.Idle:
		if p.Relay != "" {
			path += " · home DERP " + p.Relay
		}
	}
	add("Path", path)
	if ping, ok := m.pings[p.Key()]; ok {
		add("Last ping", ping.Summary()+" · "+since(ping.At, now))
	}
	add("Addresses", strings.TrimSpace(p.IPv4+"  "+p.IPv6))
	if p.DNSName != "" {
		add("DNS name", p.DNSName)
	}
	add("OS", p.OS)
	add("Traffic", "↓ "+actions.Bytes(p.RxBytes)+"  ↑ "+actions.Bytes(p.TxBytes))
	switch {
	case p.ExitNode:
		d = append(d, kvStyled("Exit node", stAccent.Render("in use")))
	case p.ExitNodeOption:
		add("Exit node", "offered")
	}
	if p.TaildropOK {
		add("Taildrop", "available")
	} else if p.NoTaildrop != "" {
		add("Taildrop", p.NoTaildrop)
	}
	if p.KeyExpiry != nil {
		add("Key", keyExpiry(p.KeyExpiry, now))
	}
	return d
}

func (m *Model) serveDetails(r tailscale.ServeRoute, w int) []string {
	title := fmt.Sprintf(":%d%s", r.Port, r.Path)
	if !r.Web() {
		title = fmt.Sprintf(":%d", r.Port)
	}
	d := []string{stBold.Render(title), ""}
	add := func(k, v string) { d = append(d, kv(k, v, w)...) }
	if u := r.URL(); u != "" {
		add("URL", u)
	} else if r.Host != "" {
		add("Host", r.Host)
	}
	add("Protocol", r.Proto)
	add("Target", r.Target)
	if r.Funnel {
		d = append(d, kvStyled("Funnel", stWarn.Render("on · reachable from the public internet")))
	} else {
		add("Funnel", "off · tailnet only")
	}
	return d
}

func (m *Model) accountDetails(w int) []string {
	items := m.accountItems()
	if len(items) == 0 {
		return []string{stDim.Render("No account information.")}
	}
	a := items[min(m.cursor[pAccounts], len(items)-1)]
	d := []string{stBold.Render(a.Label()), ""}
	add := func(k, v string) { d = append(d, kv(k, v, w)...) }
	add("Login", a.Login)
	add("Tailnet", a.Tailnet)
	if a.ID != "" {
		add("Profile ID", a.ID)
	}
	cur := "no"
	if a.Selected {
		cur = "yes"
	}
	add("Current", cur)
	if !m.accountsLoaded {
		d = append(d, "")
		for _, l := range wrap("Listing every account needs root unless you are a Tailscale operator. Press L to load them; lazytailscale shows the exact command first.", w) {
			d = append(d, stDim.Render(l))
		}
	}
	return d
}

func (m *Model) inboxDetails(w int) []string {
	if !m.inboxLoaded {
		var d []string
		for _, l := range wrap("Checking the Taildrop inbox needs root unless you are a Tailscale operator. Press I to check for waiting files; lazytailscale shows the exact command first.", w) {
			d = append(d, stDim.Render(l))
		}
		return d
	}
	if len(m.inbox) == 0 {
		return []string{stDim.Render("No Taildrop files are waiting on this device."), "", stDim.Render("Press I to refresh the inbox.")}
	}
	f := m.inbox[min(m.cursor[pInbox], len(m.inbox)-1)]
	d := []string{stBold.Render(f.Name), ""}
	add := func(k, v string) { d = append(d, kv(k, v, w)...) }
	add("Size", actions.Bytes(f.Size))
	add("Status", "waiting in Taildrop inbox")
	d = append(d, "")
	for _, l := range wrap("Saving streams the file back to lazytailscale and writes it to your chosen folder as you, so the privileged process never opens your folder.", w) {
		d = append(d, stDim.Render(l))
	}
	return d
}

// --- log and bar --------------------------------------------------------------

func (m *Model) logPanel(w, h int) string {
	var lines []string
	for _, e := range m.log {
		glyph := map[entryKind]string{eRun: stAccent.Render("›"), eOK: stOK.Render("✓"), eFail: stFail.Render("✗"), eInfo: stDim.Render("·")}[e.kind]
		lines = append(lines, " "+stDim.Render(e.at.Format("15:04:05"))+" "+glyph+" "+e.text)
		for _, dl := range e.detail {
			lines = append(lines, "            "+stDim.Render("│ "+dl))
		}
	}
	if n := h - 2; len(lines) > n {
		lines = lines[len(lines)-max(0, n):]
	}
	title := "Command log"
	if m.running > 0 {
		title += fmt.Sprintf(" · %d running", m.running)
	}
	return box(title, lines, w, h, false)
}

func (m *Model) bar() string {
	var left string
	if m.filtering {
		m.filterIn.SetWidth(max(10, m.w/3))
		left = " " + m.filterIn.View() + stDim.Render("   enter apply · esc clear")
	} else {
		left = " " + hints("tab", "panel", "j/k", "move", "enter", "actions", "/", "filter", "r", "refresh", "?", "keys", "q", "quit")
	}
	var right string
	switch {
	case m.snapErr != "":
		right = stFail.Render("● tailscaled unreachable")
	case !m.loaded:
		right = stDim.Render("● loading")
	default:
		right = stOK.Render("●") + stDim.Render(" live · every "+m.cfg.Interval.String())
	}
	return pad(left, m.w-width(right)-1) + right + " "
}

// --- popups -------------------------------------------------------------------

func (m *Model) renderPopup() string {
	p := m.pop
	w := min(m.w-4, 76)
	in := w - 4
	var lines []string
	title := p.title
	switch p.kind {
	case popHelp:
		lines = helpLines()
	case popMenu:
		for i, a := range p.acts {
			via := "you"
			if a.Mode == actions.Elevated {
				via = "root"
			}
			key := pad(a.Key, 2)
			if a.Disabled != "" {
				via = "unavailable"
			}
			plain := key + " " + pad(a.Label, in-16) + rpad(via, 13)
			styled := stKey.Render(key) + " " + pad(a.Label, in-16) + stDim.Render(rpad(via, 13))
			if a.Disabled != "" {
				styled = stDim.Render(plain)
			}
			lines = append(lines, row(plain, styled, in, i == p.cursor, true))
		}
		if p.notice != "" {
			lines = append(lines, "")
			for _, l := range wrap(p.notice, in) {
				lines = append(lines, stWarn.Render(l))
			}
		}
		lines = append(lines, "", hints("enter", "choose", "key", "jump", "esc", "close"))
	case popPlan:
		a := p.plan
		title = "Plan · " + a.Label
		command, runsAs := m.cfg.Exec.Describe(a)
		lines = append(lines, styledKV("Command", command, in, stBold)...)
		if a.FollowUp != nil {
			nextCmd, _ := m.cfg.Exec.Describe(*a.FollowUp)
			lines = append(lines, styledKV("Then", nextCmd, in, stBold)...)
		}
		lines = append(lines, styledKV("Runs as", runsAs, in, lipgloss.NewStyle())...)
		lines = append(lines, styledKV("Effect", a.Effect, in, lipgloss.NewStyle())...)
		if a.Risk != "" {
			lines = append(lines, styledKV("Risk", a.Risk, in, stWarn)...)
		}
		if a.Mode == actions.Elevated {
			note := "Only this allowlisted operation is elevated; lazytailscale never makes you a Tailscale operator."
			switch m.cfg.Exec.Elev.Method {
			case elevate.Sudo:
				note += " If a password is needed, lazytailscale prompts for it here and passes it to sudo."
			case elevate.Doas:
				note += " If a password is needed, the terminal is handed to doas to ask for it."
			}
			lines = append(lines, "")
			for _, l := range wrap(note, in) {
				lines = append(lines, stDim.Render(l))
			}
		}
		lines = append(lines, "", hints("y", "run", "esc", "back"))
	case popPassword:
		a := p.plan
		command, runsAs := m.cfg.Exec.Describe(a)
		lines = append(lines, styledKV("Command", command, in, stBold)...)
		lines = append(lines, styledKV("Runs as", runsAs, in, lipgloss.NewStyle())...)
		lines = append(lines, "")
		if p.busy {
			lines = append(lines, stDim.Render("Authenticating…"))
		} else {
			lines = append(lines, p.input.View())
			if p.inputErr != "" {
				for _, l := range wrap(p.inputErr, in) {
					lines = append(lines, stFail.Render(l))
				}
			}
			lines = append(lines, "", hints("enter", "authenticate", "ctrl+t", "terminal prompt", "esc", "cancel"))
		}
	case popFile:
		lines = m.renderFilePicker(p.picker, in)
	case popInput:
		isPath := p.spec.Kind == actions.InputFile || p.spec.Kind == actions.InputDir
		lines = append(lines, wrap(p.spec.Prompt, in)...)
		if isPath && p.baseDir != "" {
			lines = append(lines, stDim.Render(pad("Dir: "+shortPath(p.baseDir, p.homeDir), in)))
		}
		lines = append(lines, "", p.input.View())
		switch {
		case p.inputErr != "":
			for _, l := range wrap(p.inputErr, in) {
				lines = append(lines, stFail.Render(l))
			}
		case p.tabNotice != "":
			lines = append(lines, stDim.Render(p.tabNotice))
		case len(p.tabMatches) > 0:
			lines = append(lines, renderTabMatches(p.tabMatches, p.tabIdx, in))
		}
		if isPath {
			lines = append(lines, "", hints("tab", "complete", "enter", "continue", "esc", "back"))
		} else {
			lines = append(lines, "", hints("enter", "continue", "esc", "cancel"))
		}
	}
	body := make([]string, len(lines))
	for i, l := range lines {
		body[i] = " " + l
	}
	h := min(len(body)+2, m.h-2)
	return box(" "+title+" ", body, w, h, true)
}

func (m *Model) renderFilePicker(fp *filePicker, in int) []string {
	var lines []string
	dirLabel := shortPath(fp.dir, fp.home)
	var meta string
	if fp.filter != "" && !fp.filtering {
		meta += " /" + fp.filter
	}
	if fp.showHidden {
		meta += " [hidden]"
	}
	header := stBold.Render(pad(dirLabel, max(8, in-width(meta))))
	if meta != "" {
		header += stDim.Render(meta)
	}
	lines = append(lines, header)
	if fp.filtering {
		fp.filterIn.SetWidth(max(10, in-4))
		lines = append(lines, fp.filterIn.View())
	}
	lines = append(lines, "")

	overhead := 4
	if fp.filtering {
		overhead++
	}
	if fp.err != "" {
		overhead++
	}
	listRows := max(3, min(14, max(6, m.h-4)-overhead))

	vis := fp.visible()
	if len(vis) == 0 {
		msg := "empty directory"
		if fp.filter != "" {
			if fp.dirOnly {
				msg = "no folders match /" + fp.filter
			} else {
				msg = "no files match /" + fp.filter
			}
		}
		lines = append(lines, stDim.Render(msg))
	} else {
		const sizeW = 9
		nameW := max(10, in-sizeW-1)
		entryLines := make([]string, 0, len(vis))
		cur := max(0, min(fp.cursor, len(vis)-1))
		for i, e := range vis {
			var plain, styled string
			switch {
			case e.saveHere:
				label := ". (save in this folder)"
				plain = pad(label, nameW) + " " + rpad("here", sizeW)
				styled = stOK.Render(pad(label, nameW)) + " " + stDim.Render(rpad("here", sizeW))
			case e.isDir:
				name := e.name + "/"
				plain = pad(name, nameW) + " " + rpad("dir", sizeW)
				styled = stAccent.Render(pad(name, nameW)) + " " + stDim.Render(rpad("dir", sizeW))
			default:
				sz := actions.Bytes(e.size)
				plain = pad(e.name, nameW) + " " + rpad(sz, sizeW)
				styled = pad(e.name, nameW) + " " + stDim.Render(rpad(sz, sizeW))
			}
			entryLines = append(entryLines, row(plain, styled, in, i == cur, true))
		}
		lines = append(lines, window(entryLines, cur, listRows)...)
	}

	if fp.err != "" {
		lines = append(lines, stFail.Render(pad(fp.err, in)))
	}
	switch {
	case fp.filtering:
		lines = append(lines, "", hints("enter", "apply", "esc", "clear"))
	case fp.dirOnly:
		lines = append(lines, "", hints("enter", "open/save", "s", "save here", "h", "up", "/", "filter", "i", "path", "esc", "back"))
	default:
		lines = append(lines, "", hints("enter", "pick", "h", "up", "/", "filter", "i", "path", ".", "dot", "esc", "back"))
	}
	return lines
}

func renderTabMatches(matches []string, active, in int) string {
	const limit = 6
	start := 0
	if active >= limit {
		start = min(active-limit+1, len(matches)-limit)
	}
	end := min(len(matches), start+limit)
	shown := matches[start:end]
	extra := len(matches) - len(shown)
	parts := make([]string, 0, len(shown)+1)
	for i, m := range shown {
		if start+i == active {
			parts = append(parts, stKey.Render(m))
		} else {
			parts = append(parts, stDim.Render(m))
		}
	}
	if extra > 0 {
		parts = append(parts, stDim.Render(fmt.Sprintf("(+%d more)", extra)))
	}
	return pad(strings.Join(parts, "  "), in)
}

func styledKV(label, value string, w int, st lipgloss.Style) []string {
	vs := wrap(value, w-labelW)
	out := make([]string, len(vs))
	for i, v := range vs {
		prefix := strings.Repeat(" ", labelW)
		if i == 0 {
			prefix = stDim.Render(pad(label, labelW))
		}
		out[i] = prefix + st.Render(v)
	}
	return out
}

func helpLines() []string {
	section := func(s string) string { return stAccent.Render(s) }
	return []string{
		section("Navigation"),
		hints("tab / shift+tab", "next / previous panel", "1-5", "jump to panel"),
		hints("j k", "move", "g G", "top / bottom", "pgup pgdn", "page"),
		hints("/", "filter peers", "esc", "clear filter", "r", "refresh now"),
		"",
		section("Actions"),
		hints("enter", "action menu for the selection"),
		hints("p", "ping", "s", "ssh / receive file", "f", "send file", "e / x", "set / clear exit node"),
		hints("c / C", "copy IP / DNS name", "n", "netcheck", "u / d", "connect / disconnect"),
		hints("t", "test route", "o", "open route", "D", "disable route / delete inbox"),
		hints("L", "load accounts", "w", "switch account", "I", "check inbox", "S", "save copy"),
		"",
		stDim.Render("Changes and root operations always show a plan first; press y to run."),
		"",
		hints("q", "quit", "?", "close"),
	}
}

// --- formatting ---------------------------------------------------------------

// since describes how long ago t was, e.g. "just now" or "3m ago".
func since(t, now time.Time) string {
	if t.IsZero() || t.Year() < 2000 {
		return "never"
	}
	if d := now.Sub(t); d >= 5*time.Second {
		return duration(d) + " ago"
	}
	return "just now"
}

// ago is a compact age for list columns, e.g. "3d".
func ago(t, now time.Time) string {
	if t.IsZero() || t.Year() < 2000 {
		return "never"
	}
	return duration(now.Sub(t))
}

func duration(d time.Duration) string {
	switch {
	case d < time.Minute:
		return fmt.Sprintf("%ds", max(0, int(d.Seconds())))
	case d < time.Hour:
		return fmt.Sprintf("%dm", int(d.Minutes()))
	case d < 48*time.Hour:
		return fmt.Sprintf("%dh", int(d.Hours()))
	default:
		return fmt.Sprintf("%dd", int(d.Hours()/24))
	}
}

func plural(n int) string {
	if n == 1 {
		return ""
	}
	return "s"
}
