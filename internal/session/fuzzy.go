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
	FilteredTerms   []string            `json:"filtered_terms,omitempty"`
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
			"Given a user's search keyword or phrase, generate up to %d short, high-signal, specific related keywords, "+
			"compound phrases, CLI flags, error terms, or bilingual (English/Chinese) equivalents that could appear in coding session logs. "+
			"Do NOT output overly generic single words like \"command\", \"file\", \"code\", \"error\", \"run\", \"test\", \"config\", \"tool\", \"system\", \"output\", \"input\", \"命令\", \"文件\", \"代码\", \"错误\", \"系统\". "+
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

// genericExpandedStopwords 屏蔽联想扩展中极易产生全库噪音的泛化词（不影响用户原始查询词）
var genericExpandedStopwords = map[string]bool{
	"command": true, "commands": true, "cmd": true,
	"file": true, "files": true, "code": true,
	"error": true, "errors": true, "bug": true, "fix": true,
	"run": true, "test": true, "tests": true, "config": true,
	"tool": true, "tools": true, "system": true,
	"output": true, "input": true, "line": true, "lines": true,
	"message": true, "messages": true, "data": true, "text": true, "info": true,
	"path": true, "dir": true, "directory": true, "user": true,
	"session": true, "agent": true, "shell": true, "bash": true, "cli": true,
	"script": true, "log": true, "logs": true, "check": true, "update": true,
	"add": true, "get": true, "set": true, "list": true, "help": true,
	"命令": true, "文件": true, "代码": true, "错误": true, "运行": true,
	"测试": true, "配置": true, "工具": true, "系统": true, "输出": true,
	"输入": true, "日志": true, "信息": true, "路径": true, "目录": true,
}

