// Package ui implements the Cryptelligence terminal interface with Bubble Tea.
package ui

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/charmbracelet/bubbles/key"
	"github.com/charmbracelet/bubbles/spinner"
	"github.com/charmbracelet/bubbles/textarea"
	"github.com/charmbracelet/bubbles/textinput"
	"github.com/charmbracelet/bubbles/viewport"
	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/glamour"
	"github.com/charmbracelet/lipgloss"

	"github.com/Moxicution/cryptelligence/internal/vault"
)

// maxFileSize guards the editor against accidentally opening huge files.
const maxFileSize = 10 << 20 // 10 MiB

// statusDuration is how long a status message stays visible.
var statusDuration = 6 * time.Second

// Options configure a new Model.
type Options struct {
	Dir     string // directory shown in the file browser
	File    string // existing file to open at start-up (optional)
	NewFile string // file to create at start-up (optional)
	Style   string // glamour style: dark, light, dracula, tokyo-night, pink, ascii, notty
}

type screen int

const (
	screenBrowser screen = iota
	screenViewer
	screenEditor
)

// document is the markdown file currently open.
type document struct {
	path      string
	text      string // current contents, LF line endings
	savedText string // contents as last saved or loaded
	encrypted bool
	password  []byte // kept in memory while an encrypted document is open
	onDisk    bool   // false until a new document is saved for the first time
	crlf      bool   // file used CRLF line endings; restored on save
}

func (d *document) dirty() bool  { return d.text != d.savedText }
func (d *document) name() string { return filepath.Base(d.path) }

// passwordPurpose says why a new password is being entered.
type passwordPurpose int

const (
	purposeEncrypt   passwordPurpose = iota // encrypt a plain document into a new .enc file
	purposeRekey                            // change the password of an encrypted document
	purposeFirstSave                        // first save of a new encrypted document
)

// writeKind says which kind of file write a background job performed.
type writeKind int

const (
	writeSave        writeKind = iota // save the document in place
	writeEncryptCopy                  // encrypted copy of a plain document
	writeRekey                        // same file, new password
	writeDecryptCopy                  // unencrypted copy of an encrypted document
)

// pending holds context for a multi-step interaction (prompt chains).
type pending struct {
	path     string // file being opened, or target of a write
	data     []byte // encrypted bytes waiting for a password
	password []byte // first entry of a new password
	purpose  passwordPurpose
	quit     bool // discard confirmation leads to quitting rather than the browser
}

func (p *pending) clear() {
	vault.Wipe(p.password)
	*p = pending{}
}

// Messages produced by background jobs.
type (
	fileReadMsg struct {
		path string
		data []byte
		err  error
	}
	decryptedMsg struct {
		path     string
		text     string
		password []byte
		err      error
	}
	writtenMsg struct {
		kind     writeKind
		path     string
		text     string
		password []byte
		err      error
	}
	statusTimeoutMsg struct{ id int }
)

// Model is the root Bubble Tea model.
type Model struct {
	opts          Options
	width, height int
	ready         bool

	screen  screen
	browser browser
	viewer  viewport.Model
	editor  textarea.Model
	spinner spinner.Model
	prompt  *prompt
	doc     *document
	pending pending

	// Editing bookkeeping: textarea normalises tabs, so we only treat the
	// document as changed when the editor content differs from how it
	// looked right after loading it into the editor.
	textBeforeEdit string
	editorStart    string

	busy        string // non-empty while a background job runs
	status      string
	statusStyle lipgloss.Style
	statusID    int

	renderer      *glamour.TermRenderer
	rendererWidth int
}

