package actions

import (
	"bytes"
	"fmt"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"time"
)

type hitboxKind int

const (
	hitTab hitboxKind = iota
	hitButton
	hitTaskBack
	hitTaskStop
	hitTaskRestart
	hitTaskClose
	hitQuit
)

type hitbox struct {
	x1, y1, x2, y2 int
	kind           hitboxKind
	idx            int
}

type inputEvent struct {
	key    string
	mouseX int
	mouseY int
	btn    int
	isMove bool
}

type tuiState struct {
	dir        string
	actions    []Action
	filtered   []int
	mgr        *Manager
	activeTab  int // 0 = Main Menu, >=1 = task index + 1
	selected   int // selected index within filtered
	filterMode bool
	filterText string
	scrollY    int
	follow     bool
	statusMsg    string
	hitboxes     []hitbox
	width        int
	height       int
	autoReturned map[int]time.Time
}

// RunTUI launches the interactive PM2-like clickable button dashboard.
func RunTUI(dir string) error {
	actions, err := Scan(dir)
	if err != nil {
		return err
	}

	savedStty, err := enterRawMode()
	if err != nil {
		return fmt.Errorf("failed to initialize terminal raw mode: %w", err)
	}
	defer exitRawMode(savedStty)

	// Alternate screen, hide cursor, enable SGR mouse reporting.
	fmt.Print("\x1b[?1049h\x1b[?25l\x1b[?1000h\x1b[?1006h")
	defer fmt.Print("\x1b[?1006l\x1b[?1000l\x1b[?25h\x1b[?1049l")

	mgr := NewManager()
	defer mgr.StopAll()

	w, h := getTermSize()
	st := &tuiState{
		dir:          dir,
		actions:      actions,
		mgr:          mgr,
		follow:       true,
		width:        w,
		height:       h,
		autoReturned: make(map[int]time.Time),
	}
	st.applyFilter()

	evCh := make(chan inputEvent, 32)
	go readInputLoop(evCh)

	ticker := time.NewTicker(400 * time.Millisecond)
	defer ticker.Stop()

	st.render()

	for {
		select {
		case ev, ok := <-evCh:
			if !ok {
				return nil
			}
			if st.handleEvent(ev) {
				return nil
			}
			st.width, st.height = getTermSize()
			st.render()
		case <-mgr.NotifyCh:
			st.checkAutoReturn()
			st.width, st.height = getTermSize()
			st.render()
		case <-ticker.C:
			nw, nh := getTermSize()
			if nw != st.width || nh != st.height || mgr.RunningCount() > 0 {
				st.width, st.height = nw, nh
				st.render()
			}
		}
	}
}

func (st *tuiState) checkAutoReturn() {
	if st.activeTab <= 0 {
		return
	}
	tasks := st.mgr.Tasks()
	if st.activeTab > len(tasks) {
		st.activeTab = 0
		return
	}
	t := tasks[st.activeTab-1]
	status, exitCode, started, _, _ := t.Snapshot()
	if status == StatusExited && exitCode == 0 {
		if st.autoReturned == nil {
			st.autoReturned = make(map[int]time.Time)
		}
		if !st.autoReturned[t.ID].Equal(started) {
			st.autoReturned[t.ID] = started
			tabNum := st.activeTab
			st.activeTab = 0
			st.statusMsg = fmt.Sprintf("✓ %s exited 0 (press %d or Tab to view log)", t.Action.Name, tabNum)
		}
	}
}

func (st *tuiState) applyFilter() {
	q := strings.ToLower(strings.TrimSpace(st.filterText))
	st.filtered = st.filtered[:0]
	for i, a := range st.actions {
		if q == "" ||
			strings.Contains(strings.ToLower(a.Name), q) ||
			strings.Contains(strings.ToLower(a.Command), q) ||
			strings.Contains(strings.ToLower(a.Source), q) {
			st.filtered = append(st.filtered, i)
		}
	}
	if st.selected >= len(st.filtered) {
		st.selected = len(st.filtered) - 1
	}
	if st.selected < 0 {
		st.selected = 0
	}
}

