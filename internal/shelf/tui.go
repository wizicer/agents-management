package shelf

import (
	"archive/zip"
	"bufio"
	"fmt"
	"io"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"syscall"

	"agents_management/internal/ui"
)

const (
	tuiTabShelf = 0
	tuiTabScan  = 1
)

type shelfTUI struct {
	Mgr        *Manager
	Tab        int
	AllRepos   bool
	Items      []ShelfItem
	Candidates []ScanCandidate
	Selected   int
	TermRows   int
	TermCols   int
	StatusMsg  string
	StatusErr  bool
}

// RunTUI 启动 am shelf 交互式终端界面
func (m *Manager) RunTUI(allRepos bool) error {
	restore, err := enableRawMode()
	if err != nil {
		return fmt.Errorf("failed to initialize interactive TUI: %w", err)
	}
	defer restore()

	sigCh := make(chan os.Signal, 1)
	signal.Notify(sigCh, syscall.SIGINT, syscall.SIGTERM)
	go func() {
		<-sigCh
		restore()
		fmt.Print("\033[?25h\033[?1049l")
		os.Exit(0)
	}()

	rows, cols := getTermSize()
	t := &shelfTUI{
		Mgr:      m,
		Tab:      tuiTabShelf,
		AllRepos: allRepos || m.WS == nil,
		TermRows: rows,
		TermCols: cols,
	}
	if err := t.reload(); err != nil {
		return err
	}

	// 若当前在工作区内且架子上暂无本仓库条目，默认切到 Scan 视图方便直接上架
	if len(t.Items) == 0 && len(t.Candidates) > 0 {
		t.Tab = tuiTabScan
	}

	fmt.Print("\033[?1049h\033[?25l")
	defer fmt.Print("\033[?25h\033[?1049l")

	reader := bufio.NewReader(os.Stdin)
	for {
		t.TermRows, t.TermCols = getTermSize()
		t.render()

		key, err := readTUIKey(reader)
		if err != nil {
			break
		}

		switch key {
		case "q", "esc":
			return nil
		case "tab":
			if t.Tab == tuiTabShelf && m.WS != nil {
				t.Tab = tuiTabScan
			} else {
				t.Tab = tuiTabShelf
			}
			t.Selected = 0
			t.clampSelection()
		case "up", "k":
			if t.Selected > 0 {
				t.Selected--
			}
		case "down", "j":
			t.Selected++
			t.clampSelection()
		case "A":
			if m.WS != nil {
				t.AllRepos = !t.AllRepos
				_ = t.reload()
				t.setStatus(fmt.Sprintf("Scope: %s", scopeLabel(t.AllRepos, m)), false)
			}
		case "a":
			if t.Tab == tuiTabScan && t.Selected < len(t.Candidates) {
				cand := t.Candidates[t.Selected]
				if cand.Status != StatusNotShelved {
					t.setStatus(fmt.Sprintf("Already shelved as %s; press [u] to update", cand.ShelfRelPath), true)
					continue
				}
				repoRel := ""
				if m.WS != nil {
					repoRel = m.WS.RelPath
				}
				suggestions := SuggestShelfNames(repoRel, cand.SourceRelPath, cand.Type)
				name, ok := t.promptSuggestedName(reader, suggestions)
				if !ok {
					t.setStatus("Cancelled", false)
					continue
				}
				item, addErr := m.Add(AddOptions{
					Source: cand.SourceRelPath,
					Name:   name,
				})
				if addErr != nil {
					t.setStatus(addErr.Error(), true)
				} else {
					_ = t.reload()
					t.setStatus(fmt.Sprintf("Added %s (%s)", item.Name, item.ShelfRelPath), false)
				}
			}
		case "u":
			t.handleUpdateSingle()
		case "U":
			res, uErr := m.Update(UpdateOptions{All: t.AllRepos})
			if uErr != nil {
				t.setStatus(uErr.Error(), true)
			} else {
				updated := 0
				for _, r := range res {
					if r.Action == "updated" {
						updated++
					}
				}
				_ = t.reload()
				t.setStatus(fmt.Sprintf("Checked %d item(s), updated %d", len(res), updated), false)
			}
		case "r":
			if t.Tab == tuiTabShelf && t.Selected < len(t.Items) {
				curr := t.Items[t.Selected]
				newName, ok := t.promptInput(reader, fmt.Sprintf("Rename %q to", curr.Name))
				if !ok {
					t.setStatus("Cancelled", false)
					continue
				}
				if strings.TrimSpace(newName) != "" {
					renamed, rErr := m.Rename(curr.Name, newName)
					if rErr != nil {
						t.setStatus(rErr.Error(), true)
					} else {
						_ = t.reload()
						t.setStatus(fmt.Sprintf("Renamed -> %s", renamed.ShelfRelPath), false)
					}
				}
			}
		case "d":
			if t.Tab == tuiTabShelf && t.Selected < len(t.Items) {
				curr := t.Items[t.Selected]
				ans, ok := t.promptInput(reader, fmt.Sprintf("Remove %s from shelf? [y/N]", curr.ShelfRelPath))
				if !ok {
					t.setStatus("Cancelled", false)
					continue
				}
				if strings.EqualFold(ans, "y") || strings.EqualFold(ans, "yes") {
					if _, rmErr := m.Remove(RemoveOptions{Name: curr.ShelfRelPath}); rmErr != nil {
						t.setStatus(rmErr.Error(), true)
					} else {
						_ = t.reload()
						t.setStatus(fmt.Sprintf("Removed %s", curr.ShelfRelPath), false)
					}
				}
			}
		case "o":
			t.handleOpen()
		case "O":
			t.handleReveal()
		}
	}
	return nil
}

