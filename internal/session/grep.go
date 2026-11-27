package session

import (
	"bufio"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"agents_management/internal/ui"
)

// GrepOptions 保存 session grep 命令的参数与过滤配置
type GrepOptions struct {
	Keyword       string // 搜索关键字 (必填)
	TargetDir     string // 目标工程路径 (为空则默认为当前工程，若是 --all 则忽略)
	AllDirs       bool   // 是否搜索全系统所有会话
	Product       string // 过滤特定 Agent ("Codex", "Antigravity", "Devin")
	CaseSensitive bool   // 是否区分大小写 (默认 false，不区分)
	MaxCount      int    // 每个会话最多显示的匹配条数 (默认 5)
	ContextLen    int    // 匹配词前后的上下文长度 (默认 60 字符)
	ListOnly      bool   // 仅列出匹配的会话概要 (-l)
	JSON          bool   // JSON 格式化输出
	Interactive   bool   // 是否进入交互式 TUI 浏览模式 (--interactive / --tui)
}

// SnippetMatch 记录单条命中的行号与提取出的代码/对话片段
type SnippetMatch struct {
	LineNum int    `json:"line_num,omitempty"`
	Snippet string `json:"snippet"`
	Raw     string `json:"raw,omitempty"`
}

// SessionMatch 记录命中关键字的会话详情与命中文本片段清单
type SessionMatch struct {
	Product     string         `json:"product"`
	ID          string         `json:"id"`
	Title       string         `json:"title"`
	Directories []string       `json:"directories"`
	UpdatedAt   int64          `json:"updated_at,omitempty"`
	TimeStr     string         `json:"time,omitempty"`
	File        string         `json:"file,omitempty"`
	TitleMatch  bool           `json:"title_match,omitempty"`
	Matches     []SnippetMatch `json:"matches"`
	TotalCount  int            `json:"total_count"`
}

// GrepReport 对应全局 grep 的完整统计结果与会话列表
type GrepReport struct {
	Keyword         string         `json:"keyword"`
	TargetDir       string         `json:"target_dir,omitempty"`
	AllDirs         bool           `json:"all_dirs"`
	SessionsScanned int            `json:"sessions_scanned"`
	SessionsMatched int            `json:"sessions_matched"`
	TotalMatches    int            `json:"total_matches"`
	Matches         []SessionMatch `json:"matches"`
}