func (st *tuiState) launchAction(actionIdx int) {
	if actionIdx < 0 || actionIdx >= len(st.actions) {
		return
	}
	a := st.actions[actionIdx]
	task := st.mgr.Start(a)
	tasks := st.mgr.Tasks()
	for i, t := range tasks {
		if t.ID == task.ID {
			st.activeTab = i + 1
			st.follow = true
			st.scrollY = 0
			st.statusMsg = ""
			return
		}
	}
}

func (st *tuiState) handleEvent(ev inputEvent) (quit bool) {
	tasks := st.mgr.Tasks()
	if st.activeTab > len(tasks) {
		st.activeTab = 0
	}

	// Mouse handling
	if ev.key == "mouse" {
		if ev.btn == 64 { // wheel up
			if st.activeTab > 0 {
				st.follow = false
				st.scrollY -= 3
				if st.scrollY < 0 {
					st.scrollY = 0
				}
			}
			return false
		}
		if ev.btn == 65 { // wheel down
			if st.activeTab > 0 {
				st.scrollY += 3
			}
			return false
		}
		if ev.btn == 0 && !ev.isMove {
			for _, hb := range st.hitboxes {
				if ev.mouseX >= hb.x1 && ev.mouseX <= hb.x2 && ev.mouseY >= hb.y1 && ev.mouseY <= hb.y2 {
					switch hb.kind {
					case hitTab:
						st.activeTab = hb.idx
						st.follow = true
						st.scrollY = 0
					case hitButton:
						st.selected = hb.idx
						if hb.idx >= 0 && hb.idx < len(st.filtered) {
							st.launchAction(st.filtered[hb.idx])
						}
					case hitTaskBack:
						st.activeTab = 0
					case hitTaskStop:
						if st.activeTab > 0 && st.activeTab <= len(tasks) {
							st.mgr.Kill(tasks[st.activeTab-1].ID)
						}
					case hitTaskRestart:
						if st.activeTab > 0 && st.activeTab <= len(tasks) {
							act := tasks[st.activeTab-1].Action
							nt := st.mgr.Start(act)
							for i, t := range st.mgr.Tasks() {
								if t.ID == nt.ID {
									st.activeTab = i + 1
									st.follow = true
									break
								}
							}
						}
					case hitTaskClose:
						if st.activeTab > 0 && st.activeTab <= len(tasks) {
							t := tasks[st.activeTab-1]
							status, _, _, _, _ := t.Snapshot()
							if status == StatusRunning {
								st.mgr.Kill(t.ID)
							} else {
								st.removeTask(t.ID)
							}
						}
					case hitQuit:
						return true
					}
					return false
				}
			}
		}
		return false
	}

	// Global quit
	if ev.key == "ctrl+c" {
		return true
	}

	// Filter typing mode on Main Menu
	if st.activeTab == 0 && st.filterMode {
		switch ev.key {
		case "esc":
			st.filterMode = false
			st.filterText = ""
			st.applyFilter()
		case "enter":
			st.filterMode = false
		case "backspace":
			if len(st.filterText) > 0 {
				runes := []rune(st.filterText)
				st.filterText = string(runes[:len(runes)-1])
				st.applyFilter()
			}
		default:
			if len([]rune(ev.key)) == 1 {
				st.filterText += ev.key
				st.applyFilter()
			}
		}
		return false
	}

	// Tab cycling
	totalTabs := 1 + len(tasks)
	switch ev.key {
	case "tab":
		st.activeTab = (st.activeTab + 1) % totalTabs
		st.follow = true
		return false
	case "shift+tab":
		st.activeTab = (st.activeTab - 1 + totalTabs) % totalTabs
		st.follow = true
		return false
	case "q":
		return true
	}

	// Numeric tab jump 0..9
	if len(ev.key) == 1 && ev.key[0] >= '0' && ev.key[0] <= '9' {
		idx := int(ev.key[0] - '0')
		if idx < totalTabs {
			st.activeTab = idx
			st.follow = true
			return false
		}
	}

	if st.activeTab == 0 {
		switch ev.key {
		case "/":
			st.filterMode = true
		case "esc":
			if st.filterText != "" {
				st.filterText = ""
				st.applyFilter()
			}
		case "up", "k":
			st.moveSelection(0, -1)
		case "down", "j":
			st.moveSelection(0, 1)
		case "left", "h":
			st.moveSelection(-1, 0)
		case "right", "l":
			st.moveSelection(1, 0)
		case "enter", " ":
			if st.selected >= 0 && st.selected < len(st.filtered) {
				st.launchAction(st.filtered[st.selected])
			}
		case "r":
			if refreshed, err := Scan(st.dir); err == nil {
				st.actions = refreshed
				st.applyFilter()
				st.statusMsg = fmt.Sprintf("Rescanned: %d action(s)", len(st.actions))
			}
		case "c":
			removed := st.mgr.ClearFinished()
			st.statusMsg = fmt.Sprintf("Cleared %d finished tab(s)", removed)
		}
		return false
	}

	// Inside a Task Tab (st.activeTab >= 1)
	t := tasks[st.activeTab-1]
	switch ev.key {
	case "esc", "b":
		st.activeTab = 0
	case "k":
		if st.mgr.Kill(t.ID) {
			st.statusMsg = fmt.Sprintf("Sent SIGTERM to #%d", t.ID)
		}
	case "R":
		nt := st.mgr.Start(t.Action)
		for i, item := range st.mgr.Tasks() {
			if item.ID == nt.ID {
				st.activeTab = i + 1
				st.follow = true
				break
			}
		}
	case "x":
		status, _, _, _, _ := t.Snapshot()
		if status != StatusRunning {
			st.removeTask(t.ID)
		}
	case "up":
		st.follow = false
		if st.scrollY > 0 {
			st.scrollY--
		}
	case "down":
		st.follow = false
		st.scrollY++
	case "pgup":
		st.follow = false
		st.scrollY -= 10
		if st.scrollY < 0 {
			st.scrollY = 0
		}
	case "pgdn":
		st.follow = false
		st.scrollY += 10
	case "G":
		st.follow = true
	}
	return false
}

