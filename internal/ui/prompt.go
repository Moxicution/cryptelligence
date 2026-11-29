package ui

import (
	"strings"

	"github.com/charmbracelet/bubbles/textinput"
	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/lipgloss"
)

// promptKind identifies what a modal prompt is asking for, so the root model
// knows what to do with the answer.
type promptKind int

const (
	promptOpenPassword    promptKind = iota // password to unlock an encrypted file
	promptNewPassword                       // first entry of a new password
	promptConfirmPassword                   // second entry of a new password
	promptNewFile                           // file name for a new document
	promptDiscard                           // yes/no: discard unsaved changes
	promptOverwrite                         // yes/no: overwrite an existing file
	promptWritePlaintext                    // yes/no: write an unencrypted copy
	promptDeleteOriginal                    // yes/no: delete the plaintext original
)

// prompt is a small modal dialog: either a text/password input or a yes/no question.
type prompt struct {
	kind  promptKind
	title string
	body  string
	hint  string
	err   string
	yesNo bool
	input textinput.Model
}

func newInputPrompt(kind promptKind, title, body, hint string, password bool) *prompt {
	ti := textinput.New()
	ti.Prompt = "› "
	ti.PromptStyle = promptTitle
	ti.Width = 40
	ti.CharLimit = 1024
	if password {
		ti.EchoMode = textinput.EchoPassword
		ti.EchoCharacter = '•'
	}
	ti.Focus()
	return &prompt{kind: kind, title: title, body: body, hint: hint, input: ti}
}

func newConfirmPrompt(kind promptKind, title, body string) *prompt {
	return &prompt{kind: kind, title: title, body: body, hint: "y yes • n no", yesNo: true}
}

// take returns the entered text and clears the input, so a password does not
// linger in the text field.
func (p *prompt) take() string {
	v := p.input.Value()
	p.input.Reset()
	return v
}

func (p *prompt) update(msg tea.Msg) tea.Cmd {
	if p.yesNo {
		return nil
	}
	var cmd tea.Cmd
	p.input, cmd = p.input.Update(msg)
	return cmd
}

func (p *prompt) view(width int) string {
	boxWidth := min(60, width-4)
	if boxWidth < 20 {
		boxWidth = width
	}
	inner := boxWidth - promptBox.GetHorizontalFrameSize()

	var parts []string
	parts = append(parts, promptTitle.Render(p.title))
	if p.body != "" {
		parts = append(parts, lipgloss.NewStyle().Width(inner).Render(p.body))
	}
	if !p.yesNo {
		p.input.Width = max(10, inner-4)
		parts = append(parts, "", p.input.View())
	}
	if p.err != "" {
		parts = append(parts, "", promptErr.Width(inner).Render(p.err))
	}
	if p.hint != "" {
		parts = append(parts, "", promptHint.Width(inner).Render(p.hint))
	}
	return promptBox.Width(boxWidth - promptBox.GetHorizontalBorderSize()).Render(strings.Join(parts, "\n"))
}