func (t *shelfTUI) reload() error {
	items, err := t.Mgr.List(t.AllRepos)
	if err != nil {
		return err
	}
	t.Items = items

	if t.Mgr.WS != nil {
		cands, sErr := t.Mgr.Scan()
		if sErr == nil {
			t.Candidates = cands
		}
	}
	t.clampSelection()
	return nil
}

func (t *shelfTUI) clampSelection() {
	n := len(t.Items)
	if t.Tab == tuiTabScan {
		n = len(t.Candidates)
	}
	if n == 0 {
		t.Selected = 0
		return
	}
	if t.Selected >= n {
		t.Selected = n - 1
	}
	if t.Selected < 0 {
		t.Selected = 0
	}
}

func (t *shelfTUI) setStatus(msg string, isErr bool) {
	t.StatusMsg = msg
	t.StatusErr = isErr
}

func (t *shelfTUI) handleUpdateSingle() {
	var targetName string
	if t.Tab == tuiTabShelf && t.Selected < len(t.Items) {
		targetName = t.Items[t.Selected].ShelfRelPath
	} else if t.Tab == tuiTabScan && t.Selected < len(t.Candidates) {
		cand := t.Candidates[t.Selected]
		if cand.ShelfRelPath == "" {
			t.setStatus("Item is not shelved yet; press [a] to add", true)
			return
		}
		targetName = cand.ShelfRelPath
	} else {
		return
	}

	res, err := t.Mgr.Update(UpdateOptions{Name: targetName})
	if err != nil {
		t.setStatus(err.Error(), true)
		return
	}
	_ = t.reload()
	if len(res) > 0 {
		t.setStatus(fmt.Sprintf("%s: %s", res[0].Item.Name, res[0].Action), false)
	}
}

func (t *shelfTUI) handleOpen() {
	if t.Tab == tuiTabShelf && t.Selected < len(t.Items) {
		it := t.Items[t.Selected]
		shelfFile := filepath.Join(t.Mgr.ShelfRoot, filepath.FromSlash(it.ShelfRelPath))
		if it.Type == TypeSite {
			entryHTML, err := extractSiteForPreview(shelfFile, it.Name, filepath.Base(filepath.FromSlash(it.SourceRelPath)))
			if err != nil {
				t.setStatus(fmt.Sprintf("preview failed: %v", err), true)
				return
			}
			if err := openWithDefaultApp(entryHTML); err != nil {
				t.setStatus(fmt.Sprintf("open failed: %v", err), true)
				return
			}
			t.setStatus(fmt.Sprintf("Opened %s in browser", filepath.Base(entryHTML)), false)
			return
		}
		if err := openWithDefaultApp(shelfFile); err != nil {
			t.setStatus(fmt.Sprintf("open failed: %v", err), true)
			return
		}
		t.setStatus(fmt.Sprintf("Opened %s", it.ShelfRelPath), false)
		return
	}

	if t.Tab == tuiTabScan && t.Selected < len(t.Candidates) && t.Mgr.WS != nil {
		cand := t.Candidates[t.Selected]
		localPath := filepath.Join(t.Mgr.WS.RepoRoot, filepath.FromSlash(cand.SourceRelPath))
		if info, err := os.Stat(localPath); err == nil && info.IsDir() {
			localPath = filepath.Join(localPath, "index.html")
		}
		if err := openWithDefaultApp(localPath); err != nil {
			t.setStatus(fmt.Sprintf("open failed: %v", err), true)
			return
		}
		t.setStatus(fmt.Sprintf("Opened %s", cand.SourceRelPath), false)
	}
}

