package ui

import (
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/charmbracelet/lipgloss"

	"github.com/Moxicution/cryptelligence/internal/vault"
)

// entry is one row in the file browser.
type entry struct {
	name      string
	isDir     bool
	isParent  bool
	encrypted bool
	size      int64
	modTime   time.Time
}

// browser lists directories plus markdown and encrypted files.
type browser struct {
	dir     string
	entries []entry
	cursor  int
	offset  int
	showAll bool
	err     error
}

var markdownExts = map[string]bool{
	".md": true, ".markdown": true, ".mdown": true, ".mkd": true, ".txt": true,
}

func newBrowser(dir string) browser {
	b := browser{dir: dir}
	b.load()
	return b
}

// load re-reads the current directory.
func (b *browser) load() {
	b.entries = b.entries[:0]
	b.err = nil

	if parent := filepath.Dir(b.dir); parent != b.dir {
		b.entries = append(b.entries, entry{name: "..", isDir: true, isParent: true})
	}

	items, err := os.ReadDir(b.dir)
	if err != nil {
		b.err = err
		b.clamp()
		return
	}
	var dirs, files []entry
	for _, it := range items {
		name := it.Name()
		if !b.showAll && strings.HasPrefix(name, ".") {
			continue
		}
		info, err := it.Info()
		if err != nil {
			continue
		}
		if info.IsDir() {
			dirs = append(dirs, entry{name: name, isDir: true, modTime: info.ModTime()})
			continue
		}
		if !info.Mode().IsRegular() {
			continue
		}
		ext := strings.ToLower(filepath.Ext(name))
		isEnc := ext == vault.Extension
		if !b.showAll && !isEnc && !markdownExts[ext] {
			continue
		}
		if !isEnc {
			// A renamed encrypted file is still recognised by its header.
			isEnc = hasMagic(filepath.Join(b.dir, name))
		}
		files = append(files, entry{name: name, encrypted: isEnc, size: info.Size(), modTime: info.ModTime()})
	}
	byName := func(s []entry) {
		sort.Slice(s, func(i, j int) bool { return strings.ToLower(s[i].name) < strings.ToLower(s[j].name) })
	}
	byName(dirs)
	byName(files)
	b.entries = append(b.entries, dirs...)
	b.entries = append(b.entries, files...)
	b.clamp()
}

func hasMagic(path string) bool {
	f, err := os.Open(path)
	if err != nil {
		return false
	}
	defer f.Close()
	buf := make([]byte, len(vault.Magic))
	if _, err := io.ReadFull(f, buf); err != nil {
		return false
	}
	return vault.IsEncrypted(buf)
}

func (b *browser) clamp() {
	if b.cursor >= len(b.entries) {
		b.cursor = len(b.entries) - 1
	}
	if b.cursor < 0 {
		b.cursor = 0
	}
}

func (b *browser) selected() (entry, bool) {
	if len(b.entries) == 0 {
		return entry{}, false
	}
	return b.entries[b.cursor], true
}

// selectName moves the cursor to the entry with the given name, if present.
func (b *browser) selectName(name string) {
	for i, e := range b.entries {
		if e.name == name {
			b.cursor = i
			return
		}
	}
}

// enterDir changes into a directory and keeps the cursor on the directory we
// came from when moving up.
func (b *browser) enterDir(e entry) {
	from := filepath.Base(b.dir)
	if e.isParent {
		b.dir = filepath.Dir(b.dir)
	} else {
		b.dir = filepath.Join(b.dir, e.name)
	}
	b.cursor, b.offset = 0, 0
	b.load()
	if e.isParent {
		b.selectName(from)
	}
}

func (b *browser) up()            { b.move(-1) }
func (b *browser) down()          { b.move(1) }
func (b *browser) move(delta int) { b.cursor += delta; b.clamp() }

func (b *browser) view(width, height int) string {
	if b.err != nil {
		return statusError.Render("  Cannot read directory: " + b.err.Error())
	}
	if len(b.entries) == 0 {
		return dimStyle.Render("\n  No markdown or encrypted files here. Press n to create one, a to show all files.")
	}

	// Keep the cursor inside the visible window.
	if b.cursor < b.offset {
		b.offset = b.cursor
	}
	if b.cursor >= b.offset+height {
		b.offset = b.cursor - height + 1
	}

	var rows []string
	for i := b.offset; i < len(b.entries) && i < b.offset+height; i++ {
		rows = append(rows, b.row(b.entries[i], i == b.cursor, width))
	}
	return strings.Join(rows, "\n")
}

func (b *browser) row(e entry, selected bool, width int) string {
	marker, style := "  ", fileStyle
	if selected {
		marker, style = cursorStyle.Render("› "), cursorStyle
	}

	label, suffix, meta := e.name, "", ""
	switch {
	case e.isParent:
		label, style = "../", dirStyle
	case e.isDir:
		label, style = e.name+"/", dirStyle
	default:
		if e.encrypted {
			suffix = " " + lockTag.String()
		}
		meta = dimStyle.Render(humanSize(e.size) + "  " + e.modTime.Format("2006-01-02 15:04"))
	}
	if selected && (e.isDir || e.isParent) {
		style = style.Underline(true)
	}

	avail := width - lipgloss.Width(marker) - lipgloss.Width(suffix) - lipgloss.Width(meta) - 2
	label = truncate(label, avail)
	left := marker + style.Render(label) + suffix
	gap := width - lipgloss.Width(left) - lipgloss.Width(meta) - 1
	if gap < 1 {
		gap = 1
	}
	return left + strings.Repeat(" ", gap) + meta
}

func humanSize(n int64) string {
	switch {
	case n < 1024:
		return fmt.Sprintf("%d B", n)
	case n < 1024*1024:
		return fmt.Sprintf("%.1f KB", float64(n)/1024)
	default:
		return fmt.Sprintf("%.1f MB", float64(n)/(1024*1024))
	}
}

// truncate shortens s to at most w terminal cells, adding an ellipsis.
func truncate(s string, w int) string {
	if w <= 1 {
		return "…"
	}
	if lipgloss.Width(s) <= w {
		return s
	}
	var out []rune
	used := 0
	for _, r := range s {
		rw := lipgloss.Width(string(r))
		if used+rw > w-1 {
			break
		}
		out = append(out, r)
		used += rw
	}
	return string(out) + "…"
}