// New creates the root model.
func New(opts Options) *Model {
	vp := viewport.New(0, 0)
	// Free up "d" and "u" for our own commands; ctrl+d / ctrl+u still work.
	vp.KeyMap.HalfPageDown = key.NewBinding(key.WithKeys("ctrl+d"))
	vp.KeyMap.HalfPageUp = key.NewBinding(key.WithKeys("ctrl+u"))

	ta := textarea.New()
	ta.ShowLineNumbers = true
	ta.CharLimit = 0
	ta.MaxHeight = 0 // the default (99) would cap documents at 99 lines
	ta.MaxWidth = 0
	ta.Placeholder = "Start writing markdown…"
	ta.Prompt = " "

	sp := spinner.New(spinner.WithSpinner(spinner.MiniDot), spinner.WithStyle(statusBusy))

	m := &Model{
		opts:    opts,
		browser: newBrowser(opts.Dir),
		viewer:  vp,
		editor:  ta,
		spinner: sp,
	}
	if opts.File != "" {
		m.browser.selectName(filepath.Base(opts.File))
	}
	return m
}

// Init implements tea.Model.
func (m *Model) Init() tea.Cmd {
	cmds := []tea.Cmd{tea.SetWindowTitle("Cryptelligence")}
	switch {
	case m.opts.File != "":
		cmds = append(cmds, m.startBusy("Opening…"), readFileCmd(m.opts.File))
	case m.opts.NewFile != "":
		cmds = append(cmds, m.newDocument(m.opts.NewFile))
	}
	return tea.Batch(cmds...)
}

// Update implements tea.Model.
func (m *Model) Update(msg tea.Msg) (tea.Model, tea.Cmd) {
	switch msg := msg.(type) {
	case tea.WindowSizeMsg:
		m.width, m.height, m.ready = msg.Width, msg.Height, true
		m.layout()
		return m, nil

	case spinner.TickMsg:
		if m.busy == "" {
			return m, nil
		}
		var cmd tea.Cmd
		m.spinner, cmd = m.spinner.Update(msg)
		return m, cmd

	case statusTimeoutMsg:
		if msg.id == m.statusID {
			m.status = ""
		}
		return m, nil

	case fileReadMsg:
		return m, m.onFileRead(msg)
	case decryptedMsg:
		return m, m.onDecrypted(msg)
	case writtenMsg:
		return m, m.onWritten(msg)

	case tea.KeyMsg:
		if msg.String() == "ctrl+c" {
			return m, m.requestQuit()
		}
		if m.busy != "" {
			return m, nil // ignore input while encrypting/decrypting
		}
		if m.prompt != nil {
			return m, m.updatePrompt(msg)
		}
		switch m.screen {
		case screenBrowser:
			return m, m.updateBrowser(msg)
		case screenViewer:
			return m, m.updateViewer(msg)
		case screenEditor:
			return m, m.updateEditor(msg)
		}
	}

	// Anything else (cursor blink and friends) goes to the focused widget.
	if m.prompt != nil {
		return m, m.prompt.update(msg)
	}
	if m.screen == screenEditor {
		var cmd tea.Cmd
		m.editor, cmd = m.editor.Update(msg)
		return m, cmd
	}
	return m, nil
}

// ---------------------------------------------------------------------------
// Screens

func (m *Model) updateBrowser(msg tea.KeyMsg) tea.Cmd {
	b := &m.browser
	switch msg.String() {
	case "up", "k":
		b.up()
	case "down", "j":
		b.down()
	case "pgup":
		b.move(-m.bodyHeight())
	case "pgdown":
		b.move(m.bodyHeight())
	case "home", "g":
		b.cursor = 0
	case "end", "G":
		b.cursor = len(b.entries) - 1
		b.clamp()
	case "left", "h", "backspace":
		if len(b.entries) > 0 && b.entries[0].isParent {
			b.enterDir(b.entries[0])
		}
	case "enter", "right", "l":
		e, ok := b.selected()
		if !ok {
			return nil
		}
		if e.isDir {
			b.enterDir(e)
			return nil
		}
		path := filepath.Join(b.dir, e.name)
		return tea.Batch(m.startBusy("Opening…"), readFileCmd(path))
	case "n":
		m.prompt = newInputPrompt(promptNewFile, "New document",
			"File name, created in "+b.dir,
			"End the name with .enc to create an encrypted document • enter create • esc cancel", false)
		m.prompt.input.Placeholder = "notes.md"
		return inputBlink()
	case "a", ".":
		b.showAll = !b.showAll
		b.load()
	case "r":
		b.load()
		return m.setStatus(statusInfo, "Refreshed")
	case "q":
		return tea.Quit
	}
	return nil
}

