// PROTOTYPE — throwaway. Variant C: health-first "doctor" — verdict, checklist, path map, fix plan.
package main

import (
	"fmt"
	"strings"

	"charm.land/lipgloss/v2"
)

type doctorVariant struct {
	cursor int
	seeded bool
}

func (v *doctorVariant) key() string     { return "C" }
func (v *doctorVariant) title() string   { return "Doctor (health-first)" }
func (v *doctorVariant) capturing() bool { return false }

func (v *doctorVariant) help() []string {
	return []string{
		hints("j k", "move between checks"),
		hints("enter / f", "plan the fix for the selected check"),
		hints("p", "ping the peer behind a path check"),
		hints("a", "all actions for the selected check's subject"),
		hints("r", "re-run every check"),
	}
}

// seed opens on the most severe finding.
func (v *doctorVariant) seed(m *model) {
	if v.seeded {
		return
	}
	v.seeded = true
	for _, want := range []string{"fail", "warn"} {
		for i, c := range m.checks {
			if c.Status == want {
				v.cursor = i
				return
			}
		}
	}
}

func (v *doctorVariant) subject(m *model, c Check) (string, []Action) {
	for _, p := range m.snap.Peers {
		if p.Name == c.Peer {
			return p.Name, peerActions(p)
		}
	}
	for _, r := range m.snap.Serve {
		if c.Group == "Serve" && c.Name == fmt.Sprintf(":%d %s", r.Port, r.name()) {
			return c.Name, serveActions(m.snap, r)
		}
	}
	return m.snap.Self.Name, selfActions(m.snap)
}

func (v *doctorVariant) update(m *model, k string) {
	v.seed(m)
	switch k {
	case "j", "down":
		v.cursor++
	case "k", "up":
		v.cursor--
	}
	v.cursor = max(0, min(v.cursor, len(m.checks)-1))
	if len(m.checks) == 0 {
		return
	}
	c := m.checks[v.cursor]
	switch k {
	case "enter", "f":
		if c.Fix != nil {
			m.openPlan(*c.Fix)
		} else {
			m.log("info", c.Name+": nothing to fix")
		}
	case "a":
		m.openActions(v.subject(m, c))
	case "p":
		if c.Peer != "" {
			_, acts := v.subject(m, c)
			m.openPlan(acts[0])
		}
	}
}