// Grep 在本地各 Agent 会话转录与历史记录中搜索指定关键字
func (m *SessionManager) Grep(opts GrepOptions) error {
	keyword := strings.TrimSpace(opts.Keyword)
	if keyword == "" {
		return errors.New("search keyword cannot be empty")
	}

	if opts.MaxCount <= 0 {
		if opts.Interactive {
			opts.MaxCount = 200
		} else {
			opts.MaxCount = 5
		}
	}
	if opts.ContextLen <= 0 {
		opts.ContextLen = 60
	}

	targetDir := opts.TargetDir
	if !opts.AllDirs && targetDir == "" {
		if m.WS != nil && m.WS.RepoRoot != "" {
			targetDir = m.WS.RepoRoot
		} else {
			cwd, _ := os.Getwd()
			targetDir = cwd
		}
	}
	if targetDir != "" {
		targetDir = normalizeDir(targetDir)
	}

	// 1. 扫描系统内已发现的各产品原始会话
	rawReport, err := m.collectSessions()
	if err != nil {
		return fmt.Errorf("failed to collect local agent sessions: %w", err)
	}

	prodFilter := strings.ToLower(strings.TrimSpace(opts.Product))

	targetDirs := make(map[string]bool)
	if targetDir != "" {
		for _, d := range ExpandHistoricalDirs(targetDir) {
			targetDirs[d] = true
		}
	}

	// 2. 筛选符合工程目录与产品范围的目标会话
	var candidates []RawSession
	for _, s := range rawReport.Sessions {
		if prodFilter != "" && strings.ToLower(s.Product) != prodFilter {
			continue
		}

		if !opts.AllDirs && targetDir != "" {
			matched := false
			for _, d := range s.Directories {
				if targetDirs[normalizeDir(d)] {
					matched = true
					break
				}
			}
			if !matched {
				continue
			}
		}

		candidates = append(candidates, s)
	}

	home, _ := os.UserHomeDir()

	// 3. 预先构建 Codex 滚动转录文件索引映射 (提高多会话检索效率)
	if !opts.JSON {
		printSessionProgress("Indexing Codex transcripts...")
	}
	codexFileIndex := buildCodexRolloutIndex(home)

	report := GrepReport{
		Keyword:         keyword,
		TargetDir:       targetDir,
		AllDirs:         opts.AllDirs,
		SessionsScanned: len(candidates),
	}

	kwLower := strings.ToLower(keyword)

	// 4. 对每个匹配会话搜索其转录文件与标题
	for idx, s := range candidates {
		if !opts.JSON && (idx%5 == 0 || idx+1 == len(candidates)) {
			printSessionProgress(fmt.Sprintf("Scanning sessions (%d/%d)...", idx+1, len(candidates)))
		}
		sessMatch := SessionMatch{
			Product:     s.Product,
			ID:          s.ID,
			Title:       strings.TrimSpace(s.Title),
			Directories: s.Directories,
			UpdatedAt:   s.UpdatedAt,
		}
		if s.UpdatedAt > 0 {
			sessMatch.TimeStr = formatSessionTime(s.UpdatedAt)
		}

		// 检查标题是否直接命中
		titleMatched := false
		if opts.CaseSensitive {
			titleMatched = strings.Contains(sessMatch.Title, keyword)
		} else {
			titleMatched = strings.Contains(strings.ToLower(sessMatch.Title), kwLower)
		}
		if titleMatched {
			sessMatch.TitleMatch = true
			sessMatch.TotalCount++
		}

		// 定位会话对应的转录与日志文件
		files := findSessionFiles(home, s, codexFileIndex)
		for _, fpath := range files {
			if sessMatch.File == "" {
				sessMatch.File = fpath
			}

			matches, totalInFile := grepFile(fpath, keyword, kwLower, opts.CaseSensitive, opts.MaxCount-len(sessMatch.Matches), opts.ContextLen)
			sessMatch.TotalCount += totalInFile
			sessMatch.Matches = append(sessMatch.Matches, matches...)
		}

		if sessMatch.TitleMatch || len(sessMatch.Matches) > 0 {
			report.Matches = append(report.Matches, sessMatch)
			report.TotalMatches += sessMatch.TotalCount
		}
	}

	if !opts.JSON {
		clearSessionProgress()
	}

	report.SessionsMatched = len(report.Matches)

	// 按最后活跃时间逆序排序
	sort.Slice(report.Matches, func(i, j int) bool {
		if report.Matches[i].UpdatedAt != report.Matches[j].UpdatedAt {
			return report.Matches[i].UpdatedAt > report.Matches[j].UpdatedAt
		}
		return report.Matches[i].Title < report.Matches[j].Title
	})

	// 5. 若指定交互式 TUI 模式，启动交互浏览
	if opts.Interactive {
		return RunTUI(report, opts)
	}

	// 6. 格式化输出
	if opts.JSON {
		encoder := json.NewEncoder(os.Stdout)
		encoder.SetIndent("", "  ")
		return encoder.Encode(report)
	}

	return printGrepOutput(report, opts)
}

