package session

import (
	"bufio"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"os/signal"
	"strconv"
	"strings"
	"syscall"

	"agents_management/internal/ui"
)

// 屏幕视图状态
const (
	screenSessions = 0 // 会话列表选择视图
	screenMatches  = 1 // 所选会话内的关键词命中清单
	screenInspect  = 2 // 详细线索展开视图 (完整内容 + 上下文线索)
)

// TurnInfo 记录会话中单个轮次/步骤的结构化或文本信息
type TurnInfo struct {
	Index      int      `json:"index"`
	LineNum    int      `json:"line_num,omitempty"`
	Type       string   `json:"type,omitempty"`
	Source     string   `json:"source,omitempty"`
	Timestamp  string   `json:"timestamp,omitempty"`
	Content    string   `json:"content"`
	Thinking   string   `json:"thinking,omitempty"`
	ToolCalls  []string `json:"tool_calls,omitempty"`
	HasMatch   bool     `json:"has_match"`
	MatchCount int      `json:"match_count"`
}

// TUIModel 保存交互模式下的运行时状态
type TUIModel struct {
	Keyword         string
	Report          GrepReport
	TargetDir       string
	AllDirs         bool
	CurrentScreen   int
	SelectedSession int
	SelectedMatch   int
	ContextRadius   int // 上下文线索半径 (默认 3 轮)
	ScrollOffset    int // 视口滚动偏移量
	CachedTurns     map[string][]TurnInfo
	CodexFileIndex  map[string]string
	TermRows        int
	TermCols        int
}

// RunTUI 启动交互式 TUI 模式
func RunTUI(report GrepReport, opts GrepOptions) error {
	fi, err := os.Stdin.Stat()
	if err != nil || (fi.Mode()&os.ModeCharDevice) == 0 {
		return fmt.Errorf("interactive TUI requires an interactive terminal (stdin must be a TTY)")
	}

	model := &TUIModel{
		Keyword:         report.Keyword,
		Report:          report,
		TargetDir:       report.TargetDir,
		AllDirs:         report.AllDirs,
		CurrentScreen:   screenSessions,
		ContextRadius:   3,
		CachedTurns:     make(map[string][]TurnInfo),
		SelectedSession: 0,
		SelectedMatch:   0,
	}

	// 开启终端非规范模式与备用屏幕
	tc, err := setupTerminal()
	if err != nil {
		return err
	}
	defer tc.restore()

	sigChan := make(chan os.Signal, 1)
	signal.Notify(sigChan, os.Interrupt, syscall.SIGTERM)
	defer signal.Stop(sigChan)

	// 监听中断退出
	done := make(chan struct{})
	go func() {
		select {
		case <-sigChan:
			tc.restore()
			os.Exit(0)
		case <-done:
		}
	}()
	defer close(done)

	// 若在 grep 模式下且仅有 1 个匹配会话，直接进入 matches 或 inspect 界面方便查看
	if len(model.Report.Matches) == 1 {
		if len(model.Report.Matches[0].Matches) > 0 {
			model.CurrentScreen = screenMatches
		}
	}

	for {
		model.TermRows, model.TermCols = getTerminalSize()
		renderFrame(model)

		key := readKeyEvent()
		switch key.Type {
		case keyCtrlC:
			return nil

		case keyChar:
			switch key.Ch {
			case 'q', 'Q':
				if model.CurrentScreen == screenInspect {
					model.CurrentScreen = screenMatches
					model.ScrollOffset = 0
				} else if model.CurrentScreen == screenMatches && len(model.Report.Matches) > 1 {
					model.CurrentScreen = screenSessions
					model.ScrollOffset = 0
				} else {
					return nil
				}
			case 'e', 'E', '+': // 展开更多上下线索
				if model.CurrentScreen == screenInspect {
					if model.ContextRadius < 25 {
						model.ContextRadius += 3
					}
				}
			case '-', '_': // 收缩上下线索
				if model.CurrentScreen == screenInspect {
					if model.ContextRadius > 1 {
						model.ContextRadius -= 2
					}
				}
			case 'n', 'N': // 下一个命中线索
				if model.CurrentScreen == screenInspect {
					model.jumpMatch(1)
				}
			case 'p', 'P': // 上一个命中线索
				if model.CurrentScreen == screenInspect {
					model.jumpMatch(-1)
				}
			case 'b', 'B', 'h', 'H': // 返回上一级
				if model.CurrentScreen == screenInspect {
					model.CurrentScreen = screenMatches
					model.ScrollOffset = 0
				} else if model.CurrentScreen == screenMatches {
					model.CurrentScreen = screenSessions
					model.ScrollOffset = 0
				}
			case 'j', 'J':
				model.moveSelection(1)
			case 'k', 'K':
				model.moveSelection(-1)
			case 'r', 'R': // 直接恢复当前选中的 session
				if len(model.Report.Matches) > 0 && model.SelectedSession < len(model.Report.Matches) {
					s := model.Report.Matches[model.SelectedSession]
					bin, binArgs, err := BuildResumeArgs(s.Product, s.ID, opts.TargetDir)
					if err == nil {
						tc.restore()
						cmd := exec.Command(bin, binArgs[1:]...)
						cmd.Stdin = os.Stdin
						cmd.Stdout = os.Stdout
						cmd.Stderr = os.Stderr
						return cmd.Run()
					}
				}
			}

		case keyUp:
			model.moveSelection(-1)
		case keyDown:
			model.moveSelection(1)
		case keyLeft:
			if model.CurrentScreen == screenInspect {
				model.CurrentScreen = screenMatches
				model.ScrollOffset = 0
			} else if model.CurrentScreen == screenMatches {
				model.CurrentScreen = screenSessions
				model.ScrollOffset = 0
			}
		case keyRight, keyEnter:
			if model.CurrentScreen == screenSessions {
				if len(model.Report.Matches) > 0 {
					model.CurrentScreen = screenMatches
					model.SelectedMatch = 0
					model.ScrollOffset = 0
				}
			} else if model.CurrentScreen == screenMatches {
				model.CurrentScreen = screenInspect
				model.ScrollOffset = 0
			}
		case keyEsc:
			if model.CurrentScreen == screenInspect {
				model.CurrentScreen = screenMatches
				model.ScrollOffset = 0
			} else if model.CurrentScreen == screenMatches && len(model.Report.Matches) > 1 {
				model.CurrentScreen = screenSessions
				model.ScrollOffset = 0
			} else {
				return nil
			}
		}
	}
}

