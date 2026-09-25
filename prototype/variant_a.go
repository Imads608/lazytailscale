// PROTOTYPE — throwaway. Variant A: lazygit-style stacked panels + detail + command log.
package main

import (
	"fmt"
	"strings"

	"charm.land/lipgloss/v2"
)

type panesVariant struct {
	panel  int
	cursor [4]int
}

func (v *panesVariant) key() string     { return "A" }
func (v *panesVariant) title() string   { return "Panes (lazygit-style)" }
func (v *panesVariant) capturing() bool { return false }

func (v *panesVariant) help() []string {
	return []string{
		hints("tab / shift+tab / h l", "move between panels"),
		hints("1-4", "jump to Status, Peers, Serve, Accounts"),
		hints("j k", "move within panel"),
		hints("enter", "action menu for selection"),
		hints("p s f c e", "peer: ping, ssh, send file, copy IP, exit node"),
		hints("n u d", "status: netcheck, reconnect, disconnect"),
		hints("t o D", "serve: test, open, disable"),
	}
}

func (v *panesVariant) count(m *model, panel int) int {
	return [4]int{1, len(m.snap.Peers), len(m.snap.Serve), len(m.snap.Accounts)}[panel]
}

func (v *panesVariant) clamp(m *model) {
	for i := range v.cursor {
		v.cursor[i] = max(0, min(v.cursor[i], v.count(m, i)-1))
	}
}

func (v *panesVariant) selection(m *model) (string, []Action) {
	v.clamp(m)
	c := v.cursor[v.panel]
	switch v.panel {
	case 1:
		if len(m.snap.Peers) > 0 {
			p := m.snap.Peers[c]
			return p.Name, peerActions(p)
		}
	case 2:
		if len(m.snap.Serve) > 0 {
			r := m.snap.Serve[c]
			return fmt.Sprintf(":%d %s", r.Port, r.name()), serveActions(m.snap, r)
		}
	case 3:
		if len(m.snap.Accounts) > 0 {
			a := m.snap.Accounts[c]
			return a.Name, accountActions(a)
		}
	default:
		return m.snap.Self.Name, selfActions(m.snap)
	}
	return "", nil
}

func (v *panesVariant) update(m *model, k string) {
	switch k {
	case "tab", "l", "right":
		v.panel = (v.panel + 1) % 4
	case "shift+tab", "h", "left":
		v.panel = (v.panel + 3) % 4
	case "1", "2", "3", "4":
		v.panel = int(k[0] - '1')
	case "j", "down":
		v.cursor[v.panel]++
	case "k", "up":
		v.cursor[v.panel]--
	case "enter", "space":
		m.openActions(v.selection(m))
	default:
		_, acts := v.selection(m)
		m.shortcut(acts, k)
	}
	v.clamp(m)
}

func (v *panesVariant) list(lines, plain []string, iw int, panel int) []string {
	out := make([]string, len(lines))
	for i := range lines {
		if i >= len(plain) {
			out[i] = lines[i]
			continue
		}
		sel := i == v.cursor[panel]
		switch {
		case sel && v.panel == panel:
			out[i] = stSel.Render(pad(plain[i], iw))
		case sel:
			out[i] = stBold.Render(pad(plain[i], iw))
		default:
			out[i] = lines[i]
		}
	}
	return out
}

func (v *panesVariant) view(m *model, w, h int) string {
	s := m.snap
	v.clamp(m)
	avail := h - 1
	leftW := max(30, min(46, w*36/100))
	rightW := w - leftW
	iw := leftW - 2

	_, warn, fail := tally(m.checks)
	ex := s.exitNode()
	if ex == "" {
		ex = "none"
	}
	state := stOK.Render("● " + s.Backend)
	if s.Backend != "Running" {
		state = stFail.Render("● " + s.Backend)
	}
	status := []string{
		state + "  " + stBold.Render(s.Self.Name),
		"  " + s.Tailnet,
		"  " + s.Self.IPv4 + stDim.Render(" · exit ") + ex,
		"  " + stFail.Render(fmt.Sprintf("✖ %d", fail)) + "  " + stWarn.Render(fmt.Sprintf("▲ %d", warn)) + stDim.Render("  checks"),
	}
	if v.panel == 0 {
		status[0] = stSel.Render(pad(fmt.Sprintf("● %s  %s", s.Backend, s.Self.Name), iw))
	}

	var pl, pp []string
	for _, p := range s.Peers {
		lat := ""
		if p.Online && p.LatencyMS > 0 {
			lat = fmt.Sprintf("%dms", p.LatencyMS)
		} else if !p.Online {
			lat = ago(p.LastSeen)
		}
		rest := fmt.Sprintf(" %s %s%s", pad(p.Name, iw-20), pad(p.path(), 11), rpad(lat, 5))
		pl = append(pl, peerDot(p)+rest)
		pp = append(pp, "●"+rest)
	}
	var sl, sp []string
	for _, r := range s.Serve {
		t := fmt.Sprintf(":%-5d → %s", r.Port, pad(r.name(), iw-18))
		sl = append(sl, t+" "+statusStyle(r.Reach).Render(rpad(r.Reach, 8)))
		sp = append(sp, t+" "+rpad(r.Reach, 8))
	}
	var al, ap []string
	for _, a := range s.Accounts {
		mark := "  "
		if a.Current {
			mark = "✔ "
		}
		al = append(al, stOK.Render(mark)+a.Name)
		ap = append(ap, mark+a.Name)
	}
	if len(s.Accounts) == 0 {
		al = wrap(stDim.Render(s.AccountsNote), iw)
	}

	statusH := len(status) + 2
	serveH := max(3, len(sl)+2)
	acctH := max(3, len(al)+2)
	peersH := max(4, avail-statusH-serveH-acctH)
	title := func(n int, name string) string { return fmt.Sprintf("[%d] %s", n+1, name) }
	left := lipgloss.JoinVertical(lipgloss.Left,
		box(title(0, "Status"), status, leftW, statusH, v.panel == 0, false),
		box(title(1, "Peers")+fmt.Sprintf(" %d/%d", s.online(), len(s.Peers)),
			window(v.list(pl, pp, iw, 1), v.cursor[1], peersH-2), leftW, peersH, v.panel == 1, false),
		box(title(2, "Serve"), v.list(sl, sp, iw, 2), leftW, serveH, v.panel == 2, false),
		box(title(3, "Accounts"), v.list(al, ap, iw, 3), leftW, acctH, v.panel == 3, false),
	)

	logH := max(5, min(10, avail/3))
	detH := avail - logH
	name, acts := v.selection(m)
	det := v.details(m, rightW-4)
	det = append(det, "")
	var hk []string
	for _, a := range acts {
		hk = append(hk, a.Key, strings.ToLower(a.Label))
	}
	det = append(det, hints(append([]string{"enter", "menu"}, hk...)...))
	for i := range det {
		det[i] = " " + det[i]
	}
	var logs []string
	for _, e := range m.events {
		logs = append(logs, " "+stDim.Render(e.At.Format("15:04:05"))+" "+eventStyle(e.Kind).Render(pad(e.Kind, 7))+e.Text)
	}
	if n := logH - 2; len(logs) > n {
		logs = logs[len(logs)-n:]
	}
	right := lipgloss.JoinVertical(lipgloss.Left,
		box(panelNames[v.panel]+" · "+name, det, rightW, detH, false, false),
		box("Command log", logs, rightW, logH, false, false),
	)
	bar := " " + hints("tab", "panel", "j/k", "move", "enter", "actions", "r", "refresh", "?", "keys")
	return lipgloss.JoinHorizontal(lipgloss.Top, left, right) + "\n" + bar
}

