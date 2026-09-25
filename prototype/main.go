// PROTOTYPE — throwaway, never merge to main.
//
// Question: what should a lazygit/lazydocker-style Tailscale console look like?
// Plan: three structurally different variants of one screen in a single Bubble
// Tea program, switchable with < / > or --variant=A|B|C. Every action shows the
// exact command and privilege it would use, then is only *simulated*.
package main

import (
	"flag"
	"fmt"
	"os"
	"strings"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"
)

type variant interface {
	key() string
	title() string
	capturing() bool // true while a text input owns the keyboard
	help() []string
	update(m *model, k string)
	view(m *model, w, h int) string
}

type event struct {
	At         time.Time
	Kind, Text string
}

type popup struct {
	title   string
	actions []Action
	cursor  int
	plan    *Action
	text    []string
}

type model struct {
	snap     Snapshot
	checks   []Check
	live     bool
	w, h     int
	variants []variant
	cur      int
	events   []event
	pop      *popup
}

func newModel(live bool) *model {
	m := &model{live: live, variants: []variant{&panesVariant{}, &tableVariant{res: "peers"}, &doctorVariant{}}}
	m.refresh()
	return m
}

func (m *model) refresh() {
	s := fixture()
	if m.live {
		ls, err := loadLive()
		if err != nil {
			m.log("error", "live load failed, using fixture: "+err.Error())
		} else {
			s = ls
		}
	}
	m.snap, m.checks = s, buildChecks(s)
	_, warn, fail := tally(m.checks)
	m.log("info", fmt.Sprintf("loaded %s snapshot · %d peers · %d serve routes · %d problems · %d warnings",
		s.Source, len(s.Peers), len(s.Serve), fail, warn))
}

func (m *model) log(kind, text string) {
	m.events = append(m.events, event{At: time.Now(), Kind: kind, Text: text})
}

func (m *model) openActions(title string, acts []Action) {
	if len(acts) > 0 {
		m.pop = &popup{title: "Actions · " + title, actions: acts}
	}
}

func (m *model) openPlan(a Action) { m.pop = &popup{plan: &a} }

// shortcut opens the plan for the action bound to k, if any.
func (m *model) shortcut(acts []Action, k string) bool {
	for _, a := range acts {
		if a.Key == k {
			m.openPlan(a)
			return true
		}
	}
	return false
}

func (m *model) Init() tea.Cmd { return nil }

func (m *model) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		m.w, m.h = msg.Width, msg.Height
	case tea.KeyPressMsg:
		k := msg.String()
		if k == "ctrl+c" {
			return m, tea.Quit
		}
		if m.pop != nil {
			m.updatePopup(k)
			return m, nil
		}
		v := m.variants[m.cur]
		if !v.capturing() {
			switch k {
			case "q":
				return m, tea.Quit
			case "<", ">":
				d := 1
				if k == "<" {
					d = len(m.variants) - 1
				}
				m.cur = (m.cur + d) % len(m.variants)
				nv := m.variants[m.cur]
				m.log("variant", "switched to "+nv.key()+" · "+nv.title())
				return m, nil
			case "r":
				m.refresh()
				return m, nil
			case "?":
				m.pop = &popup{title: "Keys · " + v.title(), text: append(v.help(), "",
					hints("<", "prev variant", ">", "next variant", "r", "refresh", "q", "quit"))}
				return m, nil
			}
		}
		v.update(m, k)
	}
	return m, nil
}

func (m *model) updatePopup(k string) {
	p := m.pop
	switch {
	case p.text != nil:
		if k == "esc" || k == "q" || k == "?" || k == "enter" {
			m.pop = nil
		}
	case p.plan != nil:
		switch k {
		case "y", "enter":
			m.log("sim", p.plan.Command+"  ["+p.plan.Via+"]")
			if p.plan.Outcome != "" {
				m.log("result", p.plan.Outcome)
			}
			m.pop = nil
		case "n", "esc", "backspace", "h", "left":
			if len(p.actions) == 0 {
				m.pop = nil
			} else {
				p.plan = nil
			}
		}
	default:
		switch k {
		case "j", "down":
			p.cursor = min(p.cursor+1, len(p.actions)-1)
		case "k", "up":
			p.cursor = max(p.cursor-1, 0)
		case "enter", "l", "right", "space":
			a := p.actions[p.cursor]
			p.plan = &a
		case "esc", "q", "h", "left":
			m.pop = nil
		default:
			for _, a := range p.actions {
				if a.Key == k {
					a := a
					p.plan = &a
				}
			}
		}
	}
}

