package session

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"regexp"
	"sort"
	"strings"
	"time"

	"agents_management/internal/config"
	"agents_management/internal/ui"
)

// FuzzyOptions 保存 session fuzzy 命令的参数与过滤配置
type FuzzyOptions struct {
	Query        string                        // 自然语言查询或关键词 (必填)
	TargetDir    string                        // 目标工程路径 (为空则默认为当前工程，若是 --all 则忽略)
	AllDirs      bool                          // 是否搜索全系统所有会话
	Product      string                        // 过滤特定 Agent ("Codex", "Antigravity", "Devin")
	MaxCount     int                           // 每个会话最多显示的匹配条数 (默认 5)
	ContextLen   int                           // 匹配词前后的上下文长度 (默认 60 字符)
	ListOnly     bool                          // 仅列出匹配的会话概要 (-l)
	JSON         bool                          // JSON 格式化输出
	Interactive  bool                          // 是否进入交互式 TUI 浏览模式 (--interactive / --tui)
	OllamaConfig *config.EffectiveOllamaConfig // 可选配置覆盖 (为空时自动从 config.Manager 读取)
}

// FuzzySessionMatch 记录单个会话的模糊匹配结果及命中的扩展词
type FuzzySessionMatch struct {
	SessionMatch
	MatchedTerms []string `json:"matched_terms"`
}

// FuzzyReport 对应 session fuzzy 的完整输出结构
type FuzzyReport struct {
	Query           string              `json:"query"`
	Model           string              `json:"model"`
	ExpandedTerms   []string            `json:"expanded_terms"`
	TargetDir       string              `json:"target_dir,omitempty"`
	AllDirs         bool                `json:"all_dirs"`
	SessionsScanned int                 `json:"sessions_scanned"`
	SessionsMatched int                 `json:"sessions_matched"`
	TotalMatches    int                 `json:"total_matches"`
	Matches         []FuzzySessionMatch `json:"matches"`
}

type ollamaTagsResponse struct {
	Models []struct {
		Name string `json:"name"`
	} `json:"models"`
}

type ollamaChatMessage struct {
	Role    string `json:"role"`
	Content string `json:"content"`
}

type ollamaChatRequest struct {
	Model    string              `json:"model"`
	Messages []ollamaChatMessage `json:"messages"`
	Stream   bool                `json:"stream"`
	Think    bool                `json:"think"`
}

type ollamaChatResponse struct {
	Message ollamaChatMessage `json:"message"`
	Error   string            `json:"error,omitempty"`
}

var thinkBlockRe = regexp.MustCompile(`(?s)<think>.*?</think>`)

// fetchOllamaModels 查询本地 Ollama 服务可用模型列表
func fetchOllamaModels(ctx context.Context, client *http.Client, baseURL string) ([]string, error) {
	url := strings.TrimRight(baseURL, "/") + "/api/tags"
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
	if err != nil {
		return nil, err
	}
	resp, err := client.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		body, _ := io.ReadAll(io.LimitReader(resp.Body, 512))
		return nil, fmt.Errorf("HTTP %d from %s: %s", resp.StatusCode, url, strings.TrimSpace(string(body)))
	}

	var parsed ollamaTagsResponse
	if err := json.NewDecoder(resp.Body).Decode(&parsed); err != nil {
		return nil, err
	}

	names := make([]string, 0, len(parsed.Models))
	for _, m := range parsed.Models {
		if n := strings.TrimSpace(m.Name); n != "" {
			names = append(names, n)
		}
	}
	return names, nil
}

// ExpandKeywordsWithOllama 调用 Ollama 对用户查询进行关键词与同义/关联概念扩展
func ExpandKeywordsWithOllama(ctx context.Context, cfg config.EffectiveOllamaConfig, query string) ([]string, error) {
	timeoutSec := cfg.TimeoutSec
	if timeoutSec <= 0 {
		timeoutSec = config.DefaultOllamaTimeoutSec
	}
	client := &http.Client{Timeout: time.Duration(timeoutSec) * time.Second}
	return expandKeywordsWithOllama(ctx, client, cfg, query)
}