func (m *TUIModel) moveSelection(delta int) {
	switch m.CurrentScreen {
	case screenSessions:
		if len(m.Report.Matches) == 0 {
			return
		}
		m.SelectedSession += delta
		if m.SelectedSession < 0 {
			m.SelectedSession = 0
		}
		if m.SelectedSession >= len(m.Report.Matches) {
			m.SelectedSession = len(m.Report.Matches) - 1
		}
		m.SelectedMatch = 0

	case screenMatches:
		if m.SelectedSession >= len(m.Report.Matches) {
			return
		}
		curr := m.Report.Matches[m.SelectedSession]
		count := len(curr.Matches)
		if count == 0 {
			return
		}
		m.SelectedMatch += delta
		if m.SelectedMatch < 0 {
			m.SelectedMatch = 0
		}
		if m.SelectedMatch >= count {
			m.SelectedMatch = count - 1
		}

	case screenInspect:
		m.ScrollOffset += delta * 2
		if m.ScrollOffset < 0 {
			m.ScrollOffset = 0
		}
	}
}

func (m *TUIModel) jumpMatch(step int) {
	if m.SelectedSession >= len(m.Report.Matches) {
		return
	}
	curr := m.Report.Matches[m.SelectedSession]
	if len(curr.Matches) <= 1 {
		return
	}
	m.SelectedMatch += step
	if m.SelectedMatch < 0 {
		m.SelectedMatch = len(curr.Matches) - 1
	}
	if m.SelectedMatch >= len(curr.Matches) {
		m.SelectedMatch = 0
	}
	m.ScrollOffset = 0
}

func renderFrame(m *TUIModel) {
	var sb strings.Builder
	// 清屏并回到左上角
	sb.WriteString("\033[H\033[2J")

	width := m.TermCols
	if width <= 0 {
		width = 80
	}
	div := strings.Repeat("─", width)
	doubleDiv := strings.Repeat("═", width)

	// 顶部通用 Header
	sb.WriteString(doubleDiv + "\n")
	modeStr := "Browse Mode"
	if m.Keyword != "" {
		modeStr = fmt.Sprintf("Grep: %q", m.Keyword)
	}
	sb.WriteString(fmt.Sprintf(" ⚡ Agents Management · Interactive Session Explorer [%s]\n", ui.BoldYellow(modeStr)))
	sb.WriteString(doubleDiv + "\n")

	switch m.CurrentScreen {
	case screenSessions:
		renderSessionsScreen(&sb, m, width, div)
	case screenMatches:
		renderMatchesScreen(&sb, m, width, div)
	case screenInspect:
		renderInspectScreen(&sb, m, width, div)
	}

	fmt.Print(sb.String())
}