func (v *doctorVariant) view(m *model, w, h int) string {
	s := m.snap
	v.seed(m)
	v.cursor = max(0, min(v.cursor, len(m.checks)-1))
	ok, warn, fail := tally(m.checks)

	verdict := stOK.Render("✔ All clear")
	switch {
	case fail > 0:
		verdict = stFail.Render(fmt.Sprintf("✖ %d problem%s", fail, plural(fail)))
		if warn > 0 {
			verdict += "  " + stWarn.Render(fmt.Sprintf("▲ %d warning%s", warn, plural(warn)))
		}
	case warn > 0:
		verdict = stWarn.Render(fmt.Sprintf("▲ %d warning%s", warn, plural(warn)))
	}
	verdict += stDim.Render(fmt.Sprintf("   ✔ %d healthy · checked %s · %s", ok, s.At.Format("15:04:05"), s.Source))
	up := 0
	for _, r := range s.Serve {
		if r.Reach == "up" {
			up++
		}
	}
	chain := fmt.Sprintf("tailnet → %s %s → serve %d/%d up → peers %d/%d online",
		s.Self.Name, s.Backend, up, len(s.Serve), s.online(), len(s.Peers))
	banner := box(" Is my network OK? ", []string{" " + stBold.Render(verdict), " " + stDim.Render(chain)}, w, 4, fail > 0, false)

	footer := " " + hints("j/k", "check", "enter", "plan fix", "a", "actions", "p", "ping", "r", "re-run")
	if n := len(m.events); n > 0 {
		e := m.events[n-1]
		footer += stDim.Render("   last: ") + eventStyle(e.Kind).Render(e.Kind) + " " + e.Text
	}

	bodyH := h - 4 - 1
	leftW := max(40, w*48/100)
	rightW := w - leftW

	var lines []string
	cursorLine, group := 0, ""
	for i, c := range m.checks {
		if c.Group != group {
			group = c.Group
			lines = append(lines, stAcc.Render(strings.ToUpper(group)))
		}
		plain := fmt.Sprintf(" %s %s %s", glyph(c.Status), pad(c.Name, 20), c.Detail)
		styled := " " + statusStyle(c.Status).Render(glyph(c.Status)) + " " + pad(c.Name, 20) + " " + stDim.Render(c.Detail)
		if i == v.cursor {
			cursorLine = len(lines)
		}
		lines = append(lines, selectable(plain, leftW-4, i == v.cursor, styled))
	}
	for i := range lines {
		lines[i] = " " + lines[i]
	}
	checks := box(" Checks ", window(lines, cursorLine, bodyH-2), leftW, bodyH, true, false)

	var sel Check
	if len(m.checks) > 0 {
		sel = m.checks[v.cursor]
	}
	mapLines := []string{" " + stBold.Render(s.Self.Name) + stDim.Render(" (you) · "+s.Self.IPv4)}
	for i, p := range s.Peers {
		branch := "├"
		if i == len(s.Peers)-1 && len(s.Serve) == 0 {
			branch = "└"
		}
		var link string
		switch p.path() {
		case "direct":
			link = stOK.Render(pathLink("━━ direct ", "━", "▸"))
		case "offline":
			link = stDim.Render(pathLink("── ✕ offline ", "─", "▹"))
		case "idle":
			link = stDim.Render(pathLink("┄┄ idle ", "┄", "▹"))
		default:
			link = stWarn.Render(pathLink("┄┄ relay "+p.Relay+" ", "┄", "▸"))
		}
		tail := ms(p.LatencyMS)
		if !p.Online {
			tail = " · " + ago(p.LastSeen)
		}
		name := pad(p.Name, 14)
		if p.Name == sel.Peer {
			name = stSel.Render(name)
		}
		mapLines = append(mapLines, " "+stDim.Render(branch+"─")+link+" "+name+stDim.Render(tail))
	}
	if len(s.Serve) > 0 {
		mapLines = append(mapLines, " "+stDim.Render("│"), " "+stDim.Render("└─ serves to tailnet"))
		for _, r := range s.Serve {
			arrow := stOK.Render("◂━━")
			if r.Reach != "up" {
				arrow = stFail.Render("◂╳─")
			}
			lbl := pad(fmt.Sprintf(":%d %s", r.Port, r.name()), 20)
			if sel.Group == "Serve" && sel.Name == fmt.Sprintf(":%d %s", r.Port, r.name()) {
				lbl = stSel.Render(lbl)
			}
			mapLines = append(mapLines, "    "+arrow+" "+lbl+" "+statusStyle(r.Reach).Render(r.Reach))
		}
	}
	mapH := min(len(mapLines)+2, bodyH/2+2)
	pathMap := box(" Paths from this device ", mapLines, rightW, mapH, false, false)

	dw := rightW - 4
	det := []string{statusStyle(sel.Status).Render(glyph(sel.Status)+" "+sel.Name) + stDim.Render("  "+sel.Group), ""}
	det = append(det, kv("Status", sel.Detail, dw)...)
	if sel.Why != "" {
		det = append(det, "")
		det = append(det, kv("Why", sel.Why, dw)...)
	}
	if sel.Fix != nil {
		det = append(det, "")
		det = append(det, kv("Fix", stBold.Render(sel.Fix.Label), dw)...)
		det = append(det, kv("Command", sel.Fix.Command, dw)...)
		det = append(det, kv("Runs as", sel.Fix.Via, dw)...)
		det = append(det, "", hints("enter", "plan this fix"))
	} else if sel.Status == "ok" {
		det = append(det, "", stDim.Render("Healthy — nothing to do."))
	}
	for i := range det {
		det[i] = " " + det[i]
	}
	detail := box(" Finding ", det, rightW, bodyH-mapH, false, false)

	body := lipgloss.JoinHorizontal(lipgloss.Top, checks, lipgloss.JoinVertical(lipgloss.Left, pathMap, detail))
	return banner + "\n" + body + "\n" + footer
}

func pathLink(label, fill, head string) string {
	return label + strings.Repeat(fill, max(1, 17-width(label))) + head
}

func plural(n int) string {
	if n == 1 {
		return ""
	}
	return "s"
}