func (st *tuiState) removeTask(id int) {
	st.mgr.mu.Lock()
	var kept []*Task
	for _, t := range st.mgr.tasks {
		if t.ID != id {
			kept = append(kept, t)
		}
	}
	st.mgr.tasks = kept
	st.mgr.mu.Unlock()
	if st.activeTab > len(kept) {
		st.activeTab = 0
	}
}

func (st *tuiState) moveSelection(dx, dy int) {
	if len(st.filtered) == 0 {
		return
	}
	var btns []hitbox
	curIdx := -1
	for _, hb := range st.hitboxes {
		if hb.kind == hitButton {
			if hb.idx == st.selected {
				curIdx = len(btns)
			}
			btns = append(btns, hb)
		}
	}
	if curIdx < 0 {
		// Fallback to linear movement if hitboxes haven't been rendered yet.
		if dx+dy < 0 && st.selected > 0 {
			st.selected--
		} else if dx+dy > 0 && st.selected < len(st.filtered)-1 {
			st.selected++
		}
		return
	}

	cur := btns[curIdx]
	if dx != 0 {
		best := -1
		for i, b := range btns {
			if b.y1 != cur.y1 {
				continue
			}
			if dx < 0 && b.x1 < cur.x1 {
				if best == -1 || b.x1 > btns[best].x1 {
					best = i
				}
			} else if dx > 0 && b.x1 > cur.x1 {
				if best == -1 || b.x1 < btns[best].x1 {
					best = i
				}
			}
		}
		if best >= 0 {
			st.selected = btns[best].idx
			return
		}
		// Wrap to adjacent linear item when at row edge
		if dx < 0 && st.selected > 0 {
			st.selected--
		} else if dx > 0 && st.selected < len(st.filtered)-1 {
			st.selected++
		}
		return
	}

	// Vertical movement: find nearest row above (dy < 0) or below (dy > 0)
	targetY := -1
	for _, b := range btns {
		if dy < 0 && b.y1 < cur.y1 {
			if targetY == -1 || b.y1 > targetY {
				targetY = b.y1
			}
		} else if dy > 0 && b.y1 > cur.y1 {
			if targetY == -1 || b.y1 < targetY {
				targetY = b.y1
			}
		}
	}
	if targetY == -1 {
		return
	}

	best := -1
	bestDist := 1 << 30
	for i, b := range btns {
		if b.y1 != targetY {
			continue
		}
		dist := b.x1 - cur.x1
		if dist < 0 {
			dist = -dist
		}
		if dist < bestDist {
			bestDist = dist
			best = i
		}
	}
	if best >= 0 {
		st.selected = btns[best].idx
	}
}