func renderSessionsScreen(sb *strings.Builder, m *TUIModel, width int, div string) {
	sb.WriteString(fmt.Sprintf(" 📁 Scope: %s (Total: %d sessions, %d matches)\n",
		m.TargetDir, len(m.Report.Matches), m.Report.TotalMatches))
	sb.WriteString(div + "\n")

	if len(m.Report.Matches) == 0 {
		sb.WriteString("\n  ℹ️  No matching Agent sessions found.\n")
		sb.WriteString("  👉 Press [q] or [Esc] to exit.\n\n")
		return
	}

	maxDisplay := m.TermRows - 10
	if maxDisplay < 3 {
		maxDisplay = 3
	}

	start := 0
	if m.SelectedSession >= maxDisplay {
		start = m.SelectedSession - maxDisplay + 1
	}
	end := start + maxDisplay
	if end > len(m.Report.Matches) {
		end = len(m.Report.Matches)
	}

	for i := start; i < end; i++ {
		s := m.Report.Matches[i]
		cursor := "  "
		if i == m.SelectedSession {
			cursor = "👉"
		}

		icon := "🤖"
		switch strings.ToLower(s.Product) {
		case "antigravity":
			icon = "🪐"
		case "codex":
			icon = "⚡"
		case "devin":
			icon = "🦉"
		}

		title := s.Title
		if title == "" {
			title = "(Untitled Session)"
		}

		var line string
		if m.Report.Keyword != "" {
			line = fmt.Sprintf("%s %s [%-11s] %-36s  ⚡ %s match(es)  🕒 %s",
				cursor, icon, s.Product, title, ui.BoldGreen(strconv.Itoa(s.TotalCount)), s.TimeStr)
		} else {
			line = fmt.Sprintf("%s %s [%-11s] %-42s  🕒 %s",
				cursor, icon, s.Product, title, s.TimeStr)
		}

		if i == m.SelectedSession {
			sb.WriteString(ui.BoldCyan(line) + "\n")
		} else {
			sb.WriteString(line + "\n")
		}
	}

	sb.WriteString(div + "\n")
	// 底部操作快捷键栏
	if m.Report.Keyword != "" {
		sb.WriteString(" [↑/↓, j/k] Select Session   [r] Resume   [Enter] View Matches   [q] Quit\n")
	} else {
		sb.WriteString(" [↑/↓, j/k] Select Session   [r] Resume   [Enter] Inspect   [q] Quit\n")
	}
}

func renderMatchesScreen(sb *strings.Builder, m *TUIModel, width int, div string) {
	if m.SelectedSession >= len(m.Report.Matches) {
		return
	}
	s := m.Report.Matches[m.SelectedSession]

	sb.WriteString(fmt.Sprintf(" 🪐 Session: %s  (ID: %s · Matches: %d)\n",
		ui.Bold(s.Title), s.ID, s.TotalCount))
	if s.File != "" {
		home, _ := os.UserHomeDir()
		sb.WriteString(fmt.Sprintf(" 📄 File:    %s\n", compactPath(s.File, home)))
	}
	sb.WriteString(div + "\n")

	if len(s.Matches) == 0 {
		if s.TitleMatch {
			sb.WriteString("  📌 Keyword matched session Title directly!\n")
		} else {
			sb.WriteString("  ℹ️  No text snippet matches recorded for this session.\n")
		}
		sb.WriteString("  👉 Press [Enter] to inspect full conversation, or [b] to go back.\n\n")
		sb.WriteString(div + "\n")
		sb.WriteString(" [Enter] Inspect Session   [b/Esc] Back to Sessions   [q] Quit\n")
		return
	}

	maxDisplay := m.TermRows - 11
	if maxDisplay < 3 {
		maxDisplay = 3
	}

	start := 0
	if m.SelectedMatch >= maxDisplay {
		start = m.SelectedMatch - maxDisplay + 1
	}
	end := start + maxDisplay
	if end > len(s.Matches) {
		end = len(s.Matches)
	}

	for i := start; i < end; i++ {
		match := s.Matches[i]
		cursor := "  "
		if i == m.SelectedMatch {
			cursor = "👉"
		}

		highlighted := highlightKeyword(match.Snippet, m.Keyword)
		linePrefix := fmt.Sprintf("%s [Line %-4d] ", cursor, match.LineNum)

		if i == m.SelectedMatch {
			sb.WriteString(ui.BoldCyan(linePrefix) + highlighted + "\n")
		} else {
			sb.WriteString(ui.Gray(linePrefix) + highlighted + "\n")
		}
	}

	sb.WriteString(div + "\n")
	sb.WriteString(" [↑/↓, j/k] Select Match   [Enter] Inspect Full Turn & Expand Clues   [b/Esc] Back   [q] Quit\n")
}