// grepFile 检索单个文件并返回命中的文本片段
func grepFile(path, keyword, kwLower string, caseSensitive bool, limit, contextLen int) ([]SnippetMatch, int) {
	f, err := os.Open(path)
	if err != nil {
		return nil, 0
	}
	defer f.Close()

	var matches []SnippetMatch
	total := 0
	lineNum := 0
	reader := bufio.NewReaderSize(f, 64*1024)

	for {
		lineBytes, isPrefix, err := reader.ReadLine()
		if err != nil {
			if err != io.EOF {
				// 文件读取错误时优雅忽略剩余内容
			}
			break
		}

		lineNum++
		line := string(lineBytes)
		for isPrefix && err == nil {
			var more []byte
			more, isPrefix, err = reader.ReadLine()
			// 仅截取前 2MB 内容参与匹配，避免巨型单行耗尽内存
			if len(line) < 2*1024*1024 {
				line += string(more)
			}
		}

		matchedIdx := -1
		if caseSensitive {
			matchedIdx = strings.Index(line, keyword)
		} else {
			matchedIdx = strings.Index(strings.ToLower(line), kwLower)
		}

		if matchedIdx != -1 {
			// 统计本行中关键词出现总次数
			countInLine := 0
			searchIdx := 0
			searchLine := line
			if !caseSensitive {
				searchLine = strings.ToLower(line)
			}
			targetKW := keyword
			if !caseSensitive {
				targetKW = kwLower
			}
			for {
				pos := strings.Index(searchLine[searchIdx:], targetKW)
				if pos == -1 {
					break
				}
				countInLine++
				searchIdx += pos + len(targetKW)
			}
			total += countInLine

			// 若未超过展示条数限制，提取上下文摘要
			if limit > 0 && len(matches) < limit {
				snippet := extractSnippet(line, matchedIdx, len(keyword), contextLen)
				matches = append(matches, SnippetMatch{
					LineNum: lineNum,
					Snippet: snippet,
				})
			}
		}
	}

	return matches, total
}

// extractSnippet 提取关键词前后的上下文文本片段
func extractSnippet(line string, idx, kwLen, contextLen int) string {
	start := idx - contextLen
	if start < 0 {
		start = 0
	}
	end := idx + kwLen + contextLen
	if end > len(line) {
		end = len(line)
	}

	snippet := line[start:end]

	// 清理常见 JSON 转义字符与换行
	snippet = strings.ReplaceAll(snippet, `\n`, " ")
	snippet = strings.ReplaceAll(snippet, `\r`, " ")
	snippet = strings.ReplaceAll(snippet, `\t`, " ")
	snippet = strings.ReplaceAll(snippet, `\"`, `"`)

	// 压缩连续多余空白
	fields := strings.Fields(snippet)
	snippet = strings.Join(fields, " ")

	if start > 0 {
		snippet = "..." + snippet
	}
	if end < len(line) {
		snippet = snippet + "..."
	}

	return snippet
}

// findSessionFiles 定位各 Agent 产品会话在磁盘上的实际转录日志路径
func findSessionFiles(home string, s RawSession, codexFileIndex map[string]string) []string {
	var files []string
	prodLower := strings.ToLower(s.Product)

	switch {
	case strings.Contains(prodLower, "antigravity"):
		// 1. Antigravity CLI 存储路径
		baseBrain := filepath.Join(home, ".gemini/antigravity-cli/brain", s.ID)
		tLog := filepath.Join(baseBrain, ".system_generated/logs/transcript.jsonl")
		if fi, err := os.Stat(tLog); err == nil && !fi.IsDir() {
			files = append(files, tLog)
		} else {
			tFull := filepath.Join(baseBrain, ".system_generated/logs/transcript_full.jsonl")
			if fi, err := os.Stat(tFull); err == nil && !fi.IsDir() {
				files = append(files, tFull)
			}
		}

		// 检查是否有 brain 目录下的计划或说明 markdown
		if entries, err := os.ReadDir(baseBrain); err == nil {
			for _, entry := range entries {
				if !entry.IsDir() && strings.HasSuffix(entry.Name(), ".md") {
					files = append(files, filepath.Join(baseBrain, entry.Name()))
				}
			}
		}

	case strings.Contains(prodLower, "codex"):
		// 2. Codex 会话转录路径
		if fpath, ok := codexFileIndex[s.ID]; ok {
			files = append(files, fpath)
		}

	case strings.Contains(prodLower, "devin"):
		// 3. Devin CLI 会话转录路径
		baseID := filepath.Base(s.ID)
		devinHome := filepath.Join(home, ".local/share/devin/cli")
		tFile := filepath.Join(devinHome, "transcripts", baseID+".json")
		if fi, err := os.Stat(tFile); err == nil && !fi.IsDir() {
			files = append(files, tFile)
		} else {
			// 备选查找日志文件
			lFile := filepath.Join(devinHome, "logs", baseID+".log")
			if fi, err := os.Stat(lFile); err == nil && !fi.IsDir() {
				files = append(files, lFile)
			}
		}
	}

	return files
}