func (st *tuiState) render() {
	var buf bytes.Buffer
	st.hitboxes = st.hitboxes[:0]
	w := st.width
	if w < 40 {
		w = 40
	}
	h := st.height
	if h < 12 {
		h = 12
	}

	buf.WriteString("\x1b[H") // move cursor to (1,1)

	// Row 1: Header with clickable [x Quit] button on the top-right
	// Keep 1-column margin (w-1) so VT100 pending-wrap + "\x1b[K" never erases the final ']'.
	usableW := w - 1
	title := fmt.Sprintf("am actions  (%s)", st.dir)
	running := st.mgr.RunningCount()
	runInfo := fmt.Sprintf("Running: %d  ", running)
	quitBtn := "[x Quit]"
	rightWidth := len([]rune(runInfo)) + len([]rune(quitBtn))
	maxTitle := usableW - rightWidth - 1
	if maxTitle < 10 {
		maxTitle = 10
	}
	shownTitle := truncateRunes(title, maxTitle)
	pad := usableW - len([]rune(shownTitle)) - rightWidth
	if pad < 1 {
		pad = 1
	}
	quitX1 := len([]rune(shownTitle)) + pad + len([]rune(runInfo)) + 1
	st.hitboxes = append(st.hitboxes, hitbox{
		x1: quitX1, y1: 1, x2: quitX1 + len([]rune(quitBtn)) - 1, y2: 1,
		kind: hitQuit,
	})
	buf.WriteString("\x1b[1;36m" + shownTitle + strings.Repeat(" ", pad) + "\x1b[0;32m" + runInfo + "\x1b[1;31m" + quitBtn + "\x1b[0m\x1b[K\r\n")

	// Row 2: Tab Bar (clickable)
	tasks := st.mgr.Tasks()
	curX := 1
	writeTab := func(tabIdx int, label string, active bool, color string) {
		visLen := len([]rune(label)) + 2
		if curX+visLen > w {
			return
		}
		st.hitboxes = append(st.hitboxes, hitbox{
			x1: curX, y1: 2, x2: curX + visLen - 1, y2: 2,
			kind: hitTab, idx: tabIdx,
		})
		if active {
			buf.WriteString("\x1b[7;1m " + label + " \x1b[0m ")
		} else {
			buf.WriteString(color + "[" + label + "]\x1b[0m ")
		}
		curX += visLen + 1
	}

	writeTab(0, "0:Actions", st.activeTab == 0, "\x1b[36m")
	for i, t := range tasks {
		status, exitCode, _, _, _ := t.Snapshot()
		icon := "●"
		col := "\x1b[32m"
		if status == StatusExited {
			if exitCode == 0 {
				icon = "✓"
				col = "\x1b[90m"
			} else {
				icon = "✗"
				col = "\x1b[31m"
			}
		}
		lbl := fmt.Sprintf("%d:%s %s", i+1, icon, truncateRunes(t.Action.Name, 14))
		writeTab(i+1, lbl, st.activeTab == i+1, col)
	}
	buf.WriteString("\x1b[K\r\n")
	buf.WriteString("\x1b[90m" + strings.Repeat("─", w) + "\x1b[0m\x1b[K\r\n")

	row := 4
	maxBodyRow := h - 2

	if st.activeTab == 0 {
		row = st.renderMainMenu(&buf, w, row, maxBodyRow)
	} else if st.activeTab-1 < len(tasks) {
		row = st.renderTaskView(&buf, tasks[st.activeTab-1], w, row, maxBodyRow)
	}

	for row <= maxBodyRow {
		buf.WriteString("\x1b[K\r\n")
		row++
	}

	// Footer
	buf.WriteString("\x1b[90m" + strings.Repeat("─", w) + "\x1b[0m\x1b[K\r\n")
	var footer string
	if st.activeTab == 0 {
		if st.filterMode {
			footer = fmt.Sprintf("Filter: %s_   (Enter: apply | Esc: clear)", st.filterText)
		} else {
			footer = "Click button or Enter: Run | Tab/0-9: Switch view | /: Filter | r: Rescan | c: Clear done | q: Quit"
			if st.statusMsg != "" {
				footer = st.statusMsg + "  |  " + footer
			}
		}
	} else {
		footer = "Esc/b: Back to Buttons | Tab/0-9: Switch Tab | ↑/↓/PgUp/PgDn: Scroll | k: Stop | R: Restart | x: Close | q: Quit"
	}
	buf.WriteString("\x1b[90m" + truncateRunes(footer, w) + "\x1b[0m\x1b[K")

	fmt.Print(buf.String())
}

