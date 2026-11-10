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

	"agents_management/internal/runner"
	"agents_management/internal/workspace"
)

// RawSession 对应底层扫描器返回的单个会话记录
type RawSession struct {
	Product     string   `json:"product"`
	ID          string   `json:"id"`
	Title       string   `json:"title"`
	Directories []string `json:"directories"`
}

// RawReport 对应底层扫描器返回的完整报告
type RawReport struct {
	Sessions []RawSession `json:"sessions"`
	Errors   []string     `json:"errors"`
}

// DisplaySession 用于前端/终端合并同产品、同标题后的展示条目
type DisplaySession struct {
	Product     string   `json:"product"`
	Title       string   `json:"title"`
	IDs         []string `json:"ids"`
	Directories []string `json:"directories"`
}

// SessionOptions 保存 session 命令的过滤与展示配置
type SessionOptions struct {
	TargetDir string // 目标工程路径 (为空则默认为当前工程，若是 --all 则忽略)
	AllDirs   bool   // 是否扫描并输出全部工程目录
	Product   string // 过滤特定 Agent ("Codex", "Antigravity", "Devin")
	Query     string // 关键词搜索 (标题、ID、目录、Agent)
	JSON      bool   // JSON 格式化输出
}

// SessionManager 提供本地只读会话检索与聚合
type SessionManager struct {
	Runner *runner.Runner
	WS     *workspace.Info
}

// New 创建 SessionManager
func New(r *runner.Runner, ws *workspace.Info) *SessionManager {
	return &SessionManager{
		Runner: r,
		WS:     ws,
	}
}

// List 执行会话检索与报告输出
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

	// 规范化 targetDir
	if targetDir != "" {
		targetDir = normalizeDir(targetDir)
	}

	// 过滤与聚合
	queryLower := strings.ToLower(strings.TrimSpace(opts.Query))
	prodFilter := strings.ToLower(strings.TrimSpace(opts.Product))

	// 目录映射 -> Map[key]DisplaySession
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
			title = "无标题"
		}

		for _, d := range dirs {
			normD := normalizeDir(d)

			// 若指定了目标工程目录且非 --all，仅展示与目标目录相关的会话
			if !opts.AllDirs && targetDir != "" {
				if normD != targetDir {
					continue
				}
			}

			// 关键词搜索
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
			} else {
				group[key] = &DisplaySession{
					Product:     s.Product,
					Title:       title,
					IDs:         []string{s.ID},
					Directories: s.Directories,
				}
			}
		}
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
			sort.Slice(sessList, func(i, j int) bool {
				if sessList[i].Product != sessList[j].Product {
					return sessList[i].Product < sessList[j].Product
				}
				return sessList[i].Title < sessList[j].Title
			})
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

	// 终端人类可读输出
	if !opts.AllDirs && targetDir != "" {
		group, exists := dirGroups[targetDir]
		if !exists || len(group) == 0 {
			fmt.Printf("📂 Project: %s\n", targetDir)
			fmt.Println("ℹ️  No matching local Agent sessions found for this directory.")
			fmt.Println("💡 Tip: Use 'am sessions --all' to inspect all discovered directories across your system.")
			return nil
		}

		var sessList []*DisplaySession
		prodSet := make(map[string]bool)
		for _, s := range group {
			sessList = append(sessList, s)
			prodSet[s.Product] = true
		}
		sort.Slice(sessList, func(i, j int) bool {
			if sessList[i].Product != sessList[j].Product {
				return sessList[i].Product < sessList[j].Product
			}
			return sessList[i].Title < sessList[j].Title
		})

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
			fmt.Printf("                ID: %s\n\n", idStr)
		}
		return nil
	}

	// --all 模式：按目录展示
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
		sort.Slice(sessList, func(i, j int) bool {
			if sessList[i].Product != sessList[j].Product {
				return sessList[i].Product < sessList[j].Product
			}
			return sessList[i].Title < sessList[j].Title
		})

		dirTitle := d
		if dirTitle == "" {
			dirTitle = "(未关联目录)"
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
			fmt.Printf("   - [%-11s] %-50s (ID: %s)\n", s.Product, s.Title, idStr)
		}
		fmt.Println()
	}

	return nil
}

// collectSessions 统一探测并调用底层扫描工具或内置收集器
func (m *SessionManager) collectSessions() (*RawReport, error) {
	// 1. 优先寻找 mtb-agent 可执行文件 (MultiToolsBox 的原生后端)
	binPath := findMTBAgentExecutable()
	if binPath != "" {
		cmd := exec.Command(binPath, "directories", "--rpc")
		stdout, err := cmd.StdoutPipe()
		if err == nil && cmd.Start() == nil {
			var lastResult *RawReport
			reader := bufio.NewReaderSize(stdout, 1024*1024)
			for {
				line, rErr := reader.ReadString('\n')
				if strings.Contains(line, `"type":"result"`) {
					type RPCMsg struct {
						Type  string    `json:"type"`
						Value RawReport `json:"value"`
					}
					var msg RPCMsg
					if jsonErr := json.Unmarshal([]byte(line), &msg); jsonErr == nil {
						lastResult = &msg.Value
					}
				}
				if rErr != nil {
					break
				}
			}
			_ = cmd.Wait()
			if lastResult != nil {
				return lastResult, nil
			}
		}
	}

	// 2. 回退机制：原生 Go 轻量级只读提取
	return collectNativeSessions()
}

