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

// Screen state.
const (
	screenSessions = 0 // Session selection view.
	screenMatches  = 1 // Keyword matches within the selected session.
	screenInspect  = 2 // Expanded details with full text and surrounding context.
)

// TurnInfo describes one structured or textual session turn or step.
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

// TUIModel stores interactive browser state.
type TUIModel struct {
	Keyword         string
	Report          GrepReport
	TargetDir       string
	AllDirs         bool
	CurrentScreen   int
	SelectedSession int
	SelectedMatch   int
	ContextRadius   int // Context radius, defaulting to three turns.
	ScrollOffset    int // Viewport scroll offset.
	CachedTurns     map[string][]TurnInfo
	CodexFileIndex  map[string]string
	TermRows        int
	TermCols        int
}

// RunTUI starts the interactive session browser.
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

	// Enable noncanonical terminal input and the alternate screen.
	tc, err := ui.SetupRawTerminal()
	if err != nil {
		return err
	}
	defer tc.Restore()

	sigChan := make(chan os.Signal, 1)
	signal.Notify(sigChan, os.Interrupt, syscall.SIGTERM)
	defer signal.Stop(sigChan)

	// Handle interruption and exit.
	done := make(chan struct{})
	go func() {
		select {
		case <-sigChan:
			tc.Restore()
			os.Exit(0)
		case <-done:
		}
	}()
	defer close(done)

	// For a single grep result, open the matches or inspection view directly.
	if len(model.Report.Matches) == 1 {
		if len(model.Report.Matches[0].Matches) > 0 {
			model.CurrentScreen = screenMatches
		}
	}

	for {
		model.TermRows, model.TermCols = ui.GetTerminalSize()
		renderFrame(model)

		key := ui.ReadKeyEvent()
		switch key.Type {
		case ui.KeyCtrlC:
			return nil

		case ui.KeyChar:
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
			case 'e', 'E', '+': // Expand the surrounding context.
				if model.CurrentScreen == screenInspect {
					if model.ContextRadius < 25 {
						model.ContextRadius += 3
					}
				}
			case '-', '_': // Reduce the surrounding context.
				if model.CurrentScreen == screenInspect {
					if model.ContextRadius > 1 {
						model.ContextRadius -= 2
					}
				}
			case 'n', 'N': // Go to the next matching clue.
				if model.CurrentScreen == screenInspect {
					model.jumpMatch(1)
				}
			case 'p', 'P': // Go to the previous matching clue.
				if model.CurrentScreen == screenInspect {
					model.jumpMatch(-1)
				}
			case 'b', 'B', 'h', 'H': // Return to the parent view.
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
			case 'r', 'R': // Resume the currently selected session directly.
				if len(model.Report.Matches) > 0 && model.SelectedSession < len(model.Report.Matches) {
					s := model.Report.Matches[model.SelectedSession]
					bin, binArgs, err := BuildResumeArgs(s.Product, s.ID, opts.TargetDir)
					if err == nil {
						tc.Restore()
						cmd := exec.Command(bin, binArgs[1:]...)
						cmd.Stdin = os.Stdin
						cmd.Stdout = os.Stdout
						cmd.Stderr = os.Stderr
						return cmd.Run()
					}
				}
			}

		case ui.KeyUp:
			model.moveSelection(-1)
		case ui.KeyDown:
			model.moveSelection(1)
		case ui.KeyLeft:
			if model.CurrentScreen == screenInspect {
				model.CurrentScreen = screenMatches
				model.ScrollOffset = 0
			} else if model.CurrentScreen == screenMatches {
				model.CurrentScreen = screenSessions
				model.ScrollOffset = 0
			}
		case ui.KeyRight, ui.KeyEnter:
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
		case ui.KeyEsc:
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
	// Clear the screen and move to its top-left corner.
	sb.WriteString("\033[H\033[2J")

	width := m.TermCols
	if width <= 0 {
		width = 80
	}
	div := strings.Repeat("─", width)
	doubleDiv := strings.Repeat("═", width)

	// Shared header.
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
	// Footer action shortcuts.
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

	// Load structured session turns.
	turns := m.getOrLoadTurns(s)

	targetLine := -1
	if len(s.Matches) > 0 && m.SelectedMatch < len(s.Matches) {
		targetLine = s.Matches[m.SelectedMatch].LineNum
	}

	// Find the turn containing the matching line.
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

	// Assemble turn content and calculate scrolling.
	var lines []string
	for idx := startTurn; idx < endTurn; idx++ {
		t := turns[idx]
		isMatchTurn := (idx == matchTurnIdx)

		header := formatTurnHeader(idx, t, isMatchTurn, width)
		lines = append(lines, header)

		// Format the turn content.
		contentLines := formatTurnContent(t, m.Keyword, isMatchTurn)
		lines = append(lines, contentLines...)
		lines = append(lines, "")
	}

	// Render the viewport.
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

	// Handle Devin's single-file ATIF JSON format separately.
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

	// Parse Antigravity and Codex JSONL streams line by line.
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

			// Antigravity fields.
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
			// Fall back to plain-text lines.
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

// Terminal control and key-event helpers.