func (m *model) renderPopup() string {
	p := m.pop
	w := min(m.w-4, 72)
	in := w - 4
	var lines []string
	title := p.title
	switch {
	case p.text != nil:
		lines = append(lines, p.text...)
		lines = append(lines, "", hints("esc", "close"))
	case p.plan != nil:
		a := p.plan
		title = "Plan · " + a.Label
		lines = append(lines, kv("Command", stBold.Render(a.Command), in)...)
		lines = append(lines, kv("Runs as", a.Via, in)...)
		lines = append(lines, kv("Effect", a.Effect, in)...)
		if a.Danger != "" {
			for _, l := range kv("Risk", a.Danger, in) {
				lines = append(lines, stWarn.Render(ansi.Strip(l)))
			}
		}
		if a.privileged() {
			lines = append(lines, "")
			for _, l := range wrap(username+" is not a Tailscale operator; this runs through an allowlisted, root-owned helper that accepts only named ops.", in) {
				lines = append(lines, stDim.Render(l))
			}
		}
		lines = append(lines, "", stProto.Render(" PROTOTYPE · nothing is executed "), "",
			hints("y", "simulate", "esc", "back"))
	default:
		for i, a := range p.actions {
			via := asUser
			if a.privileged() {
				via = "root helper"
			}
			key := " "
			if a.Key != "" {
				key = a.Key
			}
			plain := fmt.Sprintf("%s  %s", key, pad(a.Label, in-17)) + rpad(via, 13)
			styled := stKey.Render(key) + "  " + pad(a.Label, in-17) + stDim.Render(rpad(via, 13))
			lines = append(lines, selectable(plain, in, i == p.cursor, styled))
		}
		lines = append(lines, "", hints("enter", "plan", "key", "jump", "esc", "close"))
	}
	body := make([]string, len(lines))
	for i, l := range lines {
		body[i] = " " + l
	}
	return box(" "+title+" ", body, w, len(body)+2, true, false)
}

func (m *model) switcher() string {
	v := m.variants[m.cur]
	src := "fixture data"
	if m.snap.Source == "live" {
		src = "live · read-only"
	}
	t := fmt.Sprintf(" PROTOTYPE  ‹ %s · %s ›   < > switch · --variant=%s · %s · ? keys · q quit ",
		v.key(), v.title(), v.key(), src)
	t = ansi.Truncate(t, m.w, "…")
	left := (m.w - width(t)) / 2
	return strings.Repeat(" ", left) + stProto.Render(t) + strings.Repeat(" ", m.w-left-width(t))
}

func (m *model) View() tea.View {
	var content string
	if m.w < 60 || m.h < 18 {
		content = fmt.Sprintf("Terminal too small (%dx%d); need at least 60x18.", m.w, m.h)
	} else {
		bh := m.h - 1
		body := fit(m.variants[m.cur].view(m, m.w, bh), m.w, bh)
		if m.pop != nil {
			body = overlay(body, m.renderPopup(), m.w, bh)
		}
		content = body + "\n" + m.switcher()
	}
	v := tea.NewView(content)
	v.AltScreen = true
	v.WindowTitle = "lazytailscale (prototype)"
	return v
}

func keyMsg(k string) tea.KeyPressMsg {
	named := map[string]rune{"enter": tea.KeyEnter, "tab": tea.KeyTab, "esc": tea.KeyEscape,
		"up": tea.KeyUp, "down": tea.KeyDown, "left": tea.KeyLeft, "right": tea.KeyRight, "backspace": tea.KeyBackspace}
	if r, ok := named[k]; ok {
		return tea.KeyPressMsg{Code: r}
	}
	r := []rune(k)[0]
	return tea.KeyPressMsg{Code: r, Text: k}
}

func main() {
	vf := flag.String("variant", "A", "variant to start on: A, B or C")
	live := flag.Bool("live", false, "read this machine's real tailscale status (read-only) instead of fixture data")
	render := flag.String("render", "", "print one frame at WxH (e.g. 120x36) and exit")
	keys := flag.String("keys", "", "with --render: space-separated keys to press first")
	plain := flag.Bool("plain", false, "with --render: strip colors")
	flag.Parse()

	m := newModel(*live)
	for i, v := range m.variants {
		if strings.EqualFold(v.key(), *vf) {
			m.cur = i
		}
	}
	if *render != "" {
		var w, h int
		fmt.Sscanf(*render, "%dx%d", &w, &h)
		m.Update(tea.WindowSizeMsg{Width: w, Height: h})
		for _, k := range strings.Fields(*keys) {
			m.Update(keyMsg(k))
		}
		out := m.View().Content
		if *plain {
			out = ansi.Strip(out)
		}
		fmt.Println(out)
		return
	}
	if _, err := tea.NewProgram(m).Run(); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}
