package ui

import (
	"fmt"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"unicode/utf8"
)

// TermController manages the terminal state used by interactive TUIs.
type TermController struct {
	savedState string
}

// SetupRawTerminal enables cbreak input without echo and enters the alternate screen.
func SetupRawTerminal() (*TermController, error) {
	cmdGet := exec.Command("stty", "-g")
	cmdGet.Stdin = os.Stdin
	out, err := cmdGet.Output()
	if err != nil {
		return nil, fmt.Errorf("interactive TUI mode requires an interactive terminal (stdin/stdout must be a TTY)")
	}
	saved := strings.TrimSpace(string(out))

	cmdSet := exec.Command("stty", "cbreak", "-echo")
	cmdSet.Stdin = os.Stdin
	if err := cmdSet.Run(); err != nil {
		return nil, fmt.Errorf("failed to configure raw terminal mode: %w", err)
	}

	fmt.Print("\033[?1049h\033[?25l")
	return &TermController{savedState: saved}, nil
}

// Restore restores terminal settings and leaves the alternate screen.
func (tc *TermController) Restore() {
	if tc == nil {
		return
	}
	fmt.Print("\033[?25h\033[?1049l")
	if tc.savedState != "" {
		cmd := exec.Command("stty", tc.savedState)
		cmd.Stdin = os.Stdin
		_ = cmd.Run()
	} else {
		cmd := exec.Command("stty", "sane")
		cmd.Stdin = os.Stdin
		_ = cmd.Run()
	}
}

// KeyType identifies a common TUI key event.
type KeyType int

const (
	KeyNone KeyType = iota
	KeyUp
	KeyDown
	KeyLeft
	KeyRight
	KeyEnter
	KeyEsc
	KeyBackspace
	KeyTab
	KeyCtrlC
	KeyChar
)

// KeyEvent represents one terminal key event.
type KeyEvent struct {
	Type KeyType
	Ch   rune
}

// ReadKeyEvent reads arrows, function keys, or UTF-8 characters from stdin.
func ReadKeyEvent() KeyEvent {
	buf := make([]byte, 16)
	n, err := os.Stdin.Read(buf)
	if err != nil || n == 0 {
		return KeyEvent{Type: KeyNone}
	}

	b := buf[0]
	switch b {
	case 3:
		return KeyEvent{Type: KeyCtrlC}
	case 10, 13:
		return KeyEvent{Type: KeyEnter}
	case 8, 127:
		return KeyEvent{Type: KeyBackspace}
	case 9:
		return KeyEvent{Type: KeyTab}
	case 27:
		if n >= 3 && buf[1] == '[' {
			switch buf[2] {
			case 'A':
				return KeyEvent{Type: KeyUp}
			case 'B':
				return KeyEvent{Type: KeyDown}
			case 'C':
				return KeyEvent{Type: KeyRight}
			case 'D':
				return KeyEvent{Type: KeyLeft}
			}
		}
		return KeyEvent{Type: KeyEsc}
	default:
		r, _ := utf8.DecodeRune(buf[:n])
		if r == utf8.RuneError && n == 1 {
			r = rune(b)
		}
		return KeyEvent{Type: KeyChar, Ch: r}
	}
}

// GetTerminalSize returns rows and columns, falling back to 24 by 80.
func GetTerminalSize() (int, int) {
	cmd := exec.Command("stty", "size")
	cmd.Stdin = os.Stdin
	out, err := cmd.Output()
	if err == nil {
		fields := strings.Fields(string(out))
		if len(fields) >= 2 {
			rows, _ := strconv.Atoi(fields[0])
			cols, _ := strconv.Atoi(fields[1])
			if rows > 0 && cols > 0 {
				return rows, cols
			}
		}
	}
	return 24, 80
}