var panelNames = []string{"Status", "Peer", "Serve route", "Account"}

func eventStyle(kind string) lipgloss.Style {
	switch kind {
	case "sim":
		return stAcc
	case "result":
		return stOK
	case "error":
		return stFail
	default:
		return stDim
	}
}

func (v *panesVariant) details(m *model, w int) []string {
	s := m.snap
	var d []string
	add := func(k, val string) { d = append(d, kv(k, val, w)...) }
	switch v.panel {
	case 0:
		d = append(d, stBold.Render(s.Self.Name)+stDim.Render("  this device"), "")
		add("Backend", s.Backend+" · v"+s.Version)
		add("Tailnet", s.Tailnet)
		add("Addresses", s.Self.IPv4+"  "+s.Self.IPv6)
		add("DNS", s.Self.DNS)
		if s.KeyExpiry != nil {
			add("Key", "expires in "+until(*s.KeyExpiry))
		}
		if len(s.Health) == 0 {
			add("Health", "no warnings")
		}
		for _, h := range s.Health {
			add("Health", h)
		}
		if len(s.Regions) > 0 {
			d = append(d, "", stDim.Render("DERP regions"))
			for _, r := range s.Regions {
				mark := "  "
				if r.Preferred {
					mark = stOK.Render("★ ")
				}
				d = append(d, fmt.Sprintf("%s%s %s %s", mark, pad(r.Code, 5), pad(r.Name, 15), rpad(fmt.Sprintf("%dms", r.LatencyMS), 6)))
			}
		}
	case 1:
		if len(s.Peers) == 0 {
			return []string{stDim.Render("no peers")}
		}
		p := s.Peers[v.cursor[1]]
		d = append(d, stBold.Render(p.Name)+"  "+stDim.Render(p.Role), "")
		st := stOK.Render("● online")
		if !p.Online {
			st = stDim.Render("○ offline · last seen " + ago(p.LastSeen))
		}
		add("Status", st)
		path := p.path()
		if p.CurAddr != "" {
			path += " · " + p.CurAddr
		}
		add("Path", path)
		if p.LatencyMS > 0 {
			add("Latency", fmt.Sprintf("%d ms", p.LatencyMS))
		}
		add("Addresses", p.IPv4+"  "+p.IPv6)
		add("DNS", p.DNS)
		add("OS", p.OS)
		add("Traffic", "↓ "+bytes(p.Rx)+"  ↑ "+bytes(p.Tx))
		if p.ExitOption {
			add("Exit node", "offered")
		}
	case 2:
		if len(s.Serve) == 0 {
			return []string{stDim.Render("no Serve routes on this device")}
		}
		r := s.Serve[v.cursor[2]]
		d = append(d, stBold.Render(fmt.Sprintf(":%d  %s", r.Port, r.name())), "")
		add("URL", fmt.Sprintf("https://%s:%d%s", s.Self.DNS, r.Port, r.Path))
		add("Target", r.Target)
		add("Reach", statusStyle(r.Reach).Render(r.Reach))
		funnel := "off (tailnet only)"
		if r.Funnel {
			funnel = stWarn.Render("ON · public internet")
		}
		add("Funnel", funnel)
	case 3:
		if len(s.Accounts) == 0 {
			return wrap(s.AccountsNote, w)
		}
		a := s.Accounts[v.cursor[3]]
		d = append(d, stBold.Render(a.Name), "")
		add("Tailnet", a.Tailnet)
		cur := "no"
		if a.Current {
			cur = "yes"
		}
		add("Current", cur)
	}
	return d
}
