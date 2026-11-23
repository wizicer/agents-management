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
	Mgr           *Manager
	Tab           int
	AllRepos      bool
	ShowHidden    bool
	TypeFilter    ItemType
	TreeThreshold int
	TreeOverride  *bool
	Expanded      map[string]bool
	Items         []ShelfItem
	Candidates    []ScanCandidate
	Rows          []tuiRow
	Selected      int
	TermRows      int
	TermCols      int
	StatusMsg     string
	StatusErr     bool
}

// RunTUI 启动 am shelf 交互式终端界面
func (m *Manager) RunTUI(allRepos bool, treeThreshold int) error {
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

	if treeThreshold <= 0 && m.Cfg != nil {
		treeThreshold = m.Cfg.GetShelfTreeThreshold()
	}
	if treeThreshold <= 0 {
		treeThreshold = 30
	}

	rows, cols := getTermSize()
	t := &shelfTUI{
		Mgr:           m,
		Tab:           tuiTabShelf,
		AllRepos:      allRepos || m.WS == nil,
		TreeThreshold: treeThreshold,
		Expanded:      make(map[string]bool),
		TermRows:      rows,
		TermCols:      cols,
	}
	if err := t.reload(); err != nil {
		return err
	}

	// 若当前在工作区内且架子上暂无本仓库条目，默认切到 Scan 视图方便直接上架
	if len(t.Items) == 0 && len(t.Candidates) > 0 {
		t.Tab = tuiTabScan
		t.rebuildRows()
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
			t.rebuildRows()
		case "t":
			switch t.TypeFilter {
			case "":
				t.TypeFilter = TypeMD
			case TypeMD:
				t.TypeFilter = TypePDF
			case TypePDF:
				t.TypeFilter = TypeSite
			default:
				t.TypeFilter = ""
			}
			t.Selected = 0
			t.rebuildRows()
		case "T":
			next := !t.isTreeMode()
			t.TreeOverride = &next
			t.Selected = 0
			t.rebuildRows()
		case ".":
			t.ShowHidden = !t.ShowHidden
			t.Selected = 0
			t.rebuildRows()
			state := "hidden"
			if t.ShowHidden {
				state = "shown"
			}
			t.setStatus(fmt.Sprintf("Dot-files: %s", state), false)
		case "enter", " ", "right", "l":
			if row := t.selectedRow(); row != nil {
				if row.IsGroup {
					t.Expanded[row.GroupID] = !row.Expanded
					t.rebuildRows()
				} else if key == " " {
					t.handleQuickLook()
				} else if key == "enter" {
					t.handleOpen()
				}
			}
		case "left", "h":
			if row := t.selectedRow(); row != nil {
				if row.IsGroup && row.Expanded {
					t.Expanded[row.GroupID] = false
					t.rebuildRows()
				} else if row.Depth > 0 {
					for idx := t.Selected - 1; idx >= 0; idx-- {
						if t.Rows[idx].IsGroup && t.Rows[idx].Depth < row.Depth {
							t.Selected = idx
							break
						}
					}
				}
			}
		case "e":
			if t.isTreeMode() {
				for _, r := range t.Rows {
					if r.IsGroup {
						t.Expanded[r.GroupID] = true
					}
				}
				t.rebuildRows()
				for _, r := range t.Rows {
					if r.IsGroup {
						t.Expanded[r.GroupID] = true
					}
				}
				t.rebuildRows()
			}
		case "c":
			if t.isTreeMode() {
				t.Expanded = make(map[string]bool)
				t.Selected = 0
				t.rebuildRows()
			}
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
		case "a", "w":
			if cand := t.selectedCandidate(); cand != nil {
				if cand.Status != StatusNotShelved {
					t.setStatus(fmt.Sprintf("Already shelved as %s; press [u] to update", cand.ShelfRelPath), true)
					continue
				}
				wholeDir := key == "w"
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
					Source:   cand.SourceRelPath,
					Name:     name,
					WholeDir: wholeDir,
				})
				if addErr != nil {
					t.setStatus(addErr.Error(), true)
				} else {
					_ = t.reload()
					t.setStatus(fmt.Sprintf("Added %s (%s)", item.Name, item.ShelfRelPath), false)
				}
			} else if row := t.selectedRow(); row != nil && row.IsGroup {
				t.setStatus("Select a file item (press Enter to expand group)", true)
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
			if curr := t.selectedItem(); curr != nil {
				newName, ok := t.promptRename(reader, curr.Name)
				if !ok {
					t.setStatus("Cancelled", false)
					continue
				}
				if newName == curr.Name {
					t.setStatus("Name unchanged", false)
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
			if curr := t.selectedItem(); curr != nil {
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
	t.rebuildRows()
	return nil
}

func (t *shelfTUI) visibleItems() []ShelfItem {
	return filterItemsByVisibility(t.Items, t.ShowHidden)
}

func (t *shelfTUI) visibleCandidates() []ScanCandidate {
	return filterCandidatesByVisibility(t.Candidates, t.ShowHidden)
}

func (t *shelfTUI) isTreeMode() bool {
	if t.TreeOverride != nil {
		return *t.TreeOverride
	}
	if t.Tab == tuiTabShelf {
		return len(filterItemsByType(t.visibleItems(), t.TypeFilter)) > t.TreeThreshold
	}
	return len(filterCandidatesByType(t.visibleCandidates(), t.TypeFilter)) > t.TreeThreshold
}

func (t *shelfTUI) rebuildRows() {
	treeMode := t.isTreeMode()
	if t.Tab == tuiTabShelf {
		t.Rows = buildShelfRows(t.visibleItems(), t.TypeFilter, treeMode, t.Expanded)
	} else {
		t.Rows = buildScanRows(t.visibleCandidates(), t.TypeFilter, treeMode, t.Expanded)
	}
	t.clampSelection()
}

func (t *shelfTUI) selectedRow() *tuiRow {
	if t.Selected >= 0 && t.Selected < len(t.Rows) {
		return &t.Rows[t.Selected]
	}
	return nil
}

func (t *shelfTUI) selectedItem() *ShelfItem {
	if row := t.selectedRow(); row != nil && !row.IsGroup {
		return row.Item
	}
	return nil
}

func (t *shelfTUI) selectedCandidate() *ScanCandidate {
	if row := t.selectedRow(); row != nil && !row.IsGroup {
		return row.Candidate
	}
	return nil
}

func (t *shelfTUI) clampSelection() {
	n := len(t.Rows)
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
	if it := t.selectedItem(); it != nil {
		targetName = it.ShelfRelPath
	} else if cand := t.selectedCandidate(); cand != nil {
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

func (t *shelfTUI) resolveSelectedOpenTarget() (targetPath string, displayLabel string, err error) {
	if it := t.selectedItem(); it != nil {
		shelfFile := filepath.Join(t.Mgr.ShelfRoot, filepath.FromSlash(it.ShelfRelPath))
		if it.Type == TypeSite {
			entryHTML, exErr := extractSiteForPreview(shelfFile, it.Name, filepath.Base(filepath.FromSlash(it.SourceRelPath)))
			if exErr != nil {
				return "", "", fmt.Errorf("preview failed: %w", exErr)
			}
			return entryHTML, filepath.Base(entryHTML), nil
		}
		return shelfFile, it.ShelfRelPath, nil
	}

	if cand := t.selectedCandidate(); cand != nil && t.Mgr.WS != nil {
		localPath := filepath.Join(t.Mgr.WS.RepoRoot, filepath.FromSlash(cand.SourceRelPath))
		if info, sErr := os.Stat(localPath); sErr == nil && info.IsDir() {
			localPath = filepath.Join(localPath, "index.html")
		}
		return localPath, cand.SourceRelPath, nil
	}

	return "", "", fmt.Errorf("no item selected")
}

func (t *shelfTUI) handleOpen() {
	targetPath, label, err := t.resolveSelectedOpenTarget()
	if err != nil {
		if t.selectedRow() != nil {
			t.setStatus(err.Error(), true)
		}
		return
	}
	if err := openWithDefaultApp(targetPath); err != nil {
		t.setStatus(fmt.Sprintf("open failed: %v", err), true)
		return
	}
	t.setStatus(fmt.Sprintf("Opened %s", label), false)
}

func (t *shelfTUI) handleQuickLook() {
	targetPath, label, err := t.resolveSelectedOpenTarget()
	if err != nil {
		if t.selectedRow() != nil {
			t.setStatus(err.Error(), true)
		}
		return
	}
	if runtime.GOOS == "darwin" {
		cmd := exec.Command("qlmanage", "-p", targetPath)
		cmd.Stdout = io.Discard
		cmd.Stderr = io.Discard
		if err := cmd.Start(); err != nil {
			t.setStatus(fmt.Sprintf("QuickLook failed: %v", err), true)
			return
		}
		pid := cmd.Process.Pid
		go func() {
			// qlmanage 为无 Bundle CLI，启动后需通过 System Events 主动置前并获取焦点
			osaScript := fmt.Sprintf(`repeat 15 times
	try
		tell application "System Events"
			set p to first process whose unix id is %d
			set frontmost of p to true
			exit repeat
		end tell
	end try
	delay 0.1
end repeat`, pid)
			osaCmd := exec.Command("osascript", "-e", osaScript)
			osaCmd.Stdout = io.Discard
			osaCmd.Stderr = io.Discard
			_ = osaCmd.Run()
			_ = cmd.Wait()
		}()
		t.setStatus(fmt.Sprintf("QuickLook: %s (Esc/Cmd+W to close)", label), false)
		return
	}
	if err := openWithDefaultApp(targetPath); err != nil {
		t.setStatus(fmt.Sprintf("preview failed: %v", err), true)
		return
	}
	t.setStatus(fmt.Sprintf("Opened %s", label), false)
}

func (t *shelfTUI) handleReveal() {
	var targetPath string
	if it := t.selectedItem(); it != nil {
		targetPath = filepath.Join(t.Mgr.ShelfRoot, filepath.FromSlash(it.ShelfRelPath))
	} else if cand := t.selectedCandidate(); cand != nil && cand.ShelfRelPath != "" {
		targetPath = filepath.Join(t.Mgr.ShelfRoot, filepath.FromSlash(cand.ShelfRelPath))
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
	fmt.Printf("  Pick [1-%d] to edit, Enter = default, or type custom: ", len(suggestions))
	defer fmt.Print("\033[?25l")

	ans, ok := readLineRaw(reader)
	if !ok {
		return "", false
	}
	if ans == "" && len(suggestions) > 0 {
		return suggestions[0], true
	}
	if idx, convErr := strconv.Atoi(ans); convErr == nil && idx >= 1 && idx <= len(suggestions) {
		chosen := suggestions[idx-1]
		fmt.Printf("\n  Edit name %s: ", ui.Dim("(←/→ move, Ctrl+A/E start/end, Enter confirm, Esc cancel)"))
		return readLineRawPrefilled(reader, chosen)
	}
	return ans, true
}

func (t *shelfTUI) promptRename(reader *bufio.Reader, currentName string) (string, bool) {
	fmt.Printf("\033[?25h\n  Rename %s: ", ui.Dim("(←/→ move, Ctrl+A/E start/end, Enter confirm, Esc cancel)"))
	defer fmt.Print("\033[?25l")
	return readLineRawPrefilled(reader, currentName)
}

func (t *shelfTUI) promptInput(reader *bufio.Reader, prompt string) (string, bool) {
	fmt.Printf("\033[?25h\n  %s %s: ", ui.Cyan(prompt), ui.Dim("(Esc / Ctrl+C to cancel)"))
	defer fmt.Print("\033[?25l")
	return readLineRaw(reader)
}

func readLineRaw(reader *bufio.Reader) (string, bool) {
	return readLineRawPrefilled(reader, "")
}

// readLineRawPrefilled reads an editable line while temporarily disabling terminal signals.
func readLineRawPrefilled(reader *bufio.Reader, initial string) (string, bool) {
	cmdDisableSig := exec.Command("stty", "-isig")
	cmdDisableSig.Stdin = os.Stdin
	_ = cmdDisableSig.Run()
	defer func() {
		cmdEnableSig := exec.Command("stty", "isig")
		cmdEnableSig.Stdin = os.Stdin
		_ = cmdEnableSig.Run()
	}()
	return editLineRaw(reader, os.Stdout, initial)
}

// editLineRaw tracks rune positions; the terminal handles display widths when
// replaying the prefix, including Chinese characters and combining marks.
func editLineRaw(reader *bufio.Reader, output io.Writer, initial string) (string, bool) {
	runes := []rune(initial)
	cursor := len(runes)
	fmt.Fprint(output, "\0337") // Save the input origin, after the prompt.
	redraw := func() {
		fmt.Fprintf(output, "\0338\033[J%s\0338%s", string(runes), string(runes[:cursor]))
	}
	redraw()
	for {
		r, _, err := reader.ReadRune()
		if err != nil {
			return "", false
		}
		switch r {
		case 3, 4: // Ctrl+C, Ctrl+D
			return "", false
		case 1: // Ctrl+A
			cursor = 0
		case 5: // Ctrl+E
			cursor = len(runes)
		case 27:
			if reader.Buffered() == 0 {
				return "", false
			}
			next, _, err := reader.ReadRune()
			if err != nil || (next != '[' && next != 'O') {
				return "", false
			}
			var sequence strings.Builder
			for sequence.Len() < 32 {
				part, _, err := reader.ReadRune()
				if err != nil {
					return "", false
				}
				sequence.WriteRune(part)
				if part >= 0x40 && part <= 0x7e {
					break
				}
			}
			switch sequence.String() {
			case "D": // Left
				if cursor > 0 {
					cursor--
				}
			case "C": // Right
				if cursor < len(runes) {
					cursor++
				}
			case "H", "1~", "7~": // Home
				cursor = 0
			case "F", "4~", "8~": // End
				cursor = len(runes)
			case "3~": // Delete
				if cursor < len(runes) {
					runes = append(runes[:cursor], runes[cursor+1:]...)
				}
			}
		case '\r', '\n':
			return strings.TrimSpace(string(runes)), true
		case 127, 8: // Backspace
			if cursor > 0 {
				runes = append(runes[:cursor-1], runes[cursor:]...)
				cursor--
			}
		default:
			if r < 32 {
				continue
			}
			runes = append(runes, 0)
			copy(runes[cursor+1:], runes[cursor:])
			runes[cursor] = r
			cursor++
		}
		redraw()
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
	sb.WriteString(" " + t.renderFilterBar() + "\n")
	sb.WriteString(div + "\n")

	maxDisplay := t.TermRows - 8
	if maxDisplay < 3 {
		maxDisplay = 3
	}

	if len(t.Rows) == 0 {
		if t.Tab == tuiTabShelf {
			sb.WriteString("\n  ℹ️  No shelved items matching current filter/scope. Press [t] filter, [Tab] Scan, or [A] all.\n\n")
		} else {
			sb.WriteString("\n  ℹ️  No deliverable candidates matching current filter.\n\n")
		}
	} else {
		start := 0
		if t.Selected >= maxDisplay {
			start = t.Selected - maxDisplay + 1
		}
		end := start + maxDisplay
		if end > len(t.Rows) {
			end = len(t.Rows)
		}
		for i := start; i < end; i++ {
			row := t.Rows[i]
			cursor := "  "
			if i == t.Selected {
				cursor = "👉"
			}
			indent := strings.Repeat("  ", row.Depth)
			var line string
			if row.IsGroup {
				arrow := "▸"
				if row.Expanded {
					arrow = "▾"
				}
				line = fmt.Sprintf("%s %s%s 📁 %s (%d)", cursor, indent, arrow, row.Label, row.Count)
			} else if row.Item != nil {
				it := row.Item
				line = fmt.Sprintf("%s %s[%-4s] %-26s  %8s  ← %s (%s)",
					cursor, indent, it.Type, it.Name, formatBytes(it.SizeBytes), it.SourceRelPath, it.RepoRelPath)
			} else if row.Candidate != nil {
				c := row.Candidate
				statusBadge := ui.Dim("[new]")
				switch c.Status {
				case StatusUpToDate:
					statusBadge = ui.Green("[synced]")
				case StatusOutdated:
					statusBadge = ui.Yellow("[outdated]")
				}
				line = fmt.Sprintf("%s %s[%-4s] %-34s  %s  (as: %s)",
					cursor, indent, c.Type, c.SourceRelPath, statusBadge, c.SuggestedName)
			}
			if i == t.Selected {
				sb.WriteString(ui.BoldCyan(line) + "\n")
			} else {
				sb.WriteString(line + "\n")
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
		sb.WriteString(" [↑/↓] Move  [Space] QuickLook  [o/O] Open/Reveal  [t] Type  [T] Tree  [.] Hidden  [u/U] Update  [r] Rename  [d] Remove  [A] Scope  [q] Quit\n")
	} else {
		sb.WriteString(" [↑/↓] Move  [Space] QuickLook  [o/O] Open/Reveal  [t] Type  [T] Tree  [.] Hidden  [a/w] Add/Dir  [u/U] Update  [q] Quit\n")
	}

	fmt.Print(sb.String())
}

func (t *shelfTUI) renderFilterBar() string {
	var counts map[ItemType]int
	total := 0
	if t.Tab == tuiTabShelf {
		vis := t.visibleItems()
		counts = countItemsByType(vis)
		total = len(vis)
	} else {
		vis := t.visibleCandidates()
		counts = countCandidatesByType(vis)
		total = len(vis)
	}

	pill := func(label string, tf ItemType, count int) string {
		txt := fmt.Sprintf("[%s:%d]", label, count)
		if t.TypeFilter == tf {
			return ui.BoldGreen(txt)
		}
		return ui.Dim(txt)
	}

	modeTag := fmt.Sprintf("Flat (≤%d)", t.TreeThreshold)
	if t.isTreeMode() {
		modeTag = ui.Cyan(fmt.Sprintf("Tree (>%d, [e/c])", t.TreeThreshold))
	}
	hiddenTag := ui.Dim(".*:off")
	if t.ShowHidden {
		hiddenTag = ui.Yellow(".*:on")
	}

	return fmt.Sprintf("Filter: %s %s %s %s   View: %s   %s",
		pill("All", "", total),
		pill("md", TypeMD, counts[TypeMD]),
		pill("pdf", TypePDF, counts[TypePDF]),
		pill("site", TypeSite, counts[TypeSite]),
		modeTag,
		hiddenTag,
	)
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
	case '\r', '\n':
		return "enter", nil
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
			case 'C':
				return "right", nil
			case 'D':
				return "left", nil
			}
		}
		return "esc", nil
	default:
		return string(b), nil
	}
}
