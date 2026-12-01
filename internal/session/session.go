package session

import (
	"bufio"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"agents_management/internal/runner"
	"agents_management/internal/workspace"
)

// RawSession represents one session returned by a collector.
type RawSession struct {
	Product     string   `json:"product"`
	ID          string   `json:"id"`
	Title       string   `json:"title"`
	Directories []string `json:"directories"`
	UpdatedAt   int64    `json:"updated_at,omitempty"`
}

// RawReport is a collector's complete report.
type RawReport struct {
	Sessions []RawSession `json:"sessions"`
	Errors   []string     `json:"errors"`
}

// DisplaySession groups sessions sharing an agent product and title for display.
type DisplaySession struct {
	Product     string   `json:"product"`
	Title       string   `json:"title"`
	IDs         []string `json:"ids"`
	Directories []string `json:"directories"`
	UpdatedAt   int64    `json:"updated_at,omitempty"`
	TimeStr     string   `json:"time,omitempty"`
}

// SessionOptions configures session filtering and presentation.
type SessionOptions struct {
	TargetDir string // Target project path; default to the current project and ignore it with --all.
	AllDirs   bool   // Scan and display all project directories.
	Product   string // Filter by agent product: Codex, Antigravity, or Devin.
	Query       string // Search titles, IDs, directories, and agent names.
	JSON        bool   // Output formatted JSON.
	Interactive bool   // Enable the interactive session browser.
}

// SessionManager provides read-only local session discovery and aggregation.
type SessionManager struct {
	Runner *runner.Runner
	WS     *workspace.Info
}

// New creates a SessionManager.
func New(r *runner.Runner, ws *workspace.Info) *SessionManager {
	return &SessionManager{
		Runner: r,
		WS:     ws,
	}
}