func (t *shelfTUI) handleReveal() {
	var targetPath string
	if t.Tab == tuiTabShelf && t.Selected < len(t.Items) {
		targetPath = filepath.Join(t.Mgr.ShelfRoot, filepath.FromSlash(t.Items[t.Selected].ShelfRelPath))
	} else if t.Tab == tuiTabScan && t.Selected < len(t.Candidates) && t.Candidates[t.Selected].ShelfRelPath != "" {
		targetPath = filepath.Join(t.Mgr.ShelfRoot, filepath.FromSlash(t.Candidates[t.Selected].ShelfRelPath))
	} else {
		targetPath = t.Mgr.ShelfRoot
	}

	var cmd *exec.Cmd
	switch runtime.GOOS {
	case "darwin":
		cmd = exec.Command("open", "-R", targetPath)
	case "windows":
		cmd = exec.Command("explorer", "/select,"+targetPath)
	default:
		cmd = exec.Command("xdg-open", filepath.Dir(targetPath))
	}
	if err := cmd.Start(); err != nil {
		t.setStatus(fmt.Sprintf("reveal failed: %v", err), true)
	} else {
		t.setStatus("Revealed in file manager", false)
	}
}

func openWithDefaultApp(targetPath string) error {
	var cmd *exec.Cmd
	switch runtime.GOOS {
	case "darwin":
		cmd = exec.Command("open", targetPath)
	case "windows":
		cmd = exec.Command("cmd", "/c", "start", "", targetPath)
	default:
		cmd = exec.Command("xdg-open", targetPath)
	}
	return cmd.Start()
}

func extractSiteForPreview(zipPath, itemName, preferredHTML string) (string, error) {
	zr, err := zip.OpenReader(zipPath)
	if err != nil {
		return "", err
	}
	defer zr.Close()

	previewDir := filepath.Join(os.TempDir(), "am-shelf-preview", itemName)
	_ = os.RemoveAll(previewDir)
	if err := os.MkdirAll(previewDir, 0755); err != nil {
		return "", err
	}

	var firstHTML, indexHTML, matchedHTML string
	for _, f := range zr.File {
		if f.FileInfo().IsDir() {
			continue
		}
		cleanRel := filepath.Clean(filepath.FromSlash(f.Name))
		if strings.HasPrefix(cleanRel, "..") || filepath.IsAbs(cleanRel) {
			continue
		}
		dst := filepath.Join(previewDir, cleanRel)
		if err := os.MkdirAll(filepath.Dir(dst), 0755); err != nil {
			return "", err
		}
		rc, err := f.Open()
		if err != nil {
			return "", err
		}
		outFile, err := os.OpenFile(dst, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0644)
		if err != nil {
			rc.Close()
			return "", err
		}
		_, cpErr := io.Copy(outFile, rc)
		outFile.Close()
		rc.Close()
		if cpErr != nil {
			return "", cpErr
		}

		ext := strings.ToLower(filepath.Ext(dst))
		if ext == ".html" || ext == ".htm" {
			if firstHTML == "" {
				firstHTML = dst
			}
			if strings.EqualFold(filepath.Base(dst), "index.html") && indexHTML == "" {
				indexHTML = dst
			}
			if preferredHTML != "" && strings.EqualFold(filepath.Base(dst), preferredHTML) && matchedHTML == "" {
				matchedHTML = dst
			}
		}
	}

	if matchedHTML != "" {
		return matchedHTML, nil
	}
	if indexHTML != "" {
		return indexHTML, nil
	}
	if firstHTML != "" {
		return firstHTML, nil
	}
	return "", fmt.Errorf("no HTML entry file found inside %s", filepath.Base(zipPath))
}

