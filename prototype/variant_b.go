// PROTOTYPE — throwaway. Variant B: k9s-style single resource table with :command and /filter.
package main

import (
	"fmt"
	"strings"
)

type tableVariant struct {
	res, filter, mode, input string
	cursor                   int
}

var resources = []string{"peers", "serve", "accounts", "derp", "health", "log"}

func (v *tableVariant) key() string     { return "B" }
func (v *tableVariant) title() string   { return "Resource table (k9s-style)" }
func (v *tableVariant) capturing() bool { return v.mode != "" }

func (v *tableVariant) help() []string {
	return []string{
		hints(":", "switch resource ("+strings.Join(resources, ", ")+")"),
		hints("/", "filter rows · esc clears"),
		hints("j k g G", "move, top, bottom"),
		hints("enter", "action menu for row"),
		hints("row keys", "shown in the header, e.g. p ping · s ssh"),
	}
}

type row struct {
	cells   []string
	status  string
	title   string
	actions []Action
}

func (v *tableVariant) rows(m *model) ([]string, []row) {
	s := m.snap
	var hdr []string
	var rs []row
	switch v.res {
	case "peers":
		hdr = []string{"NAME", "STATUS", "OS", "IPV4", "PATH", "LATENCY", "RX", "TX", "SEEN", "EXIT"}
		for _, p := range s.Peers {
			st, lat, exit := "online", "—", ""
			if !p.Online {
				st = "offline"
			}
			if p.LatencyMS > 0 && p.Online {
				lat = fmt.Sprintf("%dms", p.LatencyMS)
			}
			if p.ExitActive {
				exit = "in use"
			} else if p.ExitOption {
				exit = "offered"
			}
			seen := "now"
			if !p.Online {
				seen = ago(p.LastSeen)
			}
			rs = append(rs, row{cells: []string{p.Name, st, p.OS, p.IPv4, p.path(), lat, bytes(p.Rx), bytes(p.Tx), seen, exit},
				status: p.status(), title: p.Name, actions: peerActions(p)})
		}
	case "serve":
		hdr = []string{"PORT", "PROTO", "PATH", "TARGET", "NAME", "FUNNEL", "REACH"}
		for _, r := range s.Serve {
			st := map[string]string{"up": "ok", "refused": "fail"}[r.Reach]
			funnel := "off"
			if r.Funnel {
				funnel = "ON"
			}
			rs = append(rs, row{cells: []string{fmt.Sprint(r.Port), r.Proto, r.Path, r.Target, r.Label, funnel, r.Reach},
				status: st, title: fmt.Sprintf(":%d", r.Port), actions: serveActions(s, r)})
		}
	case "accounts":
		hdr = []string{"CURRENT", "ACCOUNT", "TAILNET"}
		for _, a := range s.Accounts {
			cur, st := "", "off"
			if a.Current {
				cur, st = "✔", "ok"
			}
			rs = append(rs, row{cells: []string{cur, a.Name, a.Tailnet}, status: st, title: a.Name, actions: accountActions(a)})
		}
	case "derp":
		hdr = []string{"REGION", "NAME", "LATENCY", "PREFERRED"}
		for _, r := range s.Regions {
			pref, st := "", "off"
			if r.Preferred {
				pref, st = "★", "ok"
			}
			rs = append(rs, row{cells: []string{r.Code, r.Name, fmt.Sprintf("%dms", r.LatencyMS), pref}, status: st, title: r.Code,
				actions: selfActions(s)[:1]})
		}
	case "health":
		hdr = []string{"", "GROUP", "CHECK", "DETAIL"}
		for _, c := range m.checks {
			var acts []Action
			if c.Fix != nil {
				acts = []Action{*c.Fix}
			}
			rs = append(rs, row{cells: []string{glyph(c.Status), c.Group, c.Name, c.Detail}, status: c.Status, title: c.Name, actions: acts})
		}
	case "log":
		hdr = []string{"TIME", "KIND", "EVENT"}
		for i := len(m.events) - 1; i >= 0; i-- {
			e := m.events[i]
			st := map[string]string{"sim": "", "result": "ok", "error": "fail"}[e.Kind]
			rs = append(rs, row{cells: []string{e.At.Format("15:04:05"), e.Kind, e.Text}, status: st})
		}
	}
	if v.filter != "" {
		var out []row
		for _, r := range rs {
			if strings.Contains(strings.ToLower(strings.Join(r.cells, " ")+" "+r.status), strings.ToLower(v.filter)) {
				out = append(out, r)
			}
		}
		rs = out
	}
	return hdr, rs
}