func expandKeywordsWithOllama(ctx context.Context, client *http.Client, cfg config.EffectiveOllamaConfig, query string) ([]string, error) {
	q := strings.TrimSpace(query)
	if q == "" {
		return nil, errors.New("search query cannot be empty")
	}

	baseURL := strings.TrimRight(strings.TrimSpace(cfg.URL), "/")
	if baseURL == "" {
		baseURL = config.DefaultOllamaURL
	}
	maxTerms := cfg.FuzzyMaxTerms
	if maxTerms <= 0 {
		maxTerms = config.DefaultFuzzyMaxTerms
	}

	if strings.TrimSpace(cfg.Model) == "" {
		models, err := fetchOllamaModels(ctx, client, baseURL)
		if err != nil {
			return nil, fmt.Errorf("ollama-model is not configured. Run 'am config ollama-model <model>' to set one (failed to list models from %s: %v)", baseURL, err)
		}
		if len(models) == 0 {
			return nil, fmt.Errorf("ollama-model is not configured and no local models were found at %s. Pull a model with 'ollama pull <model>' and run 'am config ollama-model <model>'", baseURL)
		}
		return nil, fmt.Errorf("ollama-model is not configured. Run 'am config ollama-model <model>' to set one.\nAvailable local models at %s:\n  - %s", baseURL, strings.Join(models, "\n  - "))
	}

	sysPrompt := fmt.Sprintf(
		"You are a search query expander for developer coding-agent session transcripts. "+
			"Given a user's search keyword or phrase, generate up to %d short, high-signal related keywords, "+
			"technical synonyms, CLI flags, error terms, or bilingual (English/Chinese) equivalents that could appear in coding session logs. "+
			"Output ONLY a valid JSON array of strings, with no explanation or markdown prose.",
		maxTerms,
	)

	reqBody := ollamaChatRequest{
		Model: cfg.Model,
		Messages: []ollamaChatMessage{
			{Role: "system", Content: sysPrompt},
			{Role: "user", Content: q},
		},
		Stream: false,
		Think:  cfg.Thinking,
	}

	payload, err := json.Marshal(reqBody)
	if err != nil {
		return nil, err
	}

	endpoint := baseURL + "/api/chat"
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(payload))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/json")

	resp, err := client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("failed to connect to Ollama at %s: %w", baseURL, err)
	}
	defer resp.Body.Close()

	bodyBytes, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return nil, fmt.Errorf("failed to read Ollama response: %w", err)
	}

	if resp.StatusCode != http.StatusOK {
		var errResp ollamaChatResponse
		if json.Unmarshal(bodyBytes, &errResp) == nil && errResp.Error != "" {
			return nil, fmt.Errorf("Ollama error (%s, HTTP %d): %s", cfg.Model, resp.StatusCode, errResp.Error)
		}
		return nil, fmt.Errorf("Ollama returned HTTP %d from %s: %s", resp.StatusCode, endpoint, strings.TrimSpace(string(bodyBytes)))
	}

	var chatResp ollamaChatResponse
	if err := json.Unmarshal(bodyBytes, &chatResp); err != nil {
		return nil, fmt.Errorf("invalid JSON response from Ollama: %w", err)
	}
	if chatResp.Error != "" {
		return nil, fmt.Errorf("Ollama error: %s", chatResp.Error)
	}

	expanded, err := parseExpandedTerms(chatResp.Message.Content)
	if err != nil {
		return nil, fmt.Errorf("failed to parse expanded keywords from Ollama model %q: %w", cfg.Model, err)
	}

	return mergeAndLimitTerms(q, expanded, maxTerms), nil
}