func (st *tuiState) renderMainMenu(buf *bytes.Buffer, w, startRow, maxRow int) int {
	row := startRow
	if st.filterText != "" || st.filterMode {
		buf.WriteString(fmt.Sprintf("\x1b[33m🔍 Filter:\x1b[0m %s\x1b[K\r\n", st.filterText))
		row++
	}

	if len(st.filtered) == 0 {
		buf.WriteString("  No matching actions found in this workspace.\x1b[K\r\n")
		return row + 1
	}

	// Group filtered indices by Source while preserving scan order (VS Code first).
	var groupOrder []string
	grouped := make(map[string][]int)
	for fIdx, actIdx := range st.filtered {
		src := st.actions[actIdx].Source
		if _, ok := grouped[src]; !ok {
			groupOrder = append(groupOrder, src)
		}
		grouped[src] = append(grouped[src], fIdx)
	}

	btnWidth := 26
	cols := (w - 2) / (btnWidth + 2)
	if cols < 1 {
		cols = 1
	}
	if w < btnWidth+2 {
		btnWidth = w - 2
	}

	tasks := st.mgr.Tasks()
	runningCmds := make(map[string]bool)
	for _, t := range tasks {
		s, _, _, _, _ := t.Snapshot()
		if s == StatusRunning {
			runningCmds[normalizeCmd(t.Action.Command)] = true
		}
	}

	for _, src := range groupOrder {
		if row > maxRow {
			break
		}
		buf.WriteString(fmt.Sprintf("\x1b[1;34m▸ %s\x1b[0m\x1b[K\r\n", src))
		row++

		items := grouped[src]
		for i := 0; i < len(items); i += cols {
			if row > maxRow {
				break
			}
			curX := 3
			buf.WriteString("  ")
			for c := 0; c < cols && i+c < len(items); c++ {
				fIdx := items[i+c]
				act := st.actions[st.filtered[fIdx]]
				isSel := fIdx == st.selected
				isRun := runningCmds[normalizeCmd(act.Command)]

				prefix := "▶ "
				if isRun {
					prefix = "● "
				}
				label := truncateRunes(prefix+act.Name, btnWidth-2)
				pad := btnWidth - 2 - len([]rune(label))
				if pad < 0 {
					pad = 0
				}
				cell := "[" + label + strings.Repeat(" ", pad) + "]"

				st.hitboxes = append(st.hitboxes, hitbox{
					x1: curX, y1: row, x2: curX + btnWidth - 1, y2: row,
					kind: hitButton, idx: fIdx,
				})

				if isSel {
					buf.WriteString("\x1b[7;1;36m" + cell + "\x1b[0m  ")
				} else if isRun {
					buf.WriteString("\x1b[32m" + cell + "\x1b[0m  ")
				} else {
					buf.WriteString(cell + "  ")
				}
				curX += btnWidth + 2
			}
			buf.WriteString("\x1b[K\r\n")
			row++
		}
	}

	// Show command preview for currently selected button
	if row <= maxRow && st.selected >= 0 && st.selected < len(st.filtered) {
		sel := st.actions[st.filtered[st.selected]]
		buf.WriteString("\x1b[K\r\n")
		row++
		if row <= maxRow {
			preview := fmt.Sprintf("  Command: %s", sel.Command)
			buf.WriteString("\x1b[90m" + truncateRunes(preview, w) + "\x1b[0m\x1b[K\r\n")
			row++
		}
	}
	return row
}

