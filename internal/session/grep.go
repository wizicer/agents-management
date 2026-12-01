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

// GrepOptions configures session grep queries and filtering.
type GrepOptions struct {
	Keyword       string // Required search keyword.
	TargetDir     string // Target project path; default to the current project and ignore it with --all.
	AllDirs       bool   // Search all sessions across the system.
	Product       string // Filter by agent product: Codex, Antigravity, or Devin.
	CaseSensitive bool   // Case-sensitive matching; disabled by default.
	MaxCount      int    // Maximum displayed matches per session, defaulting to five.
	ContextLen    int    // Context length around each match, defaulting to 60 characters.
	ListOnly      bool   // List matching session summaries only.
	JSON          bool   // Output formatted JSON.
	Interactive   bool   // Enable the interactive session browser.
}

// SnippetMatch records a matching line and its code or conversation excerpt.
type SnippetMatch struct {
	LineNum int    `json:"line_num,omitempty"`
	Snippet string `json:"snippet"`
	Raw     string `json:"raw,omitempty"`
}

// SessionMatch contains session details and matching text snippets.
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

// GrepReport contains grep statistics and matching sessions.
type GrepReport struct {
	Keyword         string         `json:"keyword"`
	TargetDir       string         `json:"target_dir,omitempty"`
	AllDirs         bool           `json:"all_dirs"`
	SessionsScanned int            `json:"sessions_scanned"`
	SessionsMatched int            `json:"sessions_matched"`
	TotalMatches    int            `json:"total_matches"`
	Matches         []SessionMatch `json:"matches"`
}

// Grep searches local agent transcripts and history for a keyword.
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

	// 1. Discover raw sessions for each installed agent product.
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

	// 2. Filter by project directory and product.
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

	// 3. Build a Codex rollout index to speed up searching multiple sessions.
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

	// 4. Search each matching session's transcript files and title.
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

		// Check whether the title matches directly.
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

		// Locate the session's transcript and log files.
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

	// Sort by last activity, newest first.
	sort.Slice(report.Matches, func(i, j int) bool {
		if report.Matches[i].UpdatedAt != report.Matches[j].UpdatedAt {
			return report.Matches[i].UpdatedAt > report.Matches[j].UpdatedAt
		}
		return report.Matches[i].Title < report.Matches[j].Title
	})

	// 5. Start the interactive browser when requested.
	if opts.Interactive {
		return RunTUI(report, opts)
	}

	// 6. Format the output.
	if opts.JSON {
		encoder := json.NewEncoder(os.Stdout)
		encoder.SetIndent("", "  ")
		return encoder.Encode(report)
	}

	return printGrepOutput(report, opts)
}

// grepFile searches one file and returns matching snippets.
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
				// Stop gracefully if reading the rest of the file fails.
			}
			break
		}

		lineNum++
		line := string(lineBytes)
		for isPrefix && err == nil {
			var more []byte
			more, isPrefix, err = reader.ReadLine()
			// Search only the first 2 MB of a line to bound memory use for very long lines.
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
			// Count all keyword occurrences on this line.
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

			// Extract context while below the display limit.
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

// extractSnippet extracts text around a keyword.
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

	// Clean common JSON escapes and line breaks.
	snippet = strings.ReplaceAll(snippet, `\n`, " ")
	snippet = strings.ReplaceAll(snippet, `\r`, " ")
	snippet = strings.ReplaceAll(snippet, `\t`, " ")
	snippet = strings.ReplaceAll(snippet, `\"`, `"`)

	// Collapse repeated whitespace.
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

// findSessionFiles locates each agent product's on-disk transcript and log files.
func findSessionFiles(home string, s RawSession, codexFileIndex map[string]string) []string {
	var files []string
	prodLower := strings.ToLower(s.Product)

	switch {
	case strings.Contains(prodLower, "antigravity"):
		// 1. Antigravity CLI storage.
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

		// Check for plan or explanation Markdown files in the brain directory.
		if entries, err := os.ReadDir(baseBrain); err == nil {
			for _, entry := range entries {
				if !entry.IsDir() && strings.HasSuffix(entry.Name(), ".md") {
					files = append(files, filepath.Join(baseBrain, entry.Name()))
				}
			}
		}

	case strings.Contains(prodLower, "codex"):
		// 2. Codex transcript storage.
		if fpath, ok := codexFileIndex[s.ID]; ok {
			files = append(files, fpath)
		}

	case strings.Contains(prodLower, "devin"):
		// 3. Devin CLI transcript storage.
		baseID := filepath.Base(s.ID)
		devinHome := filepath.Join(home, ".local/share/devin/cli")
		tFile := filepath.Join(devinHome, "transcripts", baseID+".json")
		if fi, err := os.Stat(tFile); err == nil && !fi.IsDir() {
			files = append(files, tFile)
		} else {
			// Try alternate log locations.
			lFile := filepath.Join(devinHome, "logs", baseID+".log")
			if fi, err := os.Stat(lFile); err == nil && !fi.IsDir() {
				files = append(files, lFile)
			}
		}
	}

	return files
}

// buildCodexRolloutIndex maps Codex session IDs to rollout JSONL files.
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
				// Filename format: rollout-<timestamp>-<sessionID>.jsonl.
				base := strings.TrimSuffix(info.Name(), ".jsonl")
				if lastDash := strings.LastIndex(base, "-"); lastDash != -1 {
					sid := base[lastDash+1:]
					if len(sid) >= 8 {
						res[sid] = path
					}
				}
				// Fall back to extracting the complete filename.
				parts := strings.Split(base, "-")
				if len(parts) >= 5 {
					// Standard UUID format: 8-4-4-4-12.
					uuidStr := strings.Join(parts[len(parts)-5:], "-")
					res[uuidStr] = path
				}
			}
			return nil
		})
	}

	return res
}

// printGrepOutput renders session grep results for the terminal.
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

// compactPath replaces the user's home directory with ~ for compact output.
func compactPath(path, home string) string {
	if home != "" && strings.HasPrefix(path, home) {
		return "~" + strings.TrimPrefix(path, home)
	}
	return path
}

// highlightKeyword highlights matches while preserving the original character case.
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

// formatSessionTime formats a millisecond timestamp as a date and relative time.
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
