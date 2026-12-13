package ui

import (
	"os"
	"path/filepath"
	"sort"
	"strings"

	"charm.land/bubbles/v2/textinput"

	"github.com/Imads608/lazytailscale/internal/actions"
)

type fileEntry struct {
	name     string
	path     string
	isDir    bool
	saveHere bool
	size     int64
}

type filePicker struct {
	dir        string
	home       string
	dirOnly    bool
	entries    []fileEntry
	cursor     int
	showHidden bool
	filter     string
	filtering  bool
	filterIn   textinput.Model
	err        string
}

func newFilePicker(startDir string, showHidden bool) *filePicker {
	return newPicker(startDir, showHidden, false)
}

func newDirPicker(startDir string, showHidden bool) *filePicker {
	return newPicker(startDir, showHidden, true)
}

func newPicker(startDir string, showHidden, dirOnly bool) *filePicker {
	home, _ := os.UserHomeDir()
	placeholder := "filter files"
	if dirOnly {
		placeholder = "filter folders"
	}
	fp := &filePicker{
		home:       home,
		dirOnly:    dirOnly,
		showHidden: showHidden,
		filterIn:   newInput("/", placeholder),
	}
	candidates := []string{startDir}
	if dirOnly && home != "" {
		candidates = append(candidates, filepath.Join(home, "Downloads"))
	}
	if cwd, err := os.Getwd(); err == nil {
		candidates = append(candidates, cwd)
	}
	if home != "" {
		candidates = append(candidates, home)
	}
	candidates = append(candidates, string(filepath.Separator))
	for _, c := range candidates {
		if c == "" {
			continue
		}
		if err := fp.load(c, ""); err == nil {
			return fp
		}
	}
	fp.dir = string(filepath.Separator)
	return fp
}

func (fp *filePicker) load(dir, selectName string) error {
	abs, err := filepath.Abs(dir)
	if err != nil {
		fp.err = err.Error()
		return err
	}
	raw, err := os.ReadDir(abs)
	if err != nil {
		fp.err = err.Error()
		return err
	}
	entries := make([]fileEntry, 0, len(raw))
	for _, de := range raw {
		name := de.Name()
		if !fp.showHidden && strings.HasPrefix(name, ".") {
			continue
		}
		full := filepath.Join(abs, name)
		typ := de.Type()
		if typ&(os.ModeSocket|os.ModeNamedPipe|os.ModeDevice|os.ModeCharDevice) != 0 {
			continue
		}
		var isDir bool
		var size int64
		if typ&os.ModeSymlink != 0 {
			info, err := os.Stat(full)
			if err != nil {
				if fp.dirOnly {
					continue
				}
			} else {
				if !info.IsDir() && !info.Mode().IsRegular() {
					continue
				}
				isDir = info.IsDir()
				if !isDir {
					size = info.Size()
				}
			}
		} else {
			isDir = de.IsDir()
			if !isDir {
				if info, err := de.Info(); err == nil {
					size = info.Size()
				}
			}
		}
		if fp.dirOnly && !isDir {
			continue
		}
		entries = append(entries, fileEntry{name: name, path: full, isDir: isDir, size: size})
	}
	sort.Slice(entries, func(i, j int) bool {
		if entries[i].isDir != entries[j].isDir {
			return entries[i].isDir
		}
		li, lj := strings.ToLower(entries[i].name), strings.ToLower(entries[j].name)
		if li != lj {
			return li < lj
		}
		return entries[i].name < entries[j].name
	})
	if fp.dirOnly {
		entries = append([]fileEntry{{name: ".", path: abs, isDir: true, saveHere: true}}, entries...)
	}

	fp.dir = abs
	fp.entries = entries
	fp.filter = ""
	fp.filtering = false
	fp.filterIn.SetValue("")
	fp.filterIn.Blur()
	fp.err = ""
	fp.cursor = 0
	if selectName != "" {
		for i, e := range entries {
			if e.name == selectName {
				fp.cursor = i
				break
			}
		}
	}
	return nil
}

func (fp *filePicker) visible() []fileEntry {
	if fp.filter == "" {
		return fp.entries
	}
	q := strings.ToLower(fp.filter)
	out := make([]fileEntry, 0, len(fp.entries))
	for _, e := range fp.entries {
		if e.saveHere {
			continue
		}
		if strings.Contains(strings.ToLower(e.name), q) {
			out = append(out, e)
		}
	}
	return out
}

func (fp *filePicker) selected() (fileEntry, bool) {
	vis := fp.visible()
	if len(vis) == 0 {
		return fileEntry{}, false
	}
	fp.cursor = max(0, min(fp.cursor, len(vis)-1))
	return vis[fp.cursor], true
}

func (fp *filePicker) move(d int) {
	vis := fp.visible()
	if len(vis) == 0 {
		fp.cursor = 0
		return
	}
	fp.cursor = max(0, min(fp.cursor+d, len(vis)-1))
	fp.err = ""
}

func (fp *filePicker) parent() {
	parent := filepath.Dir(fp.dir)
	if parent == fp.dir {
		return
	}
	_ = fp.load(parent, filepath.Base(fp.dir))
}