func (st *tuiState) renderTaskView(buf *bytes.Buffer, t *Task, w, startRow, maxRow int) int {
	row := startRow
	status, exitCode, started, ended, lines := t.Snapshot()

	dur := time.Since(started).Round(time.Second)
	statusStr := "\x1b[32m● RUNNING\x1b[0m"
	if status == StatusExited {
		dur = ended.Sub(started).Round(time.Millisecond)
		if exitCode == 0 {
			statusStr = "\x1b[32m✓ EXIT 0\x1b[0m"
		} else {
			statusStr = fmt.Sprintf("\x1b[31m✗ EXIT %d\x1b[0m", exitCode)
		}
	}

	// Toolbar line (clickable)
	backBtn := "[← Menu]"
	stopBtn := "[■ Stop]"
	restartBtn := "[↻ Restart]"
	closeBtn := "[✕ Close]"

	curX := 2
	buf.WriteString(" ")
	addToolBtn := func(lbl string, kind hitboxKind, style string) {
		l := len([]rune(lbl))
		st.hitboxes = append(st.hitboxes, hitbox{
			x1: curX, y1: row, x2: curX + l - 1, y2: row,
			kind: kind,
		})
		buf.WriteString(style + lbl + "\x1b[0m ")
		curX += l + 1
	}

	addToolBtn(backBtn, hitTaskBack, "\x1b[36m")
	if status == StatusRunning {
		addToolBtn(stopBtn, hitTaskStop, "\x1b[31m")
	} else {
		addToolBtn(restartBtn, hitTaskRestart, "\x1b[33m")
		addToolBtn(closeBtn, hitTaskClose, "\x1b[90m")
	}
	info := fmt.Sprintf(" %s (%s)  %s", statusStr, dur, truncateRunes(t.Action.Command, w-curX-20))
	buf.WriteString(info + "\x1b[K\r\n")
	row++

	buf.WriteString("\x1b[90m" + strings.Repeat("─", w) + "\x1b[0m\x1b[K\r\n")
	row++

	viewHeight := maxRow - row + 1
	if viewHeight < 1 {
		return row
	}

	maxScroll := len(lines) - viewHeight
	if maxScroll < 0 {
		maxScroll = 0
	}
	if st.follow {
		st.scrollY = maxScroll
	} else if st.scrollY > maxScroll {
		st.scrollY = maxScroll
	}
	if st.scrollY < 0 {
		st.scrollY = 0
	}

	end := st.scrollY + viewHeight
	if end > len(lines) {
		end = len(lines)
	}
	for _, line := range lines[st.scrollY:end] {
		buf.WriteString(truncateRunes(line, w) + "\x1b[K\r\n")
		row++
	}
	return row
}

func truncateRunes(s string, max int) string {
	if max <= 0 {
		return ""
	}
	r := []rune(s)
	if len(r) <= max {
		return s
	}
	if max <= 1 {
		return string(r[:max])
	}
	return string(r[:max-1]) + "…"
}