// buildCodexRolloutIndex 构建 Codex session ID 到实际 rollout jsonl 文件的快速映射表
func buildCodexRolloutIndex(home string) map[string]string {
	res := make(map[string]string)
	codexHome := os.Getenv("CODEX_HOME")
	if codexHome == "" {
		codexHome = filepath.Join(home, ".codex")
	}

	scanDirs := []string{
		filepath.Join(codexHome, "sessions"),
		filepath.Join(codexHome, "archived_sessions"),
	}

	for _, d := range scanDirs {
		if fi, err := os.Stat(d); err != nil || !fi.IsDir() {
			continue
		}
		_ = filepath.Walk(d, func(path string, info os.FileInfo, err error) error {
			if err != nil || info == nil || info.IsDir() {
				return nil
			}
			if strings.HasSuffix(info.Name(), ".jsonl") {
				// 文件名规则：rollout-2026-11-03T10-35-19-<sessionID>.jsonl
				base := strings.TrimSuffix(info.Name(), ".jsonl")
				if lastDash := strings.LastIndex(base, "-"); lastDash != -1 {
					sid := base[lastDash+1:]
					if len(sid) >= 8 {
						res[sid] = path
					}
				}
				// 完整文件名提取备选
				parts := strings.Split(base, "-")
				if len(parts) >= 5 {
					// UUID 标准格式 (8-4-4-4-12)
					uuidStr := strings.Join(parts[len(parts)-5:], "-")
					res[uuidStr] = path
				}
			}
			return nil
		})
	}

	return res
}

// printGrepOutput 输出终端人类可读的会话 grep 结果
func printGrepOutput(report GrepReport, opts GrepOptions) error {
	divider := strings.Repeat("-", 80)
	doubleDivider := strings.Repeat("=", 80)

	fmt.Println(doubleDivider)
	fmt.Printf("🔍 Session Grep: %s\n", ui.BoldYellow(fmt.Sprintf("%q", report.Keyword)))
	fmt.Println(doubleDivider)

	if report.AllDirs {
		fmt.Printf("📁 Scope:         System-wide (all active workspaces · %d sessions scanned)\n", report.SessionsScanned)
	} else {
		fmt.Printf("📁 Scope:         %s (%d sessions scanned)\n", report.TargetDir, report.SessionsScanned)
	}

	if len(report.Matches) == 0 {
		fmt.Println()
		if report.AllDirs {
			fmt.Printf("ℹ️  No matches found for %q across any local Agent sessions.\n", report.Keyword)
		} else {
			fmt.Printf("ℹ️  No matches found for %q in sessions associated with current project.\n", report.Keyword)
			fmt.Printf("💡 Tip: Use 'am session grep %q --all' (or 'am ss grep %q -a') to search across all workspaces.\n", report.Keyword, report.Keyword)
		}
		return nil
	}

	fmt.Printf("⚡ Results:       Found %s match(es) across %s session(s)\n\n",
		ui.BoldGreen(fmt.Sprintf("%d", report.TotalMatches)),
		ui.BoldCyan(fmt.Sprintf("%d", report.SessionsMatched)))

	home, _ := os.UserHomeDir()

	for _, m := range report.Matches {
		fmt.Println(divider)

		icon := "🤖"
		switch strings.ToLower(m.Product) {
		case "antigravity":
			icon = "🪐"
		case "codex":
			icon = "⚡"
		case "devin":
			icon = "🦉"
		}

		titleStr := m.Title
		if titleStr == "" {
			titleStr = "(Untitled Session)"
		}

		fmt.Printf("%s %s: %s\n", icon, ui.BoldCyan(fmt.Sprintf("[%-11s]", m.Product)), ui.Bold(titleStr))
		fmt.Printf("   🆔 Session ID: %s\n", ui.Bold(m.ID))
		if m.TimeStr != "" {
			fmt.Printf("   🕒 Updated:    %s\n", m.TimeStr)
		}
		if len(m.Directories) > 0 {
			relDirs := make([]string, len(m.Directories))
			for i, d := range m.Directories {
				relDirs[i] = compactPath(d, home)
			}
			fmt.Printf("   📂 Project:    %s\n", strings.Join(relDirs, ", "))
		}
		if m.File != "" {
			fmt.Printf("   📄 Transcript: %s\n", compactPath(m.File, home))
		}

		if opts.ListOnly {
			fmt.Printf("   ⚡ Matches:    %d match(es)\n", m.TotalCount)
			continue
		}

		fmt.Printf("   ⚡ Matches:    %d match(es) (showing %d)\n\n", m.TotalCount, len(m.Matches))

		if m.TitleMatch {
			highlightedTitle := highlightKeyword(m.Title, report.Keyword)
			fmt.Printf("   📌 %s: %s\n", ui.Bold("Title Match"), highlightedTitle)
		}

		for _, snip := range m.Matches {
			highlightedSnippet := highlightKeyword(snip.Snippet, report.Keyword)
			if snip.LineNum > 0 {
				fmt.Printf("   [%s] %s\n", ui.BoldCyan(fmt.Sprintf("Line %-4d", snip.LineNum)), highlightedSnippet)
			} else {
				fmt.Printf("   * %s\n", highlightedSnippet)
			}
		}
		fmt.Println()
	}

	fmt.Println(doubleDivider)
	fmt.Printf("📊 Summary: Found %d match(es) across %d session(s) (scanned %d session(s)).\n",
		report.TotalMatches, report.SessionsMatched, report.SessionsScanned)

	return nil
}