func (v *tableVariant) update(m *model, k string) {
	if v.mode != "" {
		switch k {
		case "esc":
			v.mode, v.input = "", ""
		case "enter", "tab":
			if v.mode == "filter" {
				v.filter, v.mode, v.input = v.input, "", ""
				v.cursor = 0
				return
			}
			match := ""
			for _, r := range resources {
				if v.input != "" && strings.HasPrefix(r, strings.TrimSpace(v.input)) {
					match = r
					break
				}
			}
			if k == "tab" {
				if match != "" {
					v.input = match
				}
				return
			}
			if match == "" {
				m.log("error", "unknown resource :"+v.input)
			} else {
				v.res, v.filter, v.cursor = match, "", 0
			}
			v.mode, v.input = "", ""
		case "backspace":
			if r := []rune(v.input); len(r) > 0 {
				v.input = string(r[:len(r)-1])
			}
		case "space":
			v.input += " "
		default:
			if len([]rune(k)) == 1 {
				v.input += k
			}
		}
		return
	}
	_, rs := v.rows(m)
	switch k {
	case ":":
		v.mode = "cmd"
	case "/":
		v.mode, v.input = "filter", v.filter
	case "esc":
		v.filter = ""
	case "j", "down":
		v.cursor++
	case "k", "up":
		v.cursor--
	case "g":
		v.cursor = 0
	case "G":
		v.cursor = len(rs) - 1
	case "enter", "space":
		if v.cursor < len(rs) {
			m.openActions(rs[v.cursor].title, rs[v.cursor].actions)
		}
	default:
		if v.cursor < len(rs) {
			m.shortcut(rs[v.cursor].actions, k)
		}
	}
	v.cursor = max(0, min(v.cursor, len(rs)-1))
}

func (v *tableVariant) view(m *model, w, h int) string {
	s := m.snap
	hdr, rs := v.rows(m)
	v.cursor = max(0, min(v.cursor, len(rs)-1))

	ex := s.exitNode()
	if ex == "" {
		ex = "none"
	}
	info := []string{
		stWarn.Render("Tailnet: ") + s.Tailnet,
		stWarn.Render("Self:    ") + s.Self.Name + " (" + s.Self.IPv4 + ")",
		stWarn.Render("State:   ") + s.Backend + " · exit " + ex,
		stWarn.Render("DNS:     ") + s.MagicDNS,
		stWarn.Render("TS Rev:  ") + s.Version,
	}
	var keys []string
	if v.cursor < len(rs) {
		for _, a := range rs[v.cursor].actions {
			keys = append(keys, stKey.Render("<"+a.Key+">")+" "+pad(a.Label, 18))
		}
	}
	keys = append(keys, stKey.Render("<enter>")+" "+pad("Actions", 14), stKey.Render("<:>")+" "+pad("Resource", 18),
		stKey.Render("</>")+" "+pad("Filter", 18))
	logo := []string{
		`  _        _ _          _   `,
		` | |_ __ _(_) |_ _  ___| |_ `,
		` |  _/ _' | | | ' \/ -_)  _|`,
		`  \__\__,_|_|_|_||_\___|\__|`,
	}
	infoW, logoW := 44, 29
	keyW := w - infoW - logoW
	showLogo := keyW >= 30
	if !showLogo {
		keyW = w - infoW
	}
	cols := max(1, keyW/24)
	var head []string
	for i := 0; i < 5; i++ {
		line := pad(info[i], infoW)
		kl := ""
		for c := 0; c < cols; c++ {
			if idx := c*5 + i; idx < len(keys) {
				kl += pad(keys[idx], 24)
			}
		}
		line += pad(kl, keyW)
		if showLogo && i < len(logo) {
			line += stWarn.Render(logo[i])
		}
		head = append(head, line)
	}

	prompt := ""
	switch v.mode {
	case "cmd":
		var sug []string
		for _, r := range resources {
			if strings.HasPrefix(r, v.input) {
				sug = append(sug, r)
			}
		}
		prompt = stKey.Render(" > :") + v.input + stSel.Render(" ") + "   " + stDim.Render(strings.Join(sug, "  ")+"   (tab complete · enter go · esc cancel)")
	case "filter":
		prompt = stKey.Render(" > /") + v.input + stSel.Render(" ") + "   " + stDim.Render("(enter apply · esc cancel)")
	}
	head = append(head, prompt)

	tableH := h - len(head) - 1
	iw := w - 2
	cw := make([]int, len(hdr))
	for i, hd := range hdr {
		cw[i] = width(hd)
	}
	for _, r := range rs {
		for i, c := range r.cells {
			cw[i] = max(cw[i], min(width(c), 40))
		}
	}
	total := 0
	for _, c := range cw {
		total += c + 2
	}
	if len(cw) > 0 && total < iw {
		cw[len(cw)-1] += iw - total
	}
	line := func(cells []string) string {
		var b strings.Builder
		for i, c := range cells {
			b.WriteString(" " + pad(c, cw[i]) + " ")
		}
		return b.String()
	}
	body := []string{stBold.Render(pad(line(hdr), iw))}
	var lines []string
	for i, r := range rs {
		l := line(r.cells)
		if i == v.cursor {
			lines = append(lines, stSel.Render(pad(l, iw)))
		} else {
			lines = append(lines, statusStyle(r.status).Render(pad(l, iw)))
		}
	}
	if len(rs) == 0 {
		lines = append(lines, stDim.Render(" no rows"))
	}
	body = append(body, window(lines, v.cursor, tableH-3)...)
	scope := "all"
	if v.filter != "" {
		scope = "/" + v.filter
	}
	title := fmt.Sprintf(" %s(%s)[%d] ", strings.ToUpper(v.res[:1])+v.res[1:], scope, len(rs))
	table := box(title, body, w, tableH, true, true)

	crumb := stSel.Render(stAcc.Render(" <" + v.res + "> "))
	if v.filter != "" {
		crumb += " " + stSel.Render(stWarn.Render(" <filter "+v.filter+"> "))
	}
	return strings.Join(head, "\n") + "\n" + table + "\n" + crumb
}