func enterRawMode() (string, error) {
	cmdGet := exec.Command("stty", "-g")
	cmdGet.Stdin = os.Stdin
	saved, err := cmdGet.Output()
	if err != nil {
		return "", err
	}
	cmdSet := exec.Command("stty", "cbreak", "-echo", "-isig")
	cmdSet.Stdin = os.Stdin
	if err := cmdSet.Run(); err != nil {
		return "", err
	}
	return strings.TrimSpace(string(saved)), nil
}

func exitRawMode(saved string) {
	if saved == "" {
		return
	}
	cmd := exec.Command("stty", saved)
	cmd.Stdin = os.Stdin
	_ = cmd.Run()
}

func getTermSize() (int, int) {
	cmd := exec.Command("stty", "size")
	cmd.Stdin = os.Stdin
	out, err := cmd.Output()
	if err != nil {
		return 100, 30
	}
	fields := strings.Fields(string(out))
	if len(fields) != 2 {
		return 100, 30
	}
	h, err1 := strconv.Atoi(fields[0])
	w, err2 := strconv.Atoi(fields[1])
	if err1 != nil || err2 != nil || w <= 0 || h <= 0 {
		return 100, 30
	}
	return w, h
}

func readInputLoop(ch chan<- inputEvent) {
	defer close(ch)
	buf := make([]byte, 256)
	for {
		n, err := os.Stdin.Read(buf)
		if err != nil || n == 0 {
			return
		}
		data := buf[:n]
		for len(data) > 0 {
			ev, consumed := parseInputSeq(data)
			ch <- ev
			data = data[consumed:]
		}
	}
}

func parseInputSeq(b []byte) (inputEvent, int) {
	if b[0] == 0x03 {
		return inputEvent{key: "ctrl+c"}, 1
	}
	if b[0] == '\t' {
		return inputEvent{key: "tab"}, 1
	}
	if b[0] == '\r' || b[0] == '\n' {
		return inputEvent{key: "enter"}, 1
	}
	if b[0] == 0x7f || b[0] == 0x08 {
		return inputEvent{key: "backspace"}, 1
	}
	if b[0] == 0x1b {
		if len(b) == 1 {
			return inputEvent{key: "esc"}, 1
		}
		if b[1] == '[' {
			// SGR mouse: \x1b[<btn;x;yM or m
			if len(b) > 3 && b[2] == '<' {
				for i := 3; i < len(b); i++ {
					if b[i] == 'M' || b[i] == 'm' {
						parts := strings.Split(string(b[3:i]), ";")
						if len(parts) == 3 {
							btn, _ := strconv.Atoi(parts[0])
							x, _ := strconv.Atoi(parts[1])
							y, _ := strconv.Atoi(parts[2])
							return inputEvent{
								key:    "mouse",
								btn:    btn,
								mouseX: x,
								mouseY: y,
								isMove: b[i] == 'm' || (btn&32) != 0,
							}, i + 1
						}
						return inputEvent{key: ""}, i + 1
					}
				}
			}
			switch {
			case len(b) >= 3 && b[2] == 'A':
				return inputEvent{key: "up"}, 3
			case len(b) >= 3 && b[2] == 'B':
				return inputEvent{key: "down"}, 3
			case len(b) >= 3 && b[2] == 'C':
				return inputEvent{key: "right"}, 3
			case len(b) >= 3 && b[2] == 'D':
				return inputEvent{key: "left"}, 3
			case len(b) >= 3 && b[2] == 'Z':
				return inputEvent{key: "shift+tab"}, 3
			case len(b) >= 4 && b[2] == '5' && b[3] == '~':
				return inputEvent{key: "pgup"}, 4
			case len(b) >= 4 && b[2] == '6' && b[3] == '~':
				return inputEvent{key: "pgdn"}, 4
			}
		}
		return inputEvent{key: "esc"}, 1
	}
	return inputEvent{key: string(b[:1])}, 1
}