func parseExpandedTerms(raw string) ([]string, error) {
	cleaned := thinkBlockRe.ReplaceAllString(raw, "")
	cleaned = strings.TrimSpace(cleaned)

	// 剥离可能的 Markdown 代码块围栏
	if strings.HasPrefix(cleaned, "```") {
		if idx := strings.Index(cleaned, "\n"); idx != -1 {
			cleaned = cleaned[idx+1:]
		}
		if endIdx := strings.LastIndex(cleaned, "```"); endIdx != -1 {
			cleaned = cleaned[:endIdx]
		}
		cleaned = strings.TrimSpace(cleaned)
	}

	// 尝试提取最外层 JSON 数组
	if start := strings.Index(cleaned, "["); start != -1 {
		if end := strings.LastIndex(cleaned, "]"); end > start {
			candidate := cleaned[start : end+1]
			var arr []string
			if err := json.Unmarshal([]byte(candidate), &arr); err == nil {
				return arr, nil
			}
		}
	}

	var direct []string
	if err := json.Unmarshal([]byte(cleaned), &direct); err == nil {
		return direct, nil
	}

	return nil, fmt.Errorf("expected JSON array of strings, got: %q", truncateSnippetRaw(cleaned, 120))
}

func truncateSnippetRaw(s string, max int) string {
	r := []rune(s)
	if len(r) <= max {
		return s
	}
	return string(r[:max]) + "..."
}

func shortSessionID(id string) string {
	if len(id) > 8 {
		return id[:8]
	}
	return id
}

func mergeAndLimitTerms(original string, expanded []string, maxExpanded int) []string {
	seen := make(map[string]bool)
	result := make([]string, 0, 1+maxExpanded)

	origTrimmed := strings.TrimSpace(original)
	if origTrimmed != "" {
		seen[strings.ToLower(origTrimmed)] = true
		result = append(result, origTrimmed)
	}

	added := 0
	for _, t := range expanded {
		trimmed := strings.TrimSpace(t)
		if trimmed == "" {
			continue
		}
		low := strings.ToLower(trimmed)
		if seen[low] {
			continue
		}
		seen[low] = true
		result = append(result, trimmed)
		added++
		if added >= maxExpanded {
			break
		}
	}
	return result
}