// List discovers sessions and prints the requested report.
func (m *SessionManager) List(opts SessionOptions) error {
	rawReport, err := m.collectSessions()
	if err != nil {
		return fmt.Errorf("failed to collect local agent sessions: %w", err)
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

	// Normalize targetDir and expand historical paths from move_history.json.
	targetDirs := make(map[string]bool)
	if targetDir != "" {
		targetDir = normalizeDir(targetDir)
		for _, d := range ExpandHistoricalDirs(targetDir) {
			targetDirs[d] = true
		}
	}

	// Filter and aggregate sessions.
	queryLower := strings.ToLower(strings.TrimSpace(opts.Query))
	prodFilter := strings.ToLower(strings.TrimSpace(opts.Product))

	// Map directories to grouped DisplaySession entries.
	dirGroups := make(map[string]map[string]*DisplaySession)

	for _, s := range rawReport.Sessions {
		if prodFilter != "" && strings.ToLower(s.Product) != prodFilter {
			continue
		}

		dirs := s.Directories
		if len(dirs) == 0 {
			dirs = []string{""}
		}

		title := strings.TrimSpace(s.Title)
		if title == "" {
			title = "Untitled"
		}

		for _, d := range dirs {
			normD := normalizeDir(d)

			// For a specific project without --all, include only sessions associated with its paths.
			if !opts.AllDirs && targetDir != "" {
				if !targetDirs[normD] {
					continue
				}
				normD = targetDir
			}

			// Keyword search.
			if queryLower != "" {
				matched := strings.Contains(strings.ToLower(normD), queryLower) ||
					strings.Contains(strings.ToLower(s.Product), queryLower) ||
					strings.Contains(strings.ToLower(title), queryLower) ||
					strings.Contains(strings.ToLower(s.ID), queryLower)
				if !matched {
					continue
				}
			}

			group, ok := dirGroups[normD]
			if !ok {
				group = make(map[string]*DisplaySession)
				dirGroups[normD] = group
			}

			key := s.Product + ":" + title
			if existing, exists := group[key]; exists {
				hasID := false
				for _, id := range existing.IDs {
					if id == s.ID {
						hasID = true
						break
					}
				}
				if !hasID {
					existing.IDs = append(existing.IDs, s.ID)
				}
				if s.UpdatedAt > existing.UpdatedAt {
					existing.UpdatedAt = s.UpdatedAt
					if existing.UpdatedAt > 0 {
						existing.TimeStr = time.UnixMilli(existing.UpdatedAt).Local().Format("2006-01-02 15:04")
					}
				}
			} else {
				var timeStr string
				if s.UpdatedAt > 0 {
					timeStr = time.UnixMilli(s.UpdatedAt).Local().Format("2006-01-02 15:04")
				}
				group[key] = &DisplaySession{
					Product:     s.Product,
					Title:       title,
					IDs:         []string{s.ID},
					Directories: s.Directories,
					UpdatedAt:   s.UpdatedAt,
					TimeStr:     timeStr,
				}
			}
		}
	}

	if opts.Interactive {
		var matches []SessionMatch
		for _, s := range rawReport.Sessions {
			if prodFilter != "" && strings.ToLower(s.Product) != prodFilter {
				continue
			}
			if !opts.AllDirs && targetDir != "" {
				matched := false
				for _, d := range s.Directories {
					if normalizeDir(d) == targetDir {
						matched = true
						break
					}
				}
				if !matched {
					continue
				}
			}
			sm := SessionMatch{
				Product:     s.Product,
				ID:          s.ID,
				Title:       s.Title,
				Directories: s.Directories,
				UpdatedAt:   s.UpdatedAt,
			}
			if s.UpdatedAt > 0 {
				sm.TimeStr = formatSessionTime(s.UpdatedAt)
			}
			matches = append(matches, sm)
		}
		sort.Slice(matches, func(i, j int) bool {
			if matches[i].UpdatedAt != matches[j].UpdatedAt {
				return matches[i].UpdatedAt > matches[j].UpdatedAt
			}
			return matches[i].Title < matches[j].Title
		})
		rep := GrepReport{
			TargetDir:       targetDir,
			AllDirs:         opts.AllDirs,
			SessionsScanned: len(matches),
			SessionsMatched: len(matches),
			Matches:         matches,
		}
		return RunTUI(rep, GrepOptions{
			TargetDir: targetDir,
			AllDirs:   opts.AllDirs,
		})
	}

	return printSessionsOutput(dirGroups, targetDir, opts)
}

func printSessionsOutput(dirGroups map[string]map[string]*DisplaySession, targetDir string, opts SessionOptions) error {
	if opts.JSON {
		type JSONGroup struct {
			Directory string           `json:"directory"`
			Sessions  []DisplaySession `json:"sessions"`
		}
		var outputList []JSONGroup
		for dir, group := range dirGroups {
			var sessList []DisplaySession
			for _, s := range group {
				sessList = append(sessList, *s)
			}
			sortJSONSessions(sessList)
			outputList = append(outputList, JSONGroup{
				Directory: dir,
				Sessions:  sessList,
			})
		}
		sort.Slice(outputList, func(i, j int) bool {
			return outputList[i].Directory < outputList[j].Directory
		})

		data, err := json.MarshalIndent(outputList, "", "  ")
		if err != nil {
			return err
		}
		fmt.Println(string(data))
		return nil
	}

	// Human-readable terminal output.
	if !opts.AllDirs && targetDir != "" {
		group, exists := dirGroups[targetDir]
		if !exists || len(group) == 0 {
			fmt.Printf("📂 Project: %s\n", targetDir)
			fmt.Println("ℹ️  No matching local Agent sessions found for this directory.")
			fmt.Println("💡 Tip: Use 'am session list --all' (or 'am ss -a') to inspect all discovered directories across your system.")
			return nil
		}

		var sessList []*DisplaySession
		prodSet := make(map[string]bool)
		for _, s := range group {
			sessList = append(sessList, s)
			prodSet[s.Product] = true
		}
		sortDisplaySessions(sessList)

		fmt.Println(strings.Repeat("=", 80))
		fmt.Printf("📂 Project: %s\n", targetDir)
		fmt.Println(strings.Repeat("=", 80))
		fmt.Printf("Found %d session entry/entries across %d product(s):\n\n", len(sessList), len(prodSet))

		for _, s := range sessList {
			idStr := strings.Join(s.IDs, ", ")
			if len(s.IDs) > 1 {
				idStr = fmt.Sprintf("%s (×%d)", s.IDs[0], len(s.IDs))
			}
			fmt.Printf("  [%-11s] %s\n", s.Product, s.Title)
			if s.TimeStr != "" {
				fmt.Printf("                Time: %s  |  ID: %s\n\n", s.TimeStr, idStr)
			} else {
				fmt.Printf("                ID: %s\n\n", idStr)
			}
		}
		return nil
	}

	// In --all mode, group output by directory.
	if len(dirGroups) == 0 {
		fmt.Println("ℹ️  No local Agent sessions discovered.")
		return nil
	}

	var dirs []string
	totalSessions := 0
	for d, g := range dirGroups {
		dirs = append(dirs, d)
		totalSessions += len(g)
	}
	sort.Strings(dirs)

	fmt.Println(strings.Repeat("=", 80))
	fmt.Println("📋 System-wide Agent Sessions & Workspace Mapping")
	fmt.Println(strings.Repeat("=", 80))
	fmt.Printf("Summary: %d active directory/directories · %d session entry/entries\n\n", len(dirs), totalSessions)

	for _, d := range dirs {
		group := dirGroups[d]
		var sessList []*DisplaySession
		prodSet := make(map[string]bool)
		for _, s := range group {
			sessList = append(sessList, s)
			prodSet[s.Product] = true
		}
		sortDisplaySessions(sessList)

		dirTitle := d
		if dirTitle == "" {
			dirTitle = "(No associated directory)"
		}
		var prods []string
		for p := range prodSet {
			prods = append(prods, p)
		}
		sort.Strings(prods)

		fmt.Printf("📁 %s (%d item(s): %s)\n", dirTitle, len(sessList), strings.Join(prods, ", "))
		for _, s := range sessList {
			idStr := s.IDs[0]
			if len(s.IDs) > 1 {
				idStr = fmt.Sprintf("%s ×%d", s.IDs[0], len(s.IDs))
			}
			if s.TimeStr != "" {
				fmt.Printf("   - [%-11s] %s  %-38s (ID: %s)\n", s.Product, s.TimeStr, s.Title, idStr)
			} else {
				fmt.Printf("   - [%-11s] %-50s (ID: %s)\n", s.Product, s.Title, idStr)
			}
		}
		fmt.Println()
	}

	return nil
}

func sortDisplaySessions(sessList []*DisplaySession) {
	sort.Slice(sessList, func(i, j int) bool {
		// 1. Newer timestamps first; dated sessions precede undated sessions.
		if sessList[i].UpdatedAt != sessList[j].UpdatedAt {
			return sessList[i].UpdatedAt > sessList[j].UpdatedAt
		}
		// 2. Break equal or missing timestamps by title in ascending lexical order.
		if sessList[i].Title != sessList[j].Title {
			return sessList[i].Title < sessList[j].Title
		}
		// 3. Use the agent product as a final tie-breaker.
		return sessList[i].Product < sessList[j].Product
	})
}

func sortJSONSessions(sessList []DisplaySession) {
	sort.Slice(sessList, func(i, j int) bool {
		if sessList[i].UpdatedAt != sessList[j].UpdatedAt {
			return sessList[i].UpdatedAt > sessList[j].UpdatedAt
		}
		if sessList[i].Title != sessList[j].Title {
			return sessList[i].Title < sessList[j].Title
		}
		return sessList[i].Product < sessList[j].Product
	})
}

// collectSessions discovers sessions through collectors or built-in readers.
func printSessionProgress(msg string) {
	if fi, err := os.Stderr.Stat(); err == nil && (fi.Mode()&os.ModeCharDevice) != 0 {
		fmt.Fprintf(os.Stderr, "\r\033[K⏳ %s", msg)
	}
}

func clearSessionProgress() {
	if fi, err := os.Stderr.Stat(); err == nil && (fi.Mode()&os.ModeCharDevice) != 0 {
		fmt.Fprint(os.Stderr, "\r\033[K")
	}
}

func (m *SessionManager) collectSessions() (*RawReport, error) {
	report, err := collectNativeSessions()
	if err != nil {
		if !m.Runner.Quiet {
			clearSessionProgress()
		}
		return nil, err
	}
	if !m.Runner.Quiet {
		printSessionProgress("Resolving session timestamps...")
	}

	// Populate last-activity timestamps for chronological ordering across agent products.
	timeMap := loadSessionTimeMap()
	for i := range report.Sessions {
		s := &report.Sessions[i]
		if s.UpdatedAt == 0 {
			key := strings.ToLower(s.Product) + ":" + strings.ToLower(s.ID)
			if tMs, ok := timeMap[key]; ok {
				s.UpdatedAt = tMs
			}
		}
	}
	if !m.Runner.Quiet {
		clearSessionProgress()
	}

	return report, nil
}

// collectNativeSessions scans local agent indexes using lightweight built-in readers.
func collectNativeSessions() (*RawReport, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return nil, err
	}

	report := &RawReport{}
	recordMap := make(map[string]*RawSession)

	// 1. Codex sessions from state databases and session_index.jsonl.
	printSessionProgress("Loading Codex sessions...")
	codexHome := os.Getenv("CODEX_HOME")
	if codexHome == "" {
		codexHome = filepath.Join(home, ".codex")
	}

	if dbFiles, globErr := filepath.Glob(filepath.Join(codexHome, "state_*.sqlite")); globErr == nil {
		for _, dbFile := range dbFiles {
			out, qErr := querySQLiteReadOnly(dbFile, "SELECT id, title, cwd, COALESCE(updated_at_ms, updated_at * 1000) AS ts_ms FROM threads WHERE archived = 0")
			if qErr == nil {
				type row struct {
					ID    string `json:"id"`
					Title string `json:"title"`
					Cwd   string `json:"cwd"`
					TsMs  int64  `json:"ts_ms"`
				}
				var rows []row
				if json.Unmarshal(out, &rows) == nil {
					for _, r := range rows {
						var dirs []string
						if r.Cwd != "" {
							dirs = []string{r.Cwd}
						}
						addSession(recordMap, "Codex", r.ID, r.Title, dirs, r.TsMs)
					}
				}
			}
		}
	}

	// Check session_index.jsonl.
	idxFile := filepath.Join(codexHome, "session_index.jsonl")
	if fi, err := os.Stat(idxFile); err == nil && !fi.IsDir() {
		f, err := os.Open(idxFile)
		if err == nil {
			scanner := bufio.NewScanner(f)
			for scanner.Scan() {
				line := strings.TrimSpace(scanner.Text())
				if line == "" {
					continue
				}
				var entry struct {
					ID         string `json:"id"`
					ThreadName string `json:"thread_name"`
					UpdatedAt  string `json:"updated_at"`
				}
				if err := json.Unmarshal([]byte(line), &entry); err == nil && entry.ID != "" {
					tMs := parseTimeStr(entry.UpdatedAt)
					addSession(recordMap, "Codex", entry.ID, entry.ThreadName, nil, tMs)
				}
			}
			f.Close()
		}
	}

	// 2. Antigravity CLI sessions from conversation_summaries.db.
	printSessionProgress("Loading Antigravity sessions...")
	agyCLIPath := filepath.Join(home, ".gemini/antigravity-cli/conversation_summaries.db")
	if fi, err := os.Stat(agyCLIPath); err == nil && !fi.IsDir() {
		// Query a temporary SQLite snapshot in read-only mode.
		out, err := querySQLiteReadOnly(agyCLIPath, "SELECT conversation_id, title, workspace_uris, last_modified_time FROM conversation_summaries")
		if err == nil {
			type row struct {
				ConversationID   string `json:"conversation_id"`
				Title            string `json:"title"`
				WorkspaceURIs    string `json:"workspace_uris"`
				LastModifiedTime string `json:"last_modified_time"`
			}
			var rows []row
			if err := json.Unmarshal(out, &rows); err == nil {
				for _, r := range rows {
					var dirs []string
					if r.WorkspaceURIs != "" {
						_ = json.Unmarshal([]byte(r.WorkspaceURIs), &dirs)
					}
					tMs := parseTimeStr(r.LastModifiedTime)
					addSession(recordMap, "Antigravity", r.ConversationID, r.Title, dirs, tMs)
				}
			}
		}
	}

	// 3. Devin CLI sessions from sessions.db.
	printSessionProgress("Loading Devin sessions...")
	devinCLIPath := filepath.Join(home, ".local/share/devin/cli/sessions.db")
	if fi, err := os.Stat(devinCLIPath); err == nil && !fi.IsDir() {
		out, err := querySQLiteReadOnly(devinCLIPath, "SELECT id, title, working_directory, workspace_dirs, last_activity_at, created_at FROM sessions")
		if err == nil {
			type row struct {
				ID               string `json:"id"`
				Title            string `json:"title"`
				WorkingDirectory string `json:"working_directory"`
				WorkspaceDirs    string `json:"workspace_dirs"`
				LastActivityAt   int64  `json:"last_activity_at"`
				CreatedAt        int64  `json:"created_at"`
			}
			var rows []row
			if err := json.Unmarshal(out, &rows); err == nil {
				for _, r := range rows {
					dirs := []string{r.WorkingDirectory}
					if r.WorkspaceDirs != "" {
						var extra []string
						if err := json.Unmarshal([]byte(r.WorkspaceDirs), &extra); err == nil {
							dirs = append(dirs, extra...)
						}
					}
					ts := r.LastActivityAt
					if ts == 0 {
						ts = r.CreatedAt
					}
					tMs := normalizeTimestamp(ts)
					addSession(recordMap, "Devin", r.ID, r.Title, dirs, tMs)
				}
			}
		}
	}

	for _, s := range recordMap {
		report.Sessions = append(report.Sessions, *s)
	}

	return report, nil
}