// compactPath 将用户主目录替换为 ~ 增强终端输出紧凑性
func compactPath(path, home string) string {
	if home != "" && strings.HasPrefix(path, home) {
		return "~" + strings.TrimPrefix(path, home)
	}
	return path
}

// highlightKeyword 将文本中命中的关键词高亮着色展示，同时完整保留文本原始大小写
func highlightKeyword(text, kw string) string {
	if !ui.IsColorEnabled() || kw == "" {
		return text
	}

	kwLower := strings.ToLower(kw)
	var sb strings.Builder
	remaining := text

	for {
		idx := strings.Index(strings.ToLower(remaining), kwLower)
		if idx == -1 {
			sb.WriteString(remaining)
			break
		}
		sb.WriteString(remaining[:idx])
		sb.WriteString(ui.BoldYellow(remaining[idx : idx+len(kw)]))
		remaining = remaining[idx+len(kw):]
	}

	return sb.String()
}

// formatSessionTime 将毫秒级时间戳转换为日期与相对时间 (如 "2026-11-22 15:47 (5 mins ago)")
func formatSessionTime(updatedAtMs int64) string {
	if updatedAtMs <= 0 {
		return ""
	}
	t := time.UnixMilli(updatedAtMs)
	dateStr := t.Local().Format("2006-01-02 15:04")
	now := time.Now().UnixMilli()
	diffSec := (now - updatedAtMs) / 1000
	if diffSec < 0 {
		return dateStr
	}
	switch {
	case diffSec < 60:
		return fmt.Sprintf("%s (just now)", dateStr)
	case diffSec < 3600:
		mins := diffSec / 60
		return fmt.Sprintf("%s (%d min%s ago)", dateStr, mins, plural(mins))
	case diffSec < 86400:
		hours := diffSec / 3600
		return fmt.Sprintf("%s (%d hour%s ago)", dateStr, hours, plural(hours))
	case diffSec < 86400*30:
		days := diffSec / 86400
		return fmt.Sprintf("%s (%d day%s ago)", dateStr, days, plural(days))
	default:
		return dateStr
	}
}

func plural(val int64) string {
	if val == 1 {
		return ""
	}
	return "s"
}