func (fp *filePicker) toggleHidden() {
	var keep string
	if e, ok := fp.selected(); ok {
		keep = e.name
	}
	fp.showHidden = !fp.showHidden
	_ = fp.load(fp.dir, keep)
}

func (fp *filePicker) goHome() {
	if fp.home != "" {
		_ = fp.load(fp.home, "")
	}
}

func shortPath(p, home string) string {
	if home == "" {
		return p
	}
	if p == home {
		return "~"
	}
	prefix := home + string(filepath.Separator)
	if strings.HasPrefix(p, prefix) {
		return "~" + string(filepath.Separator) + strings.TrimPrefix(p, prefix)
	}
	return p
}

// resolvePath resolves raw against baseDir (if relative), handling ~ and
// drag-and-drop quoting/file:// URIs.
func resolvePath(raw, baseDir, home string) (resolved string, isDir bool) {
	trimmed := strings.TrimSpace(raw)
	if trimmed == "" {
		return "", false
	}
	candidates := []string{trimmed}
	if norm := actions.NormalizePath(trimmed); norm != "" && norm != trimmed {
		candidates = append(candidates, norm)
	}
	var fallback string
	for _, c := range candidates {
		p := c
		if p == "~" && home != "" {
			p = home
		} else if strings.HasPrefix(p, "~/") && home != "" {
			p = filepath.Join(home, p[2:])
		} else if !filepath.IsAbs(p) && baseDir != "" {
			p = filepath.Join(baseDir, p)
		}
		fallback = p
		if info, err := os.Stat(p); err == nil {
			return p, info.IsDir()
		}
	}
	return fallback, false
}

// completePath performs shell-style filesystem completion for Tab in path input.
func completePath(raw, baseDir, home string, dirOnly bool) (completed, displayDir string, matches []string, notice string) {
	if raw == "~" {
		return "~/", "~/", nil, ""
	}
	var searchDir, prefix string
	switch {
	case strings.HasPrefix(raw, "~/") && home != "":
		rest := raw[2:]
		if idx := strings.LastIndexByte(rest, '/'); idx >= 0 {
			sub := rest[:idx+1]
			prefix = rest[idx+1:]
			searchDir = filepath.Join(home, sub)
			displayDir = "~/" + sub
		} else {
			prefix = rest
			searchDir = home
			displayDir = "~/"
		}
	case strings.HasPrefix(raw, "/"):
		idx := strings.LastIndexByte(raw, '/')
		dirPart := raw[:idx+1]
		prefix = raw[idx+1:]
		searchDir = dirPart
		displayDir = dirPart
	default:
		if baseDir == "" {
			baseDir, _ = os.Getwd()
		}
		if idx := strings.LastIndexByte(raw, '/'); idx >= 0 {
			relDir := raw[:idx+1]
			prefix = raw[idx+1:]
			searchDir = filepath.Join(baseDir, relDir)
			displayDir = relDir
		} else {
			prefix = raw
			searchDir = baseDir
			displayDir = ""
		}
	}

	rawEntries, err := os.ReadDir(searchDir)
	if err != nil {
		return raw, displayDir, nil, "no matches"
	}
	showDots := strings.HasPrefix(prefix, ".")
	var exact, folded []string
	lowerPrefix := strings.ToLower(prefix)
	for _, de := range rawEntries {
		name := de.Name()
		if !showDots && strings.HasPrefix(name, ".") {
			continue
		}
		typ := de.Type()
		if typ&(os.ModeSocket|os.ModeNamedPipe|os.ModeDevice|os.ModeCharDevice) != 0 {
			continue
		}
		isDir := de.IsDir()
		if typ&os.ModeSymlink != 0 {
			if info, err := os.Stat(filepath.Join(searchDir, name)); err == nil {
				if !info.IsDir() && !info.Mode().IsRegular() {
					continue
				}
				isDir = info.IsDir()
			} else if dirOnly {
				continue
			}
		}
		if dirOnly && !isDir {
			continue
		}
		item := name
		if isDir {
			item += "/"
		}
		if strings.HasPrefix(name, prefix) {
			exact = append(exact, item)
		} else if strings.HasPrefix(strings.ToLower(name), lowerPrefix) {
			folded = append(folded, item)
		}
	}
	matches = exact
	if len(matches) == 0 {
		matches = folded
	}
	if len(matches) == 0 {
		return raw, displayDir, nil, "no matches"
	}
	sort.Slice(matches, func(i, j int) bool {
		li, lj := strings.ToLower(matches[i]), strings.ToLower(matches[j])
		if li != lj {
			return li < lj
		}
		return matches[i] < matches[j]
	})
	if len(matches) == 1 {
		return displayDir + matches[0], displayDir, nil, ""
	}
	lcp := longestCommonPrefix(matches)
	if candidate := displayDir + lcp; len(candidate) >= len(raw) && candidate != raw {
		return candidate, displayDir, matches, ""
	}
	return raw, displayDir, matches, ""
}

func longestCommonPrefix(items []string) string {
	if len(items) == 0 {
		return ""
	}
	pref := []rune(items[0])
	for _, s := range items[1:] {
		rs := []rune(s)
		n := min(len(pref), len(rs))
		i := 0
		for i < n && pref[i] == rs[i] {
			i++
		}
		pref = pref[:i]
		if len(pref) == 0 {
			break
		}
	}
	return string(pref)
}
