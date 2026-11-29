package ui

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	tea "github.com/charmbracelet/bubbletea"

	"github.com/Moxicution/cryptelligence/internal/vault"
)

func init() {
	// Fast KDF and short status timers keep the tests quick.
	vault.DefaultParams = vault.Params{Time: 1, MemoryKiB: 64, Threads: 1}
	statusDuration = time.Millisecond
}

// run executes cmd and feeds the results of background jobs back into the
// model, the way the Bubble Tea runtime would. Timer-style messages (spinner,
// cursor blink, status timeout) are dropped so the loop terminates.
func run(t *testing.T, m *Model, cmd tea.Cmd) {
	t.Helper()
	queue := []tea.Cmd{cmd}
	for len(queue) > 0 {
		c := queue[0]
		queue = queue[1:]
		if c == nil {
			continue
		}
		done := make(chan tea.Msg, 1)
		go func() { done <- c() }()
		var msg tea.Msg
		select {
		case msg = <-done:
		case <-time.After(10 * time.Second):
			t.Fatal("command timed out")
		}
		switch msg := msg.(type) {
		case tea.BatchMsg:
			queue = append(queue, msg...)
		case fileReadMsg, decryptedMsg, writtenMsg:
			_, next := m.Update(msg)
			queue = append(queue, next)
		}
	}
}

func press(t *testing.T, m *Model, keys ...string) {
	t.Helper()
	for _, k := range keys {
		var msg tea.KeyMsg
		switch k {
		case "enter":
			msg = tea.KeyMsg{Type: tea.KeyEnter}
		case "esc":
			msg = tea.KeyMsg{Type: tea.KeyEsc}
		case "ctrl+s":
			msg = tea.KeyMsg{Type: tea.KeyCtrlS}
		case "ctrl+end":
			msg = tea.KeyMsg{Type: tea.KeyCtrlEnd}
		default:
			msg = tea.KeyMsg{Type: tea.KeyRunes, Runes: []rune(k)}
		}
		_, cmd := m.Update(msg)
		run(t, m, cmd)
	}
}

func start(t *testing.T, opts Options) *Model {
	t.Helper()
	opts.Style = "notty"
	m := New(opts)
	m.Update(tea.WindowSizeMsg{Width: 100, Height: 30})
	run(t, m, m.Init())
	return m
}

func TestEncryptOpenEditFlow(t *testing.T) {
	dir := t.TempDir()
	plainPath := filepath.Join(dir, "notes.md")
	if err := os.WriteFile(plainPath, []byte("# Hi\n"), 0o644); err != nil {
		t.Fatal(err)
	}

	m := start(t, Options{Dir: dir, File: plainPath})
	if m.screen != screenViewer || m.doc == nil || m.doc.text != "# Hi\n" {
		t.Fatalf("plain file not opened: screen=%v doc=%+v", m.screen, m.doc)
	}

	// Encrypt, with one mismatched confirmation first.
	press(t, m, "x", "secret-pass", "enter", "typo", "enter")
	if m.prompt == nil || m.prompt.kind != promptNewPassword || m.prompt.err == "" {
		t.Fatal("password mismatch was not reported")
	}
	press(t, m, "secret-pass", "enter", "secret-pass", "enter")
	if m.prompt == nil || m.prompt.kind != promptDeleteOriginal {
		t.Fatal("expected the delete-original prompt after encrypting")
	}
	press(t, m, "y")

	encPath := plainPath + ".enc"
	if _, err := os.Stat(plainPath); !os.IsNotExist(err) {
		t.Fatal("plaintext original still exists")
	}
	data, err := os.ReadFile(encPath)
	if err != nil || !vault.IsEncrypted(data) {
		t.Fatalf("encrypted file missing or not encrypted: %v", err)
	}

	// Back to the browser and reopen the encrypted file.
	press(t, m, "esc")
	if m.screen != screenBrowser || m.doc != nil {
		t.Fatal("did not return to the browser")
	}
	m.browser.selectName("notes.md.enc")
	press(t, m, "enter")
	if m.prompt == nil || m.prompt.kind != promptOpenPassword {
		t.Fatal("expected a password prompt for the encrypted file")
	}
	press(t, m, "wrong", "enter")
	if m.prompt == nil || !strings.Contains(m.prompt.err, "Wrong password") {
		t.Fatal("wrong password was not reported")
	}
	press(t, m, "secret-pass", "enter")
	if m.doc == nil || !m.doc.encrypted || m.doc.text != "# Hi\n" {
		t.Fatalf("encrypted file not opened: %+v", m.doc)
	}

	// Edit and save; the file must stay encrypted and contain the edit.
	press(t, m, "e", "ctrl+end", "more text", "ctrl+s")
	data, _ = os.ReadFile(encPath)
	plain, err := vault.Decrypt(data, []byte("secret-pass"))
	if err != nil || !strings.Contains(string(plain), "more text") {
		t.Fatalf("saved file: %q, %v", plain, err)
	}
	if m.doc.dirty() {
		t.Fatal("document still marked modified after saving")
	}
}

func TestUnsavedChangesGuard(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "a.md")
	os.WriteFile(path, []byte("original\n"), 0o644)

	m := start(t, Options{Dir: dir, File: path})
	press(t, m, "e", "changed ", "esc", "esc")
	if m.prompt == nil || m.prompt.kind != promptDiscard {
		t.Fatal("leaving a modified document did not ask for confirmation")
	}
	press(t, m, "n")
	if m.screen != screenViewer || m.doc == nil {
		t.Fatal("answering no should keep the document open")
	}
	press(t, m, "esc", "y")
	if m.screen != screenBrowser {
		t.Fatal("answering yes should return to the browser")
	}
	if got, _ := os.ReadFile(path); string(got) != "original\n" {
		t.Fatalf("file changed without saving: %q", got)
	}
}

func TestCRLFIsPreserved(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "win.md")
	os.WriteFile(path, []byte("# Title\r\n\r\nbody\r\n"), 0o644)

	m := start(t, Options{Dir: dir, File: path})
	if strings.Contains(m.doc.text, "\r") {
		t.Fatal("carriage returns leaked into the editor text")
	}
	press(t, m, "e", "ctrl+end", "more", "ctrl+s")
	got, _ := os.ReadFile(path)
	if string(got) != "# Title\r\n\r\nbody\r\nmore" {
		t.Fatalf("got %q", got)
	}
}

func TestNewEncryptedDocument(t *testing.T) {
	dir := t.TempDir()
	m := start(t, Options{Dir: dir})
	press(t, m, "n", "diary.enc", "enter")
	if m.screen != screenEditor || m.doc == nil || !m.doc.encrypted {
		t.Fatal("new .enc document should open encrypted in the editor")
	}
	press(t, m, "Dear diary", "ctrl+s", "pw-12345678", "enter", "pw-12345678", "enter")
	data, err := os.ReadFile(filepath.Join(dir, "diary.enc"))
	if err != nil {
		t.Fatal(err)
	}
	plain, err := vault.Decrypt(data, []byte("pw-12345678"))
	if err != nil || !strings.Contains(string(plain), "Dear diary") {
		t.Fatalf("got %q, %v", plain, err)
	}
}

func TestTruncate(t *testing.T) {
	if got := truncate("abcdef", 4); got != "abc…" {
		t.Errorf("truncate = %q", got)
	}
	if got := truncateLeft("/very/long/path", 6); got != "…/path" {
		t.Errorf("truncateLeft = %q", got)
	}
}
