package ui

import "github.com/charmbracelet/lipgloss"

var (
	colAccent  = lipgloss.AdaptiveColor{Light: "#5A4FCF", Dark: "#9D8CFF"}
	colLock    = lipgloss.AdaptiveColor{Light: "#B5179E", Dark: "#F15BB5"}
	colOK      = lipgloss.AdaptiveColor{Light: "#2B8A3E", Dark: "#69DB7C"}
	colWarn    = lipgloss.AdaptiveColor{Light: "#B26B00", Dark: "#FFD43B"}
	colErr     = lipgloss.AdaptiveColor{Light: "#C92A2A", Dark: "#FF6B6B"}
	colDim     = lipgloss.AdaptiveColor{Light: "#868E96", Dark: "#6C757D"}
	colDir     = lipgloss.AdaptiveColor{Light: "#1971C2", Dark: "#74C0FC"}
	colBarBg   = lipgloss.AdaptiveColor{Light: "#E9ECEF", Dark: "#24283B"}
	colBarText = lipgloss.AdaptiveColor{Light: "#343A40", Dark: "#C0CAF5"}
)

var (
	headerStyle = lipgloss.NewStyle().Background(colBarBg).Foreground(colBarText)
	brandStyle  = lipgloss.NewStyle().Background(colAccent).Foreground(lipgloss.Color("#FFFFFF")).Bold(true).Padding(0, 1)
	titleStyle  = lipgloss.NewStyle().Background(colBarBg).Foreground(colBarText).Bold(true).Padding(0, 1)
	metaStyle   = lipgloss.NewStyle().Background(colBarBg).Foreground(colDim).Padding(0, 1)

	badgeBase      = lipgloss.NewStyle().Foreground(lipgloss.Color("#FFFFFF")).Bold(true).Padding(0, 1)
	badgeEncrypted = badgeBase.Background(colLock)
	badgePlain     = badgeBase.Background(colDim)
	badgeModified  = badgeBase.Background(colWarn).Foreground(lipgloss.Color("#000000"))
	badgeMode      = badgeBase.Background(colAccent)

	helpKeyStyle  = lipgloss.NewStyle().Foreground(colAccent).Bold(true)
	helpDescStyle = lipgloss.NewStyle().Foreground(colDim)
	helpSepStyle  = lipgloss.NewStyle().Foreground(colDim).SetString(" • ")

	statusInfo    = lipgloss.NewStyle().Foreground(colDim)
	statusSuccess = lipgloss.NewStyle().Foreground(colOK)
	statusError   = lipgloss.NewStyle().Foreground(colErr).Bold(true)
	statusBusy    = lipgloss.NewStyle().Foreground(colAccent)

	cursorStyle = lipgloss.NewStyle().Foreground(colAccent).Bold(true)
	dirStyle    = lipgloss.NewStyle().Foreground(colDir).Bold(true)
	fileStyle   = lipgloss.NewStyle()
	lockTag     = lipgloss.NewStyle().Foreground(colLock).Bold(true).SetString("[locked]")
	dimStyle    = lipgloss.NewStyle().Foreground(colDim)

	promptBox = lipgloss.NewStyle().
			Border(lipgloss.RoundedBorder()).
			BorderForeground(colAccent).
			Padding(1, 2)
	promptTitle = lipgloss.NewStyle().Bold(true).Foreground(colAccent)
	promptHint  = lipgloss.NewStyle().Foreground(colDim)
	promptErr   = lipgloss.NewStyle().Foreground(colErr)
)