func renderInspectScreen(sb *strings.Builder, m *TUIModel, width int, div string) {
	if m.SelectedSession >= len(m.Report.Matches) {
		return
	}
	s := m.Report.Matches[m.SelectedSession]

	// 加载会话结构化 turns 记录
	turns := m.getOrLoadTurns(s)

	targetLine := -1
	if len(s.Matches) > 0 && m.SelectedMatch < len(s.Matches) {
		targetLine = s.Matches[m.SelectedMatch].LineNum
	}

	// 找到匹配行在 turns 中的对应索引
	matchTurnIdx := 0
	if targetLine > 0 {
		for idx, t := range turns {
			if t.LineNum == targetLine {
				matchTurnIdx = idx
				break
			}
		}
	}

	totalMatchesInSession := len(s.Matches)
	currMatchNum := m.SelectedMatch + 1

	sb.WriteString(fmt.Sprintf(" 🔍 Session: %s  (Match %d/%d · Target Line: %d)\n",
		ui.Bold(s.Title), currMatchNum, totalMatchesInSession, targetLine))
	sb.WriteString(fmt.Sprintf(" 🧵 Context Clues: ±%s turns  |  [e] Expand Clues (+3)  [-] Shrink  [n/p] Next/Prev Match\n",
		ui.BoldYellow(strconv.Itoa(m.ContextRadius))))
	sb.WriteString(div + "\n")

	if len(turns) == 0 {
		sb.WriteString("  ℹ️  No turns could be parsed from session file.\n\n")
		sb.WriteString(div + "\n")
		sb.WriteString(" [b/Esc] Back to Matches   [q] Quit\n")
		return
	}

	startTurn := matchTurnIdx - m.ContextRadius
	if startTurn < 0 {
		startTurn = 0
	}
	endTurn := matchTurnIdx + m.ContextRadius + 1
	if endTurn > len(turns) {
		endTurn = len(turns)
	}

	// 组织多轮内容并计算滚动
	var lines []string
	for idx := startTurn; idx < endTurn; idx++ {
		t := turns[idx]
		isMatchTurn := (idx == matchTurnIdx)

		header := formatTurnHeader(idx, t, isMatchTurn, width)
		lines = append(lines, header)

		// 格式化展示 turn 内容
		contentLines := formatTurnContent(t, m.Keyword, isMatchTurn)
		lines = append(lines, contentLines...)
		lines = append(lines, "")
	}

	// 视口展示
	visibleHeight := m.TermRows - 11
	if visibleHeight < 5 {
		visibleHeight = 5
	}

	if m.ScrollOffset > len(lines)-visibleHeight {
		m.ScrollOffset = len(lines) - visibleHeight
	}
	if m.ScrollOffset < 0 {
		m.ScrollOffset = 0
	}

	dispEnd := m.ScrollOffset + visibleHeight
	if dispEnd > len(lines) {
		dispEnd = len(lines)
	}

	for i := m.ScrollOffset; i < dispEnd; i++ {
		sb.WriteString(lines[i] + "\n")
	}

	sb.WriteString(div + "\n")
	sb.WriteString(" [↑/↓, j/k] Scroll   [e] Expand Clues   [-] Shrink Clues   [n/p] Next/Prev Match   [b/Esc] Back   [q] Quit\n")
}

func (m *TUIModel) getOrLoadTurns(s SessionMatch) []TurnInfo {
	if cached, ok := m.CachedTurns[s.ID]; ok {
		return cached
	}

	home, _ := os.UserHomeDir()
	var targetFile string
	if s.File != "" {
		targetFile = s.File
	} else {
		if strings.Contains(strings.ToLower(s.Product), "codex") && m.CodexFileIndex == nil {
			m.CodexFileIndex = buildCodexRolloutIndex(home)
		}
		files := findSessionFiles(home, RawSession{
			Product: s.Product,
			ID:      s.ID,
		}, m.CodexFileIndex)
		if len(files) > 0 {
			targetFile = files[0]
		}
	}

	if targetFile == "" {
		return nil
	}

	turns := parseTranscriptTurns(targetFile, s.Product, m.Keyword)
	m.CachedTurns[s.ID] = turns
	return turns
}