func isNoisyExpandedTerm(low string) bool {
	if genericExpandedStopwords[low] {
		return true
	}
	// 单个 ASCII 字符过短，极易广泛误命中
	if len([]rune(low)) <= 1 {
		return true
	}
	return false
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
		if seen[low] || isNoisyExpandedTerm(low) {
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
		if opts.Interactive {
			opts.MaxCount = 200
		} else {
			opts.MaxCount = 5
		}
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
		TargetDir:       targetDir,
		AllDirs:         opts.AllDirs,
		SessionsScanned: len(candidates),
	}

	type sessionScanAccum struct {
		session        RawSession
		file           string
		timeStr        string
		termTitleMatch []bool
		termCounts     []int
		termSnippets   [][]SnippetMatch
	}

	numTerms := len(terms)
	docFreq := make([]int, numTerms)
	totalTermHits := make([]int, numTerms)
	accums := make([]sessionScanAccum, 0, len(candidates))

	for _, s := range candidates {
		acc := sessionScanAccum{
			session:        s,
			termTitleMatch: make([]bool, numTerms),
			termCounts:     make([]int, numTerms),
			termSnippets:   make([][]SnippetMatch, numTerms),
		}
		if s.UpdatedAt > 0 {
			acc.timeStr = formatSessionTime(s.UpdatedAt)
		}

		titleLower := strings.ToLower(strings.TrimSpace(s.Title))
		for i, lowTerm := range lowerTerms {
			if strings.Contains(titleLower, lowTerm) {
				acc.termTitleMatch[i] = true
				acc.termCounts[i]++
			}
		}

		files := findSessionFiles(home, s, codexFileIndex)
		for _, fpath := range files {
			if acc.file == "" {
				acc.file = fpath
			}
			fCounts, fSnippets := fuzzyScanFile(fpath, terms, lowerTerms, opts.MaxCount, opts.ContextLen)
			for i := 0; i < numTerms; i++ {
				acc.termCounts[i] += fCounts[i]
				if len(acc.termSnippets[i]) < opts.MaxCount && len(fSnippets[i]) > 0 {
					need := opts.MaxCount - len(acc.termSnippets[i])
					if need > len(fSnippets[i]) {
						need = len(fSnippets[i])
					}
					acc.termSnippets[i] = append(acc.termSnippets[i], fSnippets[i][:need]...)
				}
			}
		}

		anyHit := false
		for i := 0; i < numTerms; i++ {
			if acc.termCounts[i] > 0 {
				anyHit = true
				docFreq[i]++
				totalTermHits[i] += acc.termCounts[i]
			}
		}
		if anyHit {
			accums = append(accums, acc)
		}
	}

	// 过滤命中范围过广的扩展词（保留用户原始查询词 terms[0]）
	keptTerm := make([]bool, numTerms)
	keptTerm[0] = true
	report.ExpandedTerms = append(report.ExpandedTerms, terms[0])
	for i := 1; i < numTerms; i++ {
		if isBroadExpandedTerm(len(candidates), docFreq[i], totalTermHits[i]) {
			report.FilteredTerms = append(report.FilteredTerms, terms[i])
			continue
		}
		keptTerm[i] = true
		report.ExpandedTerms = append(report.ExpandedTerms, terms[i])
	}

	for _, acc := range accums {
		sessMatch := FuzzySessionMatch{
			SessionMatch: SessionMatch{
				Product:     acc.session.Product,
				ID:          acc.session.ID,
				Title:       strings.TrimSpace(acc.session.Title),
				Directories: acc.session.Directories,
				UpdatedAt:   acc.session.UpdatedAt,
				TimeStr:     acc.timeStr,
				File:        acc.file,
			},
		}

		var matchedList []string
		seenLine := make(map[int]bool)
		var mergedSnippets []SnippetMatch

		for i := 0; i < numTerms; i++ {
			if !keptTerm[i] || acc.termCounts[i] == 0 {
				continue
			}
			matchedList = append(matchedList, terms[i])
			if acc.termTitleMatch[i] {
				sessMatch.TitleMatch = true
			}
			sessMatch.TotalCount += acc.termCounts[i]
			for _, sn := range acc.termSnippets[i] {
				if !seenLine[sn.LineNum] {
					seenLine[sn.LineNum] = true
					mergedSnippets = append(mergedSnippets, sn)
				}
			}
		}

		if len(matchedList) == 0 {
			continue
		}

		sort.Slice(mergedSnippets, func(i, j int) bool {
			return mergedSnippets[i].LineNum < mergedSnippets[j].LineNum
		})
		if len(mergedSnippets) > opts.MaxCount {
			mergedSnippets = mergedSnippets[:opts.MaxCount]
		}

		sessMatch.MatchedTerms = matchedList
		sessMatch.Matches = mergedSnippets
		report.Matches = append(report.Matches, sessMatch)
		report.TotalMatches += sessMatch.TotalCount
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

// isBroadExpandedTerm 判断扩展词是否在会话库中命中过于广泛（文档频率过高或单会话命中共现爆炸）
func isBroadExpandedTerm(sessionsScanned, docFreq, totalHits int) bool {
	if docFreq == 0 {
		return false
	}
	if sessionsScanned >= 4 && docFreq >= 3 && docFreq*10 >= sessionsScanned*6 {
		return true
	}
	if sessionsScanned >= 6 && docFreq*2 >= sessionsScanned {
		return true
	}
	if docFreq >= 2 && totalHits/docFreq >= 100 {
		return true
	}
	return false
}

func fuzzyScanFile(path string, terms, lowerTerms []string, limit, contextLen int) ([]int, [][]SnippetMatch) {
	numTerms := len(terms)
	termCounts := make([]int, numTerms)
	termSnippets := make([][]SnippetMatch, numTerms)

	f, err := os.Open(path)
	if err != nil {
		return termCounts, termSnippets
	}
	defer f.Close()

	reader := bufio.NewReaderSize(f, 64*1024)
	lineNum := 0

	for {
		line, err := reader.ReadString('\n')
		if len(line) > 0 {
			lineNum++
			lineLower := strings.ToLower(line)

			for i, lowTerm := range lowerTerms {
				if idx := strings.Index(lineLower, lowTerm); idx != -1 {
					termCounts[i]++
					if limit < 0 || len(termSnippets[i]) < limit {
						snippet := extractSnippet(line, idx, len(terms[i]), contextLen)
						termSnippets[i] = append(termSnippets[i], SnippetMatch{
							LineNum: lineNum,
							Snippet: highlightKeyword(snippet, terms[i]),
							Raw:     strings.TrimSpace(snippet),
						})
					}
				}
			}
		}

		if err != nil {
			break
		}
	}

	return termCounts, termSnippets
}

func printFuzzyReport(report FuzzyReport, opts FuzzyOptions, home string) {
	scopeLabel := "all workspaces"
	if !report.AllDirs && report.TargetDir != "" {
		scopeLabel = compactPath(report.TargetDir, home)
	}

	fmt.Printf("🧠 Fuzzy query: %s  (model: %s)\n", ui.Cyan(report.Query), report.Model)
	fmt.Printf("   Expanded terms (%d): %s\n", len(report.ExpandedTerms), strings.Join(report.ExpandedTerms, ", "))
	if len(report.FilteredTerms) > 0 {
		fmt.Printf("   %s\n", ui.Dim("Filtered overly broad terms: "+strings.Join(report.FilteredTerms, ", ")))
	}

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
