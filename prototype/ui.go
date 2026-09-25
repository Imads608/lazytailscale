// PROTOTYPE — throwaway. See README.md.
package main

import (
	"strings"

	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"
)

// Design colors use the terminal's ANSI palette so HyDE/wallbash themes apply.
var (
	stOK   = lipgloss.NewStyle().Foreground(lipgloss.Color("2"))
	stWarn = lipgloss.NewStyle().Foreground(lipgloss.Color("3"))
	stFail = lipgloss.NewStyle().Foreground(lipgloss.Color("1"))
	stDim  = lipgloss.NewStyle().Foreground(lipgloss.Color("8"))
	stKey  = lipgloss.NewStyle().Foreground(lipgloss.Color("6")).Bold(true)
	stAcc  = lipgloss.NewStyle().Foreground(lipgloss.Color("4")).Bold(true)
	stBold = lipgloss.NewStyle().Bold(true)
	stSel  = lipgloss.NewStyle().Reverse(true)
	// The switcher deliberately uses a fixed truecolor pill so it never reads as part of a design.
	stProto = lipgloss.NewStyle().Background(lipgloss.Color("#ff5fd7")).Foreground(lipgloss.Color("#1a1a1a")).Bold(true)
)

func statusStyle(st string) lipgloss.Style {
	switch st {
	case "ok", "up":
		return stOK
	case "warn":
		return stWarn
	case "fail", "refused":
		return stFail
	default:
		return stDim
	}
}

func glyph(st string) string {
	switch st {
	case "ok":
		return "✔"
	case "warn":
		return "▲"
	case "fail":
		return "✖"
	case "off":
		return "·"
	default:
		return "?"
	}
}

func peerDot(p Peer) string {
	switch p.path() {
	case "offline":
		return stDim.Render("○")
	case "idle":
		return stOK.Render("◌")
	case "direct":
		return stOK.Render("●")
	default:
		return stWarn.Render("●")
	}
}

func width(s string) int { return ansi.StringWidth(s) }

func pad(s string, n int) string {
	if n <= 0 {
		return ""
	}
	if width(s) > n {
		s = ansi.Truncate(s, n, "…")
	}
	return s + strings.Repeat(" ", n-width(s))
}

func rpad(s string, n int) string {
	if width(s) >= n {
		return pad(s, n)
	}
	return strings.Repeat(" ", n-width(s)) + s
}

func fit(s string, w, h int) string {
	lines := strings.Split(s, "\n")
	out := make([]string, h)
	for i := range out {
		if i < len(lines) {
			out[i] = pad(lines[i], w)
		} else {
			out[i] = strings.Repeat(" ", w)
		}
	}
	return strings.Join(out, "\n")
}

func wrap(s string, n int) []string {
	if n <= 0 {
		return []string{s}
	}
	var out []string
	for _, para := range strings.Split(s, "\n") {
		line := ""
		for _, word := range strings.Fields(para) {
			switch {
			case line == "":
				line = word
			case width(line)+1+width(word) <= n:
				line += " " + word
			default:
				out = append(out, line)
				line = word
			}
		}
		out = append(out, line)
	}
	return out
}

// box draws a rounded border with the title set into the top edge, clipping body to fit.
func box(title string, body []string, w, h int, focused, center bool) string {
	if w < 4 || h < 2 {
		return ""
	}
	bc, tc := stDim, stDim
	if focused {
		bc, tc = stOK, stOK.Bold(true)
	}
	t := ansi.Truncate(title, w-4, "…")
	fill := w - 3 - width(t)
	left, right := 0, fill
	if center {
		left = fill / 2
		right = fill - left
	}
	top := bc.Render("╭─"+strings.Repeat("─", left)) + tc.Render(t) + bc.Render(strings.Repeat("─", right)+"╮")
	lines := []string{top}
	for i := 0; i < h-2; i++ {
		l := ""
		if i < len(body) {
			l = body[i]
		}
		lines = append(lines, bc.Render("│")+pad(l, w-2)+bc.Render("│"))
	}
	lines = append(lines, bc.Render("╰"+strings.Repeat("─", w-2)+"╯"))
	return strings.Join(lines, "\n")
}

func overlay(base, top string, w, h int) string {
	x := max(0, (w-lipgloss.Width(top))/2)
	y := max(0, (h-lipgloss.Height(top))/2)
	return lipgloss.NewCompositor(lipgloss.NewLayer(base), lipgloss.NewLayer(top).X(x).Y(y).Z(1)).Render()
}

// hints renders "key desc · key desc" pairs.
func hints(pairs ...string) string {
	var parts []string
	for i := 0; i+1 < len(pairs); i += 2 {
		parts = append(parts, stKey.Render(pairs[i])+" "+pairs[i+1])
	}
	return strings.Join(parts, stDim.Render(" · "))
}

// window returns the slice of lines that keeps cursor visible within n rows.
func window(lines []string, cursor, n int) []string {
	if n <= 0 || len(lines) <= n {
		return lines
	}
	start := min(max(0, cursor-n/2), len(lines)-n)
	return lines[start : start+n]
}

func kv(label, value string, w int) []string {
	const lw = 10
	vs := wrap(value, w-lw)
	out := []string{stDim.Render(pad(label, lw)) + vs[0]}
	for _, v := range vs[1:] {
		out = append(out, strings.Repeat(" ", lw)+v)
	}
	return out
}

func selectable(plain string, w int, selected bool, styled string) string {
	if selected {
		return stSel.Render(pad(plain, w))
	}
	return styled
}