func (t *shelfTUI) promptSuggestedName(reader *bufio.Reader, suggestions []string) (string, bool) {
	fmt.Print("\033[?25h\n  Choose shelf name or type a custom name (Esc / Ctrl+C to cancel):\n")
	for i, s := range suggestions {
		tag := ""
		if i == 0 {
			tag = " (default)"
		}
		fmt.Printf("    [%d] %s%s\n", i+1, s, ui.Dim(tag))
	}
	fmt.Printf("  Name or [1-%d] (Enter = 1): ", len(suggestions))
	defer fmt.Print("\033[?25l")

	ans, ok := readLineRaw(reader)
	if !ok {
		return "", false
	}
	if ans == "" && len(suggestions) > 0 {
		return suggestions[0], true
	}
	if idx, convErr := strconv.Atoi(ans); convErr == nil && idx >= 1 && idx <= len(suggestions) {
		return suggestions[idx-1], true
	}
	return ans, true
}

func (t *shelfTUI) promptInput(reader *bufio.Reader, prompt string) (string, bool) {
	fmt.Printf("\033[?25h\n  %s %s: ", ui.Cyan(prompt), ui.Dim("(Esc / Ctrl+C to cancel)"))
	defer fmt.Print("\033[?25l")
	return readLineRaw(reader)
}

// readLineRaw 在 raw 模式下安全读取一行文本，支持 Esc / Ctrl+C / Ctrl+D 取消并过滤控制/方向键转义序列
func readLineRaw(reader *bufio.Reader) (string, bool) {
	cmdDisableSig := exec.Command("stty", "-isig")
	cmdDisableSig.Stdin = os.Stdin
	_ = cmdDisableSig.Run()
	defer func() {
		cmdEnableSig := exec.Command("stty", "isig")
		cmdEnableSig.Stdin = os.Stdin
		_ = cmdEnableSig.Run()
	}()

	var runes []rune
	for {
		r, _, err := reader.ReadRune()
		if err != nil {
			return "", false
		}

		switch r {
		case 3, 4: // Ctrl+C, Ctrl+D
			return "", false
		case 27: // Esc 或方向键转义序列
			if reader.Buffered() == 0 {
				return "", false
			}
			next, _, nErr := reader.ReadRune()
			if nErr != nil || (next != '[' && next != 'O') {
				return "", false
			}
			// 消费方向键/功能键序列直到字母或 '~' 结束
			for {
				seq, _, sErr := reader.ReadRune()
				if sErr != nil || (seq >= 'A' && seq <= 'Z') || (seq >= 'a' && seq <= 'z') || seq == '~' {
					break
				}
			}
		case '\r', '\n':
			return strings.TrimSpace(string(runes)), true
		case 127, 8: // Backspace / Delete
			if len(runes) > 0 {
				runes = runes[:len(runes)-1]
				fmt.Print("\b \b")
			}
		default:
			if r < 32 {
				// 忽略其他控制字符
				continue
			}
			runes = append(runes, r)
			fmt.Print(string(r))
		}
	}
}