func addSession(records map[string]*RawSession, product, id, title string, dirs []string, updatedAt int64) {
	if id == "" {
		return
	}
	key := product + ":" + id
	row, exists := records[key]
	if !exists {
		row = &RawSession{
			Product:   product,
			ID:        id,
			UpdatedAt: updatedAt,
		}
		records[key] = row
	}

	if row.Title == "" && title != "" {
		row.Title = title
	}
	if updatedAt > row.UpdatedAt {
		row.UpdatedAt = updatedAt
	}

	for _, d := range dirs {
		if d == "" {
			continue
		}
		norm := normalizeDir(d)
		already := false
		for _, ex := range row.Directories {
			if ex == norm {
				already = true
				break
			}
		}
		if !already {
			row.Directories = append(row.Directories, norm)
		}
	}
}

func normalizeDir(raw string) string {
	dir := raw
	if strings.HasPrefix(dir, "file://") {
		dir = strings.TrimPrefix(dir, "file://")
	}
	dir = filepath.Clean(dir)
	if dir != "/" {
		dir = strings.TrimRight(dir, "/\\")
	}
	return dir
}

// querySQLiteReadOnly creates a temporary snapshot and queries it with sqlite3 -readonly -json.
func querySQLiteReadOnly(dbPath, sql string) ([]byte, error) {
	tmpDir, err := os.MkdirTemp("", "am-session-sqlite-*")
	if err != nil {
		return nil, err
	}
	defer os.RemoveAll(tmpDir)

	tmpDB := filepath.Join(tmpDir, "state.db")
	data, err := os.ReadFile(dbPath)
	if err != nil {
		return nil, err
	}
	if err := os.WriteFile(tmpDB, data, 0600); err != nil {
		return nil, err
	}

	// Copy the WAL file when present.
	walPath := dbPath + "-wal"
	if walData, err := os.ReadFile(walPath); err == nil {
		_ = os.WriteFile(tmpDB+"-wal", walData, 0600)
	}

	cmd := exec.Command("sqlite3", "-readonly", "-json", "-cmd", ".timeout 1000", tmpDB, sql)
	return cmd.Output()
}

