package ui

import (
	"strings"

	"charm.land/lipgloss/v2"
	"github.com/charmbracelet/x/ansi"
)

// Colors come from the terminal's ANSI palette so the user's theme applies.
var (
	stOK     = lipgloss.NewStyle().Foreground(lipgloss.Color("2"))
	stWarn   = lipgloss.NewStyle().Foreground(lipgloss.Color("3"))
	stFail   = lipgloss.NewStyle().Foreground(lipgloss.Color("1"))
	stDim    = lipgloss.NewStyle().Foreground(lipgloss.Color("8"))
	stKey    = lipgloss.NewStyle().Foreground(lipgloss.Color("6")).Bold(true)
	stAccent = lipgloss.NewStyle().Foreground(lipgloss.Color("4")).Bold(true)
	stBold   = lipgloss.NewStyle().Bold(true)
	stSel    = lipgloss.NewStyle().Reverse(true)
	stFocus  = lipgloss.NewStyle().Foreground(lipgloss.Color("2")).Bold(true)
)

func width(s string) int { return ansi.StringWidth(s) }

// pad truncates s with an ellipsis or pads it with spaces to exactly n cells.
func pad(s string, n int) string {
	if n <= 0 {
		return ""
	}
	if width(s) > n {
		s = ansi.Truncate(s, n, "…")
	}
	return s + strings.Repeat(" ", n-width(s))
}

// rpad right-aligns s in n cells.
func rpad(s string, n int) string {
	if width(s) >= n {
		return pad(s, n)
	}
	return strings.Repeat(" ", n-width(s)) + s
}

// fit clips or pads s to exactly w×h cells.
func fit(s string, w, h int) string {
	lines := strings.Split(s, "\n")
	out := make([]string, h)
	for i := range out {
		l := ""
		if i < len(lines) {
			l = lines[i]
		}
		out[i] = pad(l, w)
	}
	return strings.Join(out, "\n")
}

// wrap word-wraps plain text to n cells.
func wrap(s string, n int) []string {
	if n <= 0 {
		return []string{s}
	}
	var out []string
	for _, para := range strings.Split(s, "\n") {
		line := ""
		for _, word := range strings.Fields(para) {
			for width(word) > n {
				if line != "" {
					out = append(out, line)
					line = ""
				}
				out = append(out, ansi.Truncate(word, n, ""))
				word = ansi.TruncateLeft(word, n, "")
			}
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

// box draws a rounded border with the title set into the top edge. Body lines
// are clipped to the box.
func box(title string, body []string, w, h int, focused bool) string {
	if w < 4 || h < 2 {
		return fit("", max(w, 0), max(h, 0))
	}
	border, heading := stDim, stDim
	if focused {
		border, heading = stOK, stFocus
	}
	t := ansi.Truncate(title, w-4, "…")
	top := border.Render("╭─") + heading.Render(t) + border.Render(strings.Repeat("─", w-3-width(t))+"╮")
	lines := make([]string, 0, h)
	lines = append(lines, top)
	side := border.Render("│")
	for i := 0; i < h-2; i++ {
		l := ""
		if i < len(body) {
			l = body[i]
		}
		lines = append(lines, side+pad(l, w-2)+side)
	}
	lines = append(lines, border.Render("╰"+strings.Repeat("─", w-2)+"╯"))
	return strings.Join(lines, "\n")
}

// overlay centers top over base.
func overlay(base, top string, w, h int) string {
	x := max(0, (w-lipgloss.Width(top))/2)
	y := max(0, (h-lipgloss.Height(top))/3)
	return lipgloss.NewCompositor(lipgloss.NewLayer(base), lipgloss.NewLayer(top).X(x).Y(y).Z(1)).Render()
}

// window returns up to n lines that keep index cursor visible.
func window(lines []string, cursor, n int) []string {
	if n <= 0 {
		return nil
	}
	if len(lines) <= n {
		return lines
	}
	start := min(max(0, cursor-n/2), len(lines)-n)
	return lines[start : start+n]
}

const labelW = 11

// kv renders a label and a value wrapped to w cells.
func kv(label, value string, w int) []string {
	vs := wrap(value, w-labelW)
	out := []string{stDim.Render(pad(label, labelW)) + vs[0]}
	for _, v := range vs[1:] {
		out = append(out, strings.Repeat(" ", labelW)+v)
	}
	return out
}

// kvStyled is kv with a pre-styled single-line value.
func kvStyled(label, value string) string { return stDim.Render(pad(label, labelW)) + value }

// hints renders "key desc · key desc" pairs.
func hints(pairs ...string) string {
	var parts []string
	for i := 0; i+1 < len(pairs); i += 2 {
		parts = append(parts, stKey.Render(pairs[i])+" "+pairs[i+1])
	}
	return strings.Join(parts, stDim.Render(" · "))
}
