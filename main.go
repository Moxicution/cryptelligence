// Command cryptelligence is a terminal app for reading, editing, encrypting
// and decrypting markdown files.
//
// Usage:
//
//	cryptelligence [flags] [directory | file]
//
// With no argument it opens a file browser in the current directory. A file
// argument opens that file directly (asking for the password if it is
// encrypted); a path that does not exist yet starts a new document there.
package main

import (
	"errors"
	"flag"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"

	tea "github.com/charmbracelet/bubbletea"
	"github.com/charmbracelet/glamour/styles"
	"github.com/charmbracelet/lipgloss"

	"github.com/Moxicution/cryptelligence/internal/ui"
)

var version = "dev"

func main() {
	style := flag.String("style", "auto", "markdown theme: auto, "+strings.Join(styleNames(), ", "))
	showVersion := flag.Bool("version", false, "print the version and exit")
	flag.Usage = func() {
		fmt.Fprintf(flag.CommandLine.Output(), "Usage: %s [flags] [directory | file]\n\nFlags:\n", filepath.Base(os.Args[0]))
		flag.PrintDefaults()
	}
	flag.Parse()

	if *showVersion {
		fmt.Println("cryptelligence", version)
		return
	}
	if flag.NArg() > 1 {
		flag.Usage()
		os.Exit(2)
	}

	opts, err := resolveTarget(flag.Arg(0))
	if err != nil {
		fail(err)
	}
	if opts.Style, err = resolveStyle(*style); err != nil {
		fail(err)
	}

	p := tea.NewProgram(ui.New(opts), tea.WithAltScreen())
	if _, err := p.Run(); err != nil {
		fail(err)
	}
}

// resolveTarget turns the optional command-line argument into start-up options.
func resolveTarget(arg string) (ui.Options, error) {
	if arg == "" {
		arg = "."
	}
	abs, err := filepath.Abs(arg)
	if err != nil {
		return ui.Options{}, err
	}
	info, err := os.Stat(abs)
	switch {
	case err == nil && info.IsDir():
		return ui.Options{Dir: abs}, nil
	case err == nil:
		return ui.Options{Dir: filepath.Dir(abs), File: abs}, nil
	case errors.Is(err, fs.ErrNotExist):
		dir := filepath.Dir(abs)
		if d, derr := os.Stat(dir); derr != nil || !d.IsDir() {
			return ui.Options{}, fmt.Errorf("folder %s does not exist", dir)
		}
		if filepath.Ext(abs) == "" {
			abs += ".md"
		}
		return ui.Options{Dir: dir, NewFile: abs}, nil
	default:
		return ui.Options{}, err
	}
}

// resolveStyle picks a glamour theme. "auto" is resolved here, before the
// program starts, because querying the terminal's background colour while
// Bubble Tea owns the input stream can swallow keystrokes.
func resolveStyle(name string) (string, error) {
	name = strings.ToLower(strings.TrimSpace(name))
	if name == "" || name == styles.AutoStyle {
		if lipgloss.HasDarkBackground() {
			return styles.DarkStyle, nil
		}
		return styles.LightStyle, nil
	}
	if _, ok := styles.DefaultStyles[name]; !ok {
		return "", fmt.Errorf("unknown style %q (choose auto, %s)", name, strings.Join(styleNames(), ", "))
	}
	return name, nil
}

func styleNames() []string {
	names := make([]string, 0, len(styles.DefaultStyles))
	for n := range styles.DefaultStyles {
		names = append(names, n)
	}
	sort.Strings(names)
	return names
}

func fail(err error) {
	fmt.Fprintln(os.Stderr, "cryptelligence:", err)
	os.Exit(1)
}