// Fuzzy 使用本地 Ollama 进行关键词联想，并在本地 Agent 会话记录中执行多词匹配与排序检索
func (m *SessionManager) Fuzzy(opts FuzzyOptions) error {
	query := strings.TrimSpace(opts.Query)
	if query == "" {
		return errors.New("search query cannot be empty")
	}

	if opts.MaxCount <= 0 {
		opts.MaxCount = 5
	}
	if opts.ContextLen <= 0 {
		opts.ContextLen = 60
	}

	var effCfg config.EffectiveOllamaConfig
	if opts.OllamaConfig != nil {
		effCfg = *opts.OllamaConfig
	} else {
		cfgMgr, err := config.New()
		if err != nil {
			return fmt.Errorf("failed to initialize config manager: %w", err)
		}
		loaded, err := cfgMgr.GetOllamaConfig()
		if err != nil {
			return fmt.Errorf("failed to load Ollama config: %w", err)
		}
		effCfg = loaded
	}

	terms, err := ExpandKeywordsWithOllama(context.Background(), effCfg, query)
	if err != nil {
		return err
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

	rawReport, err := m.collectSessions()
	if err != nil {
		return fmt.Errorf("failed to collect local agent sessions: %w", err)
	}

	prodFilter := strings.ToLower(strings.TrimSpace(opts.Product))
	var candidates []RawSession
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
		candidates = append(candidates, s)
	}

	home, _ := os.UserHomeDir()
	codexFileIndex := buildCodexRolloutIndex(home)

	lowerTerms := make([]string, len(terms))
	for i, t := range terms {
		lowerTerms[i] = strings.ToLower(t)
	}

	report := FuzzyReport{
		Query:           query,
		Model:           effCfg.Model,
		ExpandedTerms:   terms,
		TargetDir:       targetDir,
		AllDirs:         opts.AllDirs,
		SessionsScanned: len(candidates),
	}

	for _, s := range candidates {
		sessMatch := FuzzySessionMatch{
			SessionMatch: SessionMatch{
				Product:     s.Product,
				ID:          s.ID,
				Title:       strings.TrimSpace(s.Title),
				Directories: s.Directories,
				UpdatedAt:   s.UpdatedAt,
			},
		}
		if s.UpdatedAt > 0 {
			sessMatch.TimeStr = formatSessionTime(s.UpdatedAt)
		}

		matchedTermsMap := make(map[string]bool)
		titleLower := strings.ToLower(sessMatch.Title)
		for i, lowTerm := range lowerTerms {
			if strings.Contains(titleLower, lowTerm) {
				sessMatch.TitleMatch = true
				sessMatch.TotalCount++
				matchedTermsMap[terms[i]] = true
			}
		}

		files := findSessionFiles(home, s, codexFileIndex)
		for _, fpath := range files {
			if sessMatch.File == "" {
				sessMatch.File = fpath
			}
			matches, totalInFile, fileTerms := fuzzyScanFile(fpath, terms, lowerTerms, opts.MaxCount-len(sessMatch.Matches), opts.ContextLen)
			sessMatch.TotalCount += totalInFile
			sessMatch.Matches = append(sessMatch.Matches, matches...)
			for _, ft := range fileTerms {
				matchedTermsMap[ft] = true
			}
		}

		if len(matchedTermsMap) > 0 {
			matchedList := make([]string, 0, len(matchedTermsMap))
			for _, t := range terms {
				if matchedTermsMap[t] {
					matchedList = append(matchedList, t)
				}
			}
			sessMatch.MatchedTerms = matchedList
			report.Matches = append(report.Matches, sessMatch)
			report.TotalMatches += sessMatch.TotalCount
		}
	}

	report.SessionsMatched = len(report.Matches)

	// 按 命中不同扩展词数量降序 -> 总命中次数降序 -> 更新时间降序
	sort.Slice(report.Matches, func(i, j int) bool {
		if len(report.Matches[i].MatchedTerms) != len(report.Matches[j].MatchedTerms) {
			return len(report.Matches[i].MatchedTerms) > len(report.Matches[j].MatchedTerms)
		}
		if report.Matches[i].TotalCount != report.Matches[j].TotalCount {
			return report.Matches[i].TotalCount > report.Matches[j].TotalCount
		}
		return report.Matches[i].UpdatedAt > report.Matches[j].UpdatedAt
	})

	if opts.JSON {
		data, err := json.MarshalIndent(report, "", "  ")
		if err != nil {
			return err
		}
		fmt.Println(string(data))
		return nil
	}

	if opts.Interactive {
		grepMatches := make([]SessionMatch, 0, len(report.Matches))
		for _, fm := range report.Matches {
			grepMatches = append(grepMatches, fm.SessionMatch)
		}
		grepReport := GrepReport{
			Keyword:         query,
			TargetDir:       report.TargetDir,
			AllDirs:         report.AllDirs,
			SessionsScanned: report.SessionsScanned,
			SessionsMatched: report.SessionsMatched,
			TotalMatches:    report.TotalMatches,
			Matches:         grepMatches,
		}
		grepOpts := GrepOptions{
			Keyword:     query,
			TargetDir:   opts.TargetDir,
			AllDirs:     opts.AllDirs,
			Product:     opts.Product,
			MaxCount:    opts.MaxCount,
			ContextLen:  opts.ContextLen,
			ListOnly:    opts.ListOnly,
			Interactive: true,
		}
		return RunTUI(grepReport, grepOpts)
	}

	printFuzzyReport(report, opts, home)
	return nil
}