func parseTranscriptTurns(fpath, product, keyword string) []TurnInfo {
	f, err := os.Open(fpath)
	if err != nil {
		return nil
	}
	defer f.Close()

	var turns []TurnInfo
	scanner := bufio.NewScanner(f)
	buf := make([]byte, 1024*1024)
	scanner.Buffer(buf, 10*1024*1024)

	lineNum := 0
	kwLower := strings.ToLower(keyword)

	// 特殊处理 Devin ATIF JSON 单文件
	if strings.HasSuffix(fpath, ".json") && strings.Contains(strings.ToLower(product), "devin") {
		data, err := os.ReadFile(fpath)
		if err == nil {
			var devinDoc struct {
				Steps []struct {
					StepID    any    `json:"step_id"`
					Timestamp string `json:"timestamp"`
					Source    string `json:"source"`
					Message   string `json:"message"`
				} `json:"steps"`
			}
			if err := json.Unmarshal(data, &devinDoc); err == nil && len(devinDoc.Steps) > 0 {
				for idx, step := range devinDoc.Steps {
					t := TurnInfo{
						Index:     idx,
						LineNum:   idx + 1,
						Source:    step.Source,
						Type:      "STEP",
						Timestamp: step.Timestamp,
						Content:   step.Message,
					}
					if kwLower != "" && strings.Contains(strings.ToLower(t.Content), kwLower) {
						t.HasMatch = true
					}
					turns = append(turns, t)
				}
				return turns
			}
		}
	}

	// 针对 JSONL 按行流式解析 (Antigravity & Codex)
	for scanner.Scan() {
		lineNum++
		line := strings.TrimSpace(scanner.Text())
		if line == "" {
			continue
		}

		var genericMap map[string]any
		if err := json.Unmarshal([]byte(line), &genericMap); err == nil {
			t := TurnInfo{
				Index:   len(turns),
				LineNum: lineNum,
			}

			// Antigravity 字段
			if typ, ok := genericMap["type"].(string); ok {
				t.Type = typ
			}
			if src, ok := genericMap["source"].(string); ok {
				t.Source = src
			}
			if ts, ok := genericMap["created_at"].(string); ok {
				t.Timestamp = ts
			}
			if content, ok := genericMap["content"].(string); ok {
				t.Content = content
			}
			if thinking, ok := genericMap["thinking"].(string); ok {
				t.Thinking = thinking
			}

			// Codex payload
			if payload, ok := genericMap["payload"].(map[string]any); ok {
				if msg, ok := payload["message"].(string); ok && t.Content == "" {
					t.Content = msg
				}
				if txt, ok := payload["text"].(string); ok && t.Content == "" {
					t.Content = txt
				}
			}

			// Tool calls
			if toolCalls, ok := genericMap["tool_calls"].([]any); ok {
				for _, tc := range toolCalls {
					if tcMap, ok := tc.(map[string]any); ok {
						if name, ok := tcMap["name"].(string); ok {
							argsStr, _ := json.Marshal(tcMap["args"])
							t.ToolCalls = append(t.ToolCalls, fmt.Sprintf("%s(%s)", name, string(argsStr)))
						}
					}
				}
			}

			if kwLower != "" {
				combined := strings.ToLower(t.Content + " " + t.Thinking + " " + strings.Join(t.ToolCalls, " "))
				if strings.Contains(combined, kwLower) {
					t.HasMatch = true
				}
			}
			turns = append(turns, t)
		} else {
			// 普通行 fallback
			t := TurnInfo{
				Index:   len(turns),
				LineNum: lineNum,
				Content: line,
			}
			if kwLower != "" && strings.Contains(strings.ToLower(line), kwLower) {
				t.HasMatch = true
			}
			turns = append(turns, t)
		}
	}

	return turns
}