func (t *shelfTUI) render() {
	var sb strings.Builder
	sb.WriteString("\033[2J\033[H")

	width := t.TermCols
	if width < 40 {
		width = 80
	}
	div := ui.Dim(strings.Repeat("─", width))

	shelfTab := "[1] Shelf (" + strconv.Itoa(len(t.Items)) + ")"
	scanTab := "[2] Scan (" + strconv.Itoa(len(t.Candidates)) + ")"
	if t.Tab == tuiTabShelf {
		shelfTab = ui.BoldCyan(shelfTab)
		scanTab = ui.Dim(scanTab)
	} else {
		shelfTab = ui.Dim(shelfTab)
		scanTab = ui.BoldCyan(scanTab)
	}

	sb.WriteString(fmt.Sprintf(" 📚 Shelf: %s   %s  |  %s\n", t.Mgr.ShelfRoot, shelfTab, scanTab))
	sb.WriteString(div + "\n")

	maxDisplay := t.TermRows - 7
	if maxDisplay < 3 {
		maxDisplay = 3
	}

	if t.Tab == tuiTabShelf {
		if len(t.Items) == 0 {
			sb.WriteString("\n  ℹ️  No shelved items in current scope. Press [Tab] to scan workspace or [A] for all.\n\n")
		} else {
			start := 0
			if t.Selected >= maxDisplay {
				start = t.Selected - maxDisplay + 1
			}
			end := start + maxDisplay
			if end > len(t.Items) {
				end = len(t.Items)
			}
			for i := start; i < end; i++ {
				it := t.Items[i]
				cursor := "  "
				if i == t.Selected {
					cursor = "👉"
				}
				line := fmt.Sprintf("%s [%-4s] %-26s  %8s  ← %s (%s)",
					cursor, it.Type, it.Name, formatBytes(it.SizeBytes), it.SourceRelPath, it.RepoRelPath)
				if i == t.Selected {
					sb.WriteString(ui.BoldCyan(line) + "\n")
				} else {
					sb.WriteString(line + "\n")
				}
			}
		}
	} else {
		if len(t.Candidates) == 0 {
			sb.WriteString("\n  ℹ️  No deliverable candidates found in workspace.\n\n")
		} else {
			start := 0
			if t.Selected >= maxDisplay {
				start = t.Selected - maxDisplay + 1
			}
			end := start + maxDisplay
			if end > len(t.Candidates) {
				end = len(t.Candidates)
			}
			for i := start; i < end; i++ {
				c := t.Candidates[i]
				cursor := "  "
				if i == t.Selected {
					cursor = "👉"
				}
				statusBadge := ui.Dim("[new]")
				switch c.Status {
				case StatusUpToDate:
					statusBadge = ui.Green("[synced]")
				case StatusOutdated:
					statusBadge = ui.Yellow("[outdated]")
				}
				line := fmt.Sprintf("%s [%-4s] %-34s  %s  (as: %s)",
					cursor, c.Type, c.SourceRelPath, statusBadge, c.SuggestedName)
				if i == t.Selected {
					sb.WriteString(ui.BoldCyan(line) + "\n")
				} else {
					sb.WriteString(line + "\n")
				}
			}
		}
	}

	sb.WriteString(div + "\n")
	if t.StatusMsg != "" {
		if t.StatusErr {
			sb.WriteString(" ❌ " + ui.Red(t.StatusMsg) + "\n")
		} else {
			sb.WriteString(" ℹ️  " + ui.Green(t.StatusMsg) + "\n")
		}
	} else {
		sb.WriteString("\n")
	}

	if t.Tab == tuiTabShelf {
		sb.WriteString(" [↑/↓] Move  [Tab] Scan  [u/U] Update(All)  [r] Rename  [d] Remove  [o] Open  [O] Reveal  [A] Scope  [q] Quit\n")
	} else {
		sb.WriteString(" [↑/↓] Move  [Tab] Shelf  [a] Add to Shelf  [u/U] Update(All)  [o] Open  [O] Reveal  [q] Quit\n")
	}

	fmt.Print(sb.String())
}

func scopeLabel(all bool, m *Manager) string {
	if all || m.WS == nil {
		return "all workspaces"
	}
	return m.WS.RelPath
}

func formatBytes(b int64) string {
	if b < 1024 {
		return fmt.Sprintf("%dB", b)
	}
	if b < 1024*1024 {
		return fmt.Sprintf("%.1fKB", float64(b)/1024)
	}
	return fmt.Sprintf("%.1fMB", float64(b)/(1024*1024))
}

func enableRawMode() (func(), error) {
	cmdGet := exec.Command("stty", "-g")
	cmdGet.Stdin = os.Stdin
	out, err := cmdGet.Output()
	if err != nil {
		return nil, err
	}
	saved := strings.TrimSpace(string(out))

	cmdSet := exec.Command("stty", "cbreak", "-echo")
	cmdSet.Stdin = os.Stdin
	if err := cmdSet.Run(); err != nil {
		return nil, err
	}
	return func() {
		cmdRestore := exec.Command("stty", saved)
		cmdRestore.Stdin = os.Stdin
		_ = cmdRestore.Run()
	}, nil
}

func getTermSize() (int, int) {
	cmd := exec.Command("stty", "size")
	cmd.Stdin = os.Stdin
	out, err := cmd.Output()
	if err != nil {
		return 24, 80
	}
	parts := strings.Fields(strings.TrimSpace(string(out)))
	if len(parts) != 2 {
		return 24, 80
	}
	rows, err1 := strconv.Atoi(parts[0])
	cols, err2 := strconv.Atoi(parts[1])
	if err1 != nil || err2 != nil || rows <= 0 || cols <= 0 {
		return 24, 80
	}
	return rows, cols
}

func readTUIKey(reader *bufio.Reader) (string, error) {
	b, err := reader.ReadByte()
	if err != nil {
		return "", err
	}
	switch b {
	case '\t':
		return "tab", nil
	case 27:
		if reader.Buffered() == 0 {
			return "esc", nil
		}
		b2, _ := reader.ReadByte()
		if b2 == '[' {
			b3, _ := reader.ReadByte()
			switch b3 {
			case 'A':
				return "up", nil
			case 'B':
				return "down", nil
			}
		}
		return "esc", nil
	default:
		return string(b), nil
	}
}