func (m *Model) updateViewer(msg tea.KeyMsg) tea.Cmd {
	d := m.doc
	switch msg.String() {
	case "e", "i":
		return m.enterEditor(true)
	case "ctrl+s":
		return m.save()
	case "x":
		if d.encrypted {
			return m.askNewPassword(purposeRekey)
		}
		return m.startEncryptCopy()
	case "d":
		if d.encrypted {
			return m.startDecryptCopy()
		}
		return m.setStatus(statusInfo, "This document is not encrypted")
	case "g", "home":
		m.viewer.GotoTop()
		return nil
	case "G", "end":
		m.viewer.GotoBottom()
		return nil
	case "esc", "q":
		return m.leaveDocument(false)
	}
	var cmd tea.Cmd
	m.viewer, cmd = m.viewer.Update(msg)
	return cmd
}

func (m *Model) updateEditor(msg tea.KeyMsg) tea.Cmd {
	switch msg.String() {
	case "esc":
		m.syncEditor()
		m.editor.Blur()
		m.screen = screenViewer
		m.renderViewer(false)
		return nil
	case "ctrl+s":
		m.syncEditor()
		return m.save()
	}
	var cmd tea.Cmd
	m.editor, cmd = m.editor.Update(msg)
	m.syncEditor()
	return cmd
}

func (m *Model) syncEditor() {
	if m.doc == nil {
		return
	}
	if v := m.editor.Value(); v != m.editorStart {
		m.doc.text = v
	} else {
		m.doc.text = m.textBeforeEdit
	}
}

func (m *Model) enterEditor(toTop bool) tea.Cmd {
	m.textBeforeEdit = m.doc.text
	m.editor.SetValue(m.doc.text)
	cmd := m.editor.Focus()
	if toTop {
		m.editor, _ = m.editor.Update(tea.KeyMsg{Type: tea.KeyCtrlHome})
	}
	m.editorStart = m.editor.Value()
	m.screen = screenEditor
	return cmd
}

// ---------------------------------------------------------------------------
// Prompts

func (m *Model) updatePrompt(msg tea.KeyMsg) tea.Cmd {
	p := m.prompt
	if p.yesNo {
		switch msg.String() {
		case "y", "Y":
			return m.confirmYes()
		case "n", "N", "esc", "q":
			return m.confirmNo()
		}
		return nil
	}
	switch msg.Type {
	case tea.KeyEsc:
		return m.cancelPrompt()
	case tea.KeyEnter:
		return m.submitPrompt()
	}
	p.err = "" // the user is retyping; hide the previous error
	return p.update(msg)
}

func (m *Model) cancelPrompt() tea.Cmd {
	kind := m.prompt.kind
	m.prompt = nil
	m.pending.clear()
	if kind == promptNewPassword || kind == promptConfirmPassword {
		return m.setStatus(statusInfo, "Cancelled")
	}
	return nil
}