func formatTurnHeader(idx int, t TurnInfo, isMatch bool, width int) string {
	typeLabel := t.Type
	if typeLabel == "" {
		typeLabel = "TURN"
	}
	srcLabel := t.Source
	if srcLabel != "" {
		typeLabel = fmt.Sprintf("%s / %s", srcLabel, typeLabel)
	}

	tsLabel := ""
	if t.Timestamp != "" {
		tsLabel = " · " + t.Timestamp
	}

	if isMatch {
		bar := fmt.Sprintf("╔════ ⭐ [MATCH TARGET] Turn #%d [%s%s] ════╗", idx+1, typeLabel, tsLabel)
		return ui.BoldYellow(bar)
	}

	bar := fmt.Sprintf("─── Turn #%d [%s%s] ───", idx+1, typeLabel, tsLabel)
	return ui.Gray(bar)
}

func formatTurnContent(t TurnInfo, kw string, isMatch bool) []string {
	var res []string

	if t.Thinking != "" {
		res = append(res, ui.Dim("  💭 Thinking:"))
		for _, l := range strings.Split(t.Thinking, "\n") {
			l = strings.TrimRight(l, "\r ")
			if l != "" {
				if isMatch {
					l = highlightKeyword(l, kw)
				}
				res = append(res, "    "+ui.Dim(l))
			}
		}
	}

	if t.Content != "" {
		if t.Thinking != "" {
			res = append(res, "")
		}
		for _, l := range strings.Split(t.Content, "\n") {
			l = strings.TrimRight(l, "\r ")
			if l != "" {
				if isMatch {
					l = highlightKeyword(l, kw)
				}
				res = append(res, "  "+l)
			}
		}
	}

	if len(t.ToolCalls) > 0 {
		res = append(res, "")
		res = append(res, ui.BoldCyan("  🛠️ Tool Invocations:"))
		for _, tc := range t.ToolCalls {
			if isMatch {
				tc = highlightKeyword(tc, kw)
			}
			res = append(res, "    * "+tc)
		}
	}

	if len(res) == 0 {
		res = append(res, ui.Gray("  (empty message)"))
	}

	return res
}

// 终端控制与按键事件辅助
type termController struct {
	savedState string
}

func setupTerminal() (*termController, error) {
	cmdGet := exec.Command("stty", "-g")
	cmdGet.Stdin = os.Stdin
	out, err := cmdGet.Output()
	if err != nil {
		return nil, fmt.Errorf("interactive TUI mode requires an interactive terminal (stdin/stdout must be a TTY)")
	}
	saved := strings.TrimSpace(string(out))

	// 进入 cbreak -echo 模式
	cmdSet := exec.Command("stty", "cbreak", "-echo")
	cmdSet.Stdin = os.Stdin
	if err := cmdSet.Run(); err != nil {
		return nil, fmt.Errorf("failed to configure raw terminal mode: %w", err)
	}

	// 进入备用屏幕并隐藏光标
	fmt.Print("\033[?1049h\033[?25l")

	return &termController{savedState: saved}, nil
}

func (tc *termController) restore() {
	// 恢复光标与主屏幕
	fmt.Print("\033[?25h\033[?1049l")

	if tc.savedState != "" {
		args := strings.Fields(tc.savedState)
		if len(args) > 0 {
			cmdRestore := exec.Command("stty", args...)
			cmdRestore.Stdin = os.Stdin
			_ = cmdRestore.Run()
		}
	}
}

type keyType int

const (
	keyNone keyType = iota
	keyUp
	keyDown
	keyLeft
	keyRight
	keyEnter
	keyEsc
	keyCtrlC
	keyChar
)

type keyEvent struct {
	Type keyType
	Ch   rune
}

func readKeyEvent() keyEvent {
	buf := make([]byte, 16)
	n, err := os.Stdin.Read(buf)
	if err != nil || n == 0 {
		return keyEvent{Type: keyNone}
	}

	b := buf[0]
	switch b {
	case 3: // Ctrl+C
		return keyEvent{Type: keyCtrlC}
	case 10, 13: // Enter
		return keyEvent{Type: keyEnter}
	case 27: // Escape 序列
		if n == 1 {
			return keyEvent{Type: keyEsc}
		}
		if n >= 3 && buf[1] == '[' {
			switch buf[2] {
			case 'A':
				return keyEvent{Type: keyUp}
			case 'B':
				return keyEvent{Type: keyDown}
			case 'C':
				return keyEvent{Type: keyRight}
			case 'D':
				return keyEvent{Type: keyLeft}
			}
		}
		return keyEvent{Type: keyEsc}
	default:
		return keyEvent{Type: keyChar, Ch: rune(b)}
	}
}

func getTerminalSize() (int, int) {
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