func fuzzyScanFile(path string, terms, lowerTerms []string, limit, contextLen int) ([]SnippetMatch, int, []string) {
	f, err := os.Open(path)
	if err != nil {
		return nil, 0, nil
	}
	defer f.Close()

	reader := bufio.NewReaderSize(f, 64*1024)
	var matches []SnippetMatch
	totalCount := 0
	lineNum := 0
	termHit := make([]bool, len(terms))

	for {
		line, err := reader.ReadString('\n')
		if len(line) > 0 {
			lineNum++
			lineLower := strings.ToLower(line)

			firstIdx := -1
			firstTerm := ""
			lineMatched := false
			for i, lowTerm := range lowerTerms {
				if idx := strings.Index(lineLower, lowTerm); idx != -1 {
					lineMatched = true
					termHit[i] = true
					if firstIdx == -1 || idx < firstIdx {
						firstIdx = idx
						firstTerm = terms[i]
					}
				}
			}

			if lineMatched {
				totalCount++
				if limit < 0 || len(matches) < limit {
					snippet := extractSnippet(line, firstIdx, len(firstTerm), contextLen)
					matches = append(matches, SnippetMatch{
						LineNum: lineNum,
						Snippet: highlightKeyword(snippet, firstTerm),
						Raw:     strings.TrimSpace(snippet),
					})
				}
			}
		}

		if err != nil {
			break
		}
	}

	var hitTerms []string
	for i, hit := range termHit {
		if hit {
			hitTerms = append(hitTerms, terms[i])
		}
	}
	return matches, totalCount, hitTerms
}

func printFuzzyReport(report FuzzyReport, opts FuzzyOptions, home string) {
	scopeLabel := "all workspaces"
	if !report.AllDirs && report.TargetDir != "" {
		scopeLabel = compactPath(report.TargetDir, home)
	}

	fmt.Printf("🧠 Fuzzy query: %s  (model: %s)\n", ui.Cyan(report.Query), report.Model)
	fmt.Printf("   Expanded terms (%d): %s\n", len(report.ExpandedTerms), strings.Join(report.ExpandedTerms, ", "))

	if report.SessionsMatched == 0 {
		fmt.Printf("ℹ️  No sessions matched in %s (%d sessions scanned).\n", scopeLabel, report.SessionsScanned)
		return
	}

	fmt.Printf("🔍 Matched %d/%d sessions (%d total hits) in %s:\n\n",
		report.SessionsMatched, report.SessionsScanned, report.TotalMatches, scopeLabel)

	for _, sm := range report.Matches {
		badge := ui.Cyan(fmt.Sprintf("[%s]", sm.Product))
		title := sm.Title
		if title == "" {
			title = "(untitled)"
		}
		timePart := ""
		if sm.TimeStr != "" {
			timePart = ui.Dim(" · " + sm.TimeStr)
		}

		fmt.Printf("%s %s %s  (%d hits, terms: %s)%s\n",
			badge,
			ui.Dim(shortSessionID(sm.ID)),
			title,
			sm.TotalCount,
			ui.Green(strings.Join(sm.MatchedTerms, ", ")),
			timePart,
		)

		if opts.ListOnly {
			if sm.File != "" {
				fmt.Printf("   %s\n", ui.Dim(compactPath(sm.File, home)))
			}
			continue
		}

		if sm.File != "" {
			fmt.Printf("   %s\n", ui.Dim(compactPath(sm.File, home)))
		}
		for _, m := range sm.Matches {
			fmt.Printf("   %s %s\n", ui.Dim(fmt.Sprintf("L%d:", m.LineNum)), m.Snippet)
		}
		if sm.TotalCount > len(sm.Matches) {
			extra := sm.TotalCount - len(sm.Matches)
			if sm.TitleMatch {
				extra--
			}
			if extra > 0 {
				fmt.Printf("   %s\n", ui.Dim(fmt.Sprintf("... (%d more matches)", extra)))
			}
		}
		fmt.Println()
	}
}
