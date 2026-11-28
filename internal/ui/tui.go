package ui

import (
	"fmt"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"unicode/utf8"
)

// TermController 保存并管理交互式 TUI 的原始终端状态
type TermController struct {
	savedState string
}

// SetupRawTerminal 将标准输入切换为 cbreak -echo 模式并启用备用屏幕缓冲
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

// Restore 恢复原始终端设置并退出备用屏幕缓冲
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

// KeyType 表示 TUI 通用按键事件类型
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

// KeyEvent 表示一次读取到的终端按键事件
type KeyEvent struct {
	Type KeyType
	Ch   rune
}

// ReadKeyEvent 从标准输入读取单个终端按键事件（支持方向键、功能键与 UTF-8 字符）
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

// GetTerminalSize 返回当前终端的 (rows, cols)，失败时回退为 (24, 80)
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