func (m *Model) submitPrompt() tea.Cmd {
	p := m.prompt
	switch p.kind {
	case promptOpenPassword:
		pw := []byte(p.take())
		if len(pw) == 0 {
			p.err = "Enter the password."
			return nil
		}
		p.err = ""
		return tea.Batch(m.startBusy("Decrypting…"), decryptCmd(m.pending.path, m.pending.data, pw))

	case promptNewPassword:
		pw := []byte(p.take())
		if len(pw) == 0 {
			p.err = "The password must not be empty."
			return nil
		}
		vault.Wipe(m.pending.password)
		m.pending.password = pw
		body := "Type the same password again."
		if utf8.RuneCount(pw) < 8 {
			body += "\nNote: passwords shorter than 8 characters are easy to guess."
		}
		m.prompt = newInputPrompt(promptConfirmPassword, "Confirm password", body, "enter confirm • esc cancel", true)
		return inputBlink()

	case promptConfirmPassword:
		again := []byte(p.take())
		match := bytes.Equal(again, m.pending.password)
		vault.Wipe(again)
		if !match {
			vault.Wipe(m.pending.password)
			m.pending.password = nil
			cmd := m.askNewPassword(m.pending.purpose)
			m.prompt.err = "The passwords did not match. Try again."
			return cmd
		}
		pw := m.pending.password
		m.pending.password = nil // ownership moves to the write job
		m.prompt = nil
		d := m.doc
		switch m.pending.purpose {
		case purposeEncrypt:
			return m.startWrite(writeEncryptCopy, m.pending.path, pw)
		case purposeRekey:
			return m.startWrite(writeRekey, d.path, pw)
		default: // purposeFirstSave
			return m.startWrite(writeSave, d.path, pw)
		}

	case promptNewFile:
		name := strings.TrimSpace(p.take())
		switch {
		case name == "":
			p.err = "Enter a file name."
			return nil
		case strings.ContainsAny(name, `/\`):
			p.err = "Use a plain file name; it is created in the folder you are browsing."
			return nil
		}
		path := filepath.Join(m.browser.dir, name)
		if filepath.Ext(name) == "" {
			path += ".md"
		}
		if _, err := os.Stat(path); err == nil {
			p.err = filepath.Base(path) + " already exists."
			return nil
		}
		m.prompt = nil
		return m.newDocument(path)
	}
	return nil
}

func (m *Model) confirmYes() tea.Cmd {
	kind := m.prompt.kind
	m.prompt = nil
	switch kind {
	case promptDiscard:
		quit := m.pending.quit
		m.pending.clear()
		if quit {
			m.closeDoc()
			return tea.Quit
		}
		return m.backToBrowser()

	case promptOverwrite:
		return m.askNewPassword(purposeEncrypt)

	case promptWritePlaintext:
		target := m.pending.path
		m.pending.clear()
		return m.startWrite(writeDecryptCopy, target, nil)

	case promptDeleteOriginal:
		target := m.pending.path
		m.pending.clear()
		if err := os.Remove(target); err != nil {
			return m.setStatus(statusError, "Could not delete original: "+err.Error())
		}
		m.browser.load()
		return m.setStatus(statusSuccess, "Deleted unencrypted original "+filepath.Base(target))
	}
	return nil
}

func (m *Model) confirmNo() tea.Cmd {
	kind := m.prompt.kind
	target := m.pending.path
	m.prompt = nil
	m.pending.clear()
	if kind == promptDeleteOriginal {
		return m.setStatus(statusInfo, "Kept unencrypted original "+filepath.Base(target))
	}
	return nil
}

func (m *Model) askNewPassword(purpose passwordPurpose) tea.Cmd {
	m.pending.purpose = purpose
	var title, body string
	switch purpose {
	case purposeEncrypt:
		title = "Encrypt " + m.doc.name()
		body = "Choose a password for " + filepath.Base(m.pending.path) + "."
	case purposeRekey:
		title = "Change password"
		body = "Choose a new password for " + m.doc.name() + "."
	case purposeFirstSave:
		title = "Set a password"
		body = "Choose a password for the new encrypted document " + m.doc.name() + "."
	}
	body += "\nThere is no way to recover the contents if you forget it."
	m.prompt = newInputPrompt(promptNewPassword, title, body, "enter continue • esc cancel", true)
	return inputBlink()
}

// ---------------------------------------------------------------------------
// Document actions

func (m *Model) save() tea.Cmd {
	d := m.doc
	if d.encrypted && d.password == nil {
		return m.askNewPassword(purposeFirstSave)
	}
	return m.startWrite(writeSave, d.path, bytes.Clone(d.password))
}

func (m *Model) startEncryptCopy() tea.Cmd {
	target := vault.EncryptedName(m.doc.path)
	m.pending = pending{path: target, purpose: purposeEncrypt}
	if _, err := os.Stat(target); err == nil {
		m.prompt = newConfirmPrompt(promptOverwrite, "Overwrite?",
			filepath.Base(target)+" already exists. Replace it with an encrypted copy of this document?")
		return nil
	}
	return m.askNewPassword(purposeEncrypt)
}

func (m *Model) startDecryptCopy() tea.Cmd {
	target := vault.DecryptedName(m.doc.path)
	m.pending = pending{path: target}
	body := fmt.Sprintf("Write the decrypted contents to %s?\n\nThat copy is NOT encrypted: anyone who can open the folder can read it.", filepath.Base(target))
	if _, err := os.Stat(target); err == nil {
		body += "\n\n" + filepath.Base(target) + " already exists and will be overwritten."
	}
	m.prompt = newConfirmPrompt(promptWritePlaintext, "Save decrypted copy", body)
	return nil
}

func (m *Model) newDocument(path string) tea.Cmd {
	m.closeDoc()
	title := strings.TrimSuffix(filepath.Base(path), vault.Extension)
	title = strings.TrimSuffix(title, filepath.Ext(title))
	m.doc = &document{
		path:      path,
		text:      "# " + title + "\n\n",
		encrypted: strings.EqualFold(filepath.Ext(path), vault.Extension),
	}
	return m.enterEditor(false)
}

// leaveDocument returns to the browser, asking first if there are unsaved changes.
func (m *Model) leaveDocument(quit bool) tea.Cmd {
	if m.doc != nil && m.doc.dirty() {
		m.pending = pending{quit: quit}
		what := "has unsaved changes"
		if !m.doc.onDisk {
			what = "has not been saved yet"
		}
		action := "Go back"
		if quit {
			action = "Quit"
		}
		m.prompt = newConfirmPrompt(promptDiscard, "Unsaved changes",
			fmt.Sprintf("%s %s. %s and discard them?", m.doc.name(), what, action))
		return nil
	}
	if quit {
		m.closeDoc()
		return tea.Quit
	}
	return m.backToBrowser()
}

func (m *Model) requestQuit() tea.Cmd {
	// A second ctrl+c, or ctrl+c while a job runs, quits immediately.
	if m.busy != "" || (m.prompt != nil && m.prompt.kind == promptDiscard) {
		m.closeDoc()
		return tea.Quit
	}
	m.prompt = nil
	m.pending.clear()
	return m.leaveDocument(true)
}

func (m *Model) backToBrowser() tea.Cmd {
	var name string
	if m.doc != nil && filepath.Dir(m.doc.path) == m.browser.dir {
		name = m.doc.name()
	}
	m.closeDoc()
	m.screen = screenBrowser
	m.browser.load()
	if name != "" {
		m.browser.selectName(name)
	}
	return nil
}

func (m *Model) openDocument(d *document) {
	m.closeDoc()
	m.doc = d
	m.screen = screenViewer
	m.renderViewer(true)
	if filepath.Dir(d.path) == m.browser.dir {
		m.browser.load()
		m.browser.selectName(d.name())
	}
}

// closeDoc forgets the open document and wipes its password from memory.
func (m *Model) closeDoc() {
	if m.doc != nil {
		vault.Wipe(m.doc.password)
	}
	m.doc = nil
	m.editor.Reset()
	m.editor.Blur()
	m.viewer.SetContent("")
	m.textBeforeEdit, m.editorStart = "", ""
}

// ---------------------------------------------------------------------------
// Background jobs and their results

func readFileCmd(path string) tea.Cmd {
	return func() tea.Msg {
		info, err := os.Stat(path)
		if err != nil {
			return fileReadMsg{path: path, err: err}
		}
		if info.Size() > maxFileSize {
			return fileReadMsg{path: path, err: fmt.Errorf("file is larger than %d MiB", maxFileSize>>20)}
		}
		data, err := os.ReadFile(path)
		return fileReadMsg{path: path, data: data, err: err}
	}
}

func decryptCmd(path string, data, password []byte) tea.Cmd {
	return func() tea.Msg {
		plain, err := vault.Decrypt(data, password)
		if err != nil {
			return decryptedMsg{path: path, password: password, err: err}
		}
		defer vault.Wipe(plain)
		if !utf8.Valid(plain) {
			return decryptedMsg{path: path, password: password, err: errors.New("the decrypted contents are not text")}
		}
		return decryptedMsg{path: path, text: string(plain), password: password}
	}
}

// writeCmd saves text to path, encrypting it first when password is set.
// The job owns password and returns it in the result message.
func writeCmd(kind writeKind, path, text string, password []byte, crlf bool) tea.Cmd {
	return func() tea.Msg {
		out := text
		if crlf {
			out = strings.ReplaceAll(text, "\n", "\r\n")
		}
		data := []byte(out)
		perm := os.FileMode(0o644)
		if password != nil {
			enc, err := vault.Encrypt(data, password)
			vault.Wipe(data)
			if err != nil {
				return writtenMsg{kind: kind, path: path, password: password, err: err}
			}
			data, perm = enc, 0o600
		}
		err := vault.WriteFileAtomic(path, data, perm)
		return writtenMsg{kind: kind, path: path, text: text, password: password, err: err}
	}
}

func (m *Model) startWrite(kind writeKind, path string, password []byte) tea.Cmd {
	label := "Saving…"
	if password != nil {
		label = "Encrypting…"
	}
	return tea.Batch(m.startBusy(label), writeCmd(kind, path, m.doc.text, password, m.doc.crlf))
}

func (m *Model) onFileRead(msg fileReadMsg) tea.Cmd {
	m.busy = ""
	if msg.err != nil {
		return m.setStatus(statusError, "Cannot open "+filepath.Base(msg.path)+": "+msg.err.Error())
	}
	if vault.IsEncrypted(msg.data) {
		m.pending = pending{path: msg.path, data: msg.data}
		m.prompt = newInputPrompt(promptOpenPassword, "Unlock "+filepath.Base(msg.path),
			"This document is encrypted. Enter its password.", "enter unlock • esc cancel", true)
		return inputBlink()
	}
	if !utf8.Valid(msg.data) {
		return m.setStatus(statusError, filepath.Base(msg.path)+" is not a text file")
	}
	text, crlf := normalizeNewlines(string(msg.data))
	m.openDocument(&document{path: msg.path, text: text, savedText: text, onDisk: true, crlf: crlf})
	return nil
}

func (m *Model) onDecrypted(msg decryptedMsg) tea.Cmd {
	m.busy = ""
	if msg.err != nil {
		vault.Wipe(msg.password)
		if m.prompt != nil && m.prompt.kind == promptOpenPassword {
			if errors.Is(msg.err, vault.ErrDecrypt) {
				m.prompt.err = "Wrong password, or the file has been modified."
			} else {
				m.prompt.err = msg.err.Error()
			}
		}
		return nil
	}
	m.prompt = nil
	m.pending.clear()
	text, crlf := normalizeNewlines(msg.text)
	m.openDocument(&document{
		path: msg.path, text: text, savedText: text,
		encrypted: true, password: msg.password, onDisk: true, crlf: crlf,
	})
	return m.setStatus(statusSuccess, "Unlocked "+filepath.Base(msg.path))
}

func (m *Model) onWritten(msg writtenMsg) tea.Cmd {
	m.busy = ""
	d := m.doc
	if msg.err != nil {
		vault.Wipe(msg.password)
		return m.setStatus(statusError, "Could not write "+filepath.Base(msg.path)+": "+msg.err.Error())
	}
	if d == nil { // document closed while the job ran
		vault.Wipe(msg.password)
		return nil
	}

	switch msg.kind {
	case writeSave:
		d.savedText, d.onDisk = msg.text, true
		if d.password == nil {
			d.password = msg.password // first save of a new encrypted document
		} else {
			vault.Wipe(msg.password) // the job used a copy
		}
		what := "Saved "
		if d.encrypted {
			what = "Encrypted and saved "
		}
		return m.setStatus(statusSuccess, what+d.name())

	case writeRekey:
		vault.Wipe(d.password)
		d.password, d.savedText = msg.password, msg.text
		return m.setStatus(statusSuccess, "Password changed for "+d.name())

	case writeEncryptCopy:
		original, originalOnDisk := d.path, d.onDisk
		d.path, d.encrypted, d.password = msg.path, true, msg.password
		d.savedText, d.onDisk = msg.text, true
		status := m.setStatus(statusSuccess, "Encrypted to "+d.name())
		if originalOnDisk && original != d.path {
			m.pending = pending{path: original}
			m.prompt = newConfirmPrompt(promptDeleteOriginal, "Delete the unencrypted original?",
				fmt.Sprintf("The encrypted copy was saved as %s.\n\nDelete the unencrypted original %s? It is removed normally, not securely shredded.",
					d.name(), filepath.Base(original)))
		}
		return status

	case writeDecryptCopy:
		return m.setStatus(statusSuccess, "Decrypted copy written to "+filepath.Base(msg.path))
	}
	return nil
}

// ---------------------------------------------------------------------------
// Rendering

func (m *Model) bodyHeight() int { return max(1, m.height-3) }

func (m *Model) layout() {
	h := m.bodyHeight()
	m.viewer.Width, m.viewer.Height = m.width, h
	m.editor.SetWidth(m.width)
	m.editor.SetHeight(h)
	if m.doc != nil {
		m.renderViewer(false)
	}
}

func (m *Model) renderViewer(resetScroll bool) {
	if m.doc == nil || m.width == 0 {
		return
	}
	var out string
	if strings.TrimSpace(m.doc.text) == "" {
		out = dimStyle.Render("\n  (empty document — press e to start writing)")
	} else {
		var err error
		out, err = m.renderMarkdown(m.doc.text)
		if err != nil {
			out = m.doc.text
		}
	}
	m.viewer.SetContent(out)
	if resetScroll {
		m.viewer.GotoTop()
	}
}

func (m *Model) renderMarkdown(text string) (string, error) {
	wrap := max(20, m.width-4)
	if m.renderer == nil || m.rendererWidth != wrap {
		r, err := glamour.NewTermRenderer(
			glamour.WithStandardStyle(m.opts.Style),
			glamour.WithWordWrap(wrap),
		)
		if err != nil {
			return "", err
		}
		m.renderer, m.rendererWidth = r, wrap
	}
	return m.renderer.Render(text)
}

// View implements tea.Model.
func (m *Model) View() string {
	if !m.ready {
		return ""
	}
	h := m.bodyHeight()
	var body string
	switch m.screen {
	case screenBrowser:
		body = m.browser.view(m.width, h)
	case screenViewer:
		body = m.viewer.View()
	case screenEditor:
		body = m.editor.View()
	}
	if m.prompt != nil {
		body = lipgloss.Place(m.width, h, lipgloss.Center, lipgloss.Center, m.prompt.view(m.width))
	}
	body = lipgloss.NewStyle().Height(h).MaxHeight(h).Render(body)
	return lipgloss.JoinVertical(lipgloss.Left, m.headerView(), body, m.statusView(), m.helpView())
}

func (m *Model) headerView() string {
	sp := headerStyle.Render(" ")
	left := brandStyle.Render("Cryptelligence")
	var right string

	switch {
	case m.screen == screenBrowser || m.doc == nil:
		if m.browser.showAll {
			right = metaStyle.Render("all files")
		}
		avail := m.width - lipgloss.Width(left) - lipgloss.Width(right) - 2
		left += titleStyle.Render(truncateLeft(m.browser.dir, avail))
	default:
		d := m.doc
		mode := "VIEW"
		if m.screen == screenEditor {
			mode = "EDIT"
			right = metaStyle.Render(fmt.Sprintf("Ln %d", m.editor.Line()+1))
		} else {
			right = metaStyle.Render(fmt.Sprintf("%3.0f%%", m.viewer.ScrollPercent()*100))
		}
		badges := badgeMode.Render(mode) + sp
		if d.encrypted {
			badges += badgeEncrypted.Render("ENCRYPTED")
		} else {
			badges += badgePlain.Render("PLAIN")
		}
		if d.dirty() {
			badges += sp + badgeModified.Render("MODIFIED")
		}
		avail := m.width - lipgloss.Width(left) - lipgloss.Width(badges) - lipgloss.Width(right) - 3
		left += titleStyle.Render(truncate(d.name(), max(4, avail))) + badges
	}

	gap := max(0, m.width-lipgloss.Width(left)-lipgloss.Width(right))
	return lipgloss.NewStyle().MaxWidth(m.width).Render(left + headerStyle.Render(strings.Repeat(" ", gap)) + right)
}

func (m *Model) statusView() string {
	switch {
	case m.busy != "":
		return statusBusy.Render(" " + m.spinner.View() + " " + m.busy)
	case m.status != "":
		return m.statusStyle.MaxWidth(m.width).Render(" " + m.status)
	}
	return ""
}

func (m *Model) helpView() string {
	var keys [][2]string
	switch {
	case m.prompt != nil:
		return ""
	case m.screen == screenBrowser:
		all := "all files"
		if m.browser.showAll {
			all = "md only"
		}
		keys = [][2]string{{"↑/↓", "move"}, {"enter", "open"}, {"←", "up"}, {"n", "new"}, {"a", all}, {"r", "refresh"}, {"q", "quit"}}
	case m.screen == screenViewer:
		keys = [][2]string{{"↑/↓", "scroll"}, {"e", "edit"}, {"ctrl+s", "save"}}
		if m.doc.encrypted {
			keys = append(keys, [2]string{"x", "change password"}, [2]string{"d", "decrypted copy"})
		} else {
			keys = append(keys, [2]string{"x", "encrypt"})
		}
		keys = append(keys, [2]string{"esc", "back"}, [2]string{"ctrl+c", "quit"})
	case m.screen == screenEditor:
		keys = [][2]string{{"ctrl+s", "save"}, {"esc", "preview"}, {"ctrl+c", "quit"}}
	}
	var parts []string
	for _, k := range keys {
		parts = append(parts, helpKeyStyle.Render(k[0])+" "+helpDescStyle.Render(k[1]))
	}
	return lipgloss.NewStyle().MaxWidth(m.width).Render(" " + strings.Join(parts, helpSepStyle.String()))
}

// ---------------------------------------------------------------------------
// Helpers

func (m *Model) startBusy(label string) tea.Cmd {
	m.busy = label
	m.status = ""
	return m.spinner.Tick
}

func (m *Model) setStatus(style lipgloss.Style, text string) tea.Cmd {
	m.statusID++
	id := m.statusID
	m.status, m.statusStyle = text, style
	return tea.Tick(statusDuration, func(time.Time) tea.Msg { return statusTimeoutMsg{id: id} })
}

// inputBlink starts the cursor blinking in a freshly opened prompt.
func inputBlink() tea.Cmd { return textinput.Blink }

// normalizeNewlines converts CRLF (and stray CR) line endings to LF, reporting
// whether the original used CRLF so it can be restored on save.
func normalizeNewlines(s string) (string, bool) {
	crlf := strings.Contains(s, "\r\n")
	s = strings.ReplaceAll(s, "\r\n", "\n")
	s = strings.ReplaceAll(s, "\r", "\n")
	return s, crlf
}

// truncateLeft keeps the end of s within w cells, e.g. for long directory paths.
func truncateLeft(s string, w int) string {
	if lipgloss.Width(s) <= w {
		return s
	}
	if w <= 1 {
		return "…"
	}
	r := []rune(s)
	for len(r) > 0 && lipgloss.Width(string(r)) > w-1 {
		r = r[1:]
	}
	return "…" + string(r)
}