func parseTimeStr(raw string) int64 {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return 0
	}

	formats := []string{
		time.RFC3339Nano,
		time.RFC3339,
		"2006-01-02 15:04:05.999999-07:00",
		"2006-01-02 15:04:05.999999+00:00",
		"2006-01-02 15:04:05-07:00",
		"2006-01-02 15:04:05+00:00",
		"2006-01-02 15:04:05.999999",
		"2006-01-02 15:04:05",
	}

	for _, layout := range formats {
		if t, err := time.Parse(layout, raw); err == nil {
			return t.UnixMilli()
		}
	}
	return 0
}

func normalizeTimestamp(val int64) int64 {
	if val <= 0 {
		return 0
	}
	if val < 1e11 {
		return val * 1000
	}
	if val > 1e15 {
		return val / 1e6
	}
	return val
}

func loadSessionTimeMap() map[string]int64 {
	res := make(map[string]int64)
	home, err := os.UserHomeDir()
	if err != nil {
		return res
	}

	// 1. Antigravity: conversation_summaries.db
	agyDB := filepath.Join(home, ".gemini/antigravity-cli/conversation_summaries.db")
	if fi, err := os.Stat(agyDB); err == nil && !fi.IsDir() {
		out, err := querySQLiteReadOnly(agyDB, "SELECT conversation_id, last_modified_time FROM conversation_summaries")
		if err == nil {
			type agyRow struct {
				ConversationID   string `json:"conversation_id"`
				LastModifiedTime string `json:"last_modified_time"`
			}
			var rows []agyRow
			if err := json.Unmarshal(out, &rows); err == nil {
				for _, r := range rows {
					if r.ConversationID != "" && r.LastModifiedTime != "" {
						if tMs := parseTimeStr(r.LastModifiedTime); tMs > 0 {
							res["antigravity:"+strings.ToLower(r.ConversationID)] = tMs
						}
					}
				}
			}
		}
	}

	// 2. Codex: session_index.jsonl
	codexHome := os.Getenv("CODEX_HOME")
	if codexHome == "" {
		codexHome = filepath.Join(home, ".codex")
	}
	idxFile := filepath.Join(codexHome, "session_index.jsonl")
	if fi, err := os.Stat(idxFile); err == nil && !fi.IsDir() {
		if f, err := os.Open(idxFile); err == nil {
			scanner := bufio.NewScanner(f)
			for scanner.Scan() {
				line := strings.TrimSpace(scanner.Text())
				if line == "" {
					continue
				}
				var entry struct {
					ID        string `json:"id"`
					UpdatedAt string `json:"updated_at"`
				}
				if err := json.Unmarshal([]byte(line), &entry); err == nil && entry.ID != "" && entry.UpdatedAt != "" {
					if tMs := parseTimeStr(entry.UpdatedAt); tMs > 0 {
						res["codex:"+strings.ToLower(entry.ID)] = tMs
					}
				}
			}
			f.Close()
		}
	}

	// 3. Devin: sessions.db
	devinDB := filepath.Join(home, ".local/share/devin/cli/sessions.db")
	if fi, err := os.Stat(devinDB); err == nil && !fi.IsDir() {
		out, err := querySQLiteReadOnly(devinDB, "SELECT id, last_activity_at, created_at FROM sessions")
		if err == nil {
			type devinRow struct {
				ID             string `json:"id"`
				LastActivityAt int64  `json:"last_activity_at"`
				CreatedAt      int64  `json:"created_at"`
			}
			var rows []devinRow
			if err := json.Unmarshal(out, &rows); err == nil {
				for _, r := range rows {
					if r.ID != "" {
						ts := r.LastActivityAt
						if ts == 0 {
							ts = r.CreatedAt
						}
						if tMs := normalizeTimestamp(ts); tMs > 0 {
							res["devin:"+strings.ToLower(r.ID)] = tMs
						}
					}
				}
			}
		}
	}

	return res
}