func findMTBAgentExecutable() string {
	if p := os.Getenv("MTB_AGENT_BIN"); p != "" {
		if fi, err := os.Stat(p); err == nil && !fi.IsDir() {
			return p
		}
	}

	if p, err := exec.LookPath("mtb-agent"); err == nil {
		return p
	}

	home, err := os.UserHomeDir()
	if err != nil {
		return ""
	}

	candidates := []string{
		filepath.Join(home, "Works/2-scripts/quicktool/multi-tools-box/target/release/mtb-agent"),
		filepath.Join(home, "Works/2-scripts/quicktool/multi-tools-box/target/debug/mtb-agent"),
		filepath.Join(home, "Library/Application Support/MultiToolsBox/mtb-agent"),
		filepath.Join(home, ".local/bin/mtb-agent"),
	}

	for _, c := range candidates {
		if fi, err := os.Stat(c); err == nil && !fi.IsDir() {
			return c
		}
	}

	return ""
}

// collectNativeSessions 在无 mtb-agent 独立二进制时提供的纯 Go 内置轻量级扫描兜底
func collectNativeSessions() (*RawReport, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return nil, err
	}

	report := &RawReport{}
	recordMap := make(map[string]*RawSession)

	// 1. Codex sessions (通过 ~/.codex/state_*.sqlite 及 session_index.jsonl)
	codexHome := os.Getenv("CODEX_HOME")
	if codexHome == "" {
		codexHome = filepath.Join(home, ".codex")
	}

	// 检查 session_index.jsonl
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
				}
				if err := json.Unmarshal([]byte(line), &entry); err == nil && entry.ID != "" {
					addSession(recordMap, "Codex", entry.ID, entry.ThreadName, nil)
				}
			}
			f.Close()
		}
	}

	// 2. Antigravity CLI (通过 ~/.gemini/antigravity-cli/conversation_summaries.db)
	agyCLIPath := filepath.Join(home, ".gemini/antigravity-cli/conversation_summaries.db")
	if fi, err := os.Stat(agyCLIPath); err == nil && !fi.IsDir() {
		// 使用只读 sqlite3 临时快照查询
		out, err := querySQLiteReadOnly(agyCLIPath, "SELECT conversation_id, title, workspace_uris FROM conversation_summaries")
		if err == nil {
			type row struct {
				ConversationID string `json:"conversation_id"`
				Title          string `json:"title"`
				WorkspaceURIs  string `json:"workspace_uris"`
			}
			var rows []row
			if err := json.Unmarshal(out, &rows); err == nil {
				for _, r := range rows {
					var dirs []string
					if r.WorkspaceURIs != "" {
						_ = json.Unmarshal([]byte(r.WorkspaceURIs), &dirs)
					}
					addSession(recordMap, "Antigravity", r.ConversationID, r.Title, dirs)
				}
			}
		}
	}

	// 3. Devin CLI (通过 ~/.local/share/devin/cli/sessions.db)
	devinCLIPath := filepath.Join(home, ".local/share/devin/cli/sessions.db")
	if fi, err := os.Stat(devinCLIPath); err == nil && !fi.IsDir() {
		out, err := querySQLiteReadOnly(devinCLIPath, "SELECT id, title, working_directory, workspace_dirs FROM sessions")
		if err == nil {
			type row struct {
				ID               string `json:"id"`
				Title            string `json:"title"`
				WorkingDirectory string `json:"working_directory"`
				WorkspaceDirs    string `json:"workspace_dirs"`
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
					addSession(recordMap, "Devin", r.ID, r.Title, dirs)
				}
			}
		}
	}

	for _, s := range recordMap {
		report.Sessions = append(report.Sessions, *s)
	}

	return report, nil
}

func addSession(records map[string]*RawSession, product, id, title string, dirs []string) {
	if id == "" {
		return
	}
	key := product + ":" + id
	row, exists := records[key]
	if !exists {
		row = &RawSession{
			Product: product,
			ID:      id,
		}
		records[key] = row
	}

	if row.Title == "" && title != "" {
		row.Title = title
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

// querySQLiteReadOnly 创建临时快照执行 sqlite3 -readonly -json 查询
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

	// 复制 wal 文件 (若存在)
	walPath := dbPath + "-wal"
	if walData, err := os.ReadFile(walPath); err == nil {
		_ = os.WriteFile(tmpDB+"-wal", walData, 0600)
	}

	cmd := exec.Command("sqlite3", "-readonly", "-json", "-cmd", ".timeout 1000", tmpDB, sql)
	return cmd.Output()
}
