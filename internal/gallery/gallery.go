package gallery

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"html"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"

	"agents_management/internal/ui"
)

// DefaultSummaryLen 默认提取的文档摘要最大字符数 (按 rune 计算)
const DefaultSummaryLen = 200

// DocType 定义 gallery 支持的资产类型
type DocType string

const (
	TypeMD   DocType = "md"
	TypeHTML DocType = "html"
	TypePDF  DocType = "pdf"
	TypeSite DocType = "site"
)

// GalleryItem 记录仓库内单个文档或站点的索引与摘要信息
type GalleryItem struct {
	Type       DocType `json:"type"`
	DocRelPath string  `json:"doc_rel_path"`
	Title      string  `json:"title"`
	Summary    string  `json:"summary"`
	SiteCmd    string  `json:"site_cmd,omitempty"`
	Hash       string  `json:"hash"`
	UpdatedAt  string  `json:"updated_at"`
}

// RepoGallery 记录单个仓库（相对于 ~/Works/）的完整文档索引
type RepoGallery struct {
	RepoRelPath string        `json:"repo_rel_path"`
	UpdatedAt   string        `json:"updated_at"`
	Items       []GalleryItem `json:"items"`
}

// GalleryIndex 对应 ~/.config/agents-management/gallery.json
type GalleryIndex struct {
	Repos map[string]RepoGallery `json:"repos"`
}

// UpdateStats 统计单次 gallery update 的扫描与缓存命中情况
type UpdateStats struct {
	TotalItems  int
	CacheHits   int
	NewlyParsed int
	Warnings    []string
}

// defaultExcludeFiles 预留的默认排除文件名列表（当前为空，后续可按需扩展）
var defaultExcludeFiles = map[string]bool{}

var ignoredDirs = map[string]bool{
	".git":         true,
	"node_modules": true,
	".venv":        true,
	"venv":         true,
	"vendor":       true,
	"__pycache__":  true,
	".trash":       true,
	".next":        true,
	".nuxt":        true,
	"target":       true,
}

var (
	reScriptStyle = regexp.MustCompile(`(?is)<(script|style|noscript)[^>]*>.*?</(script|style|noscript)>`)
	reHTMLTag     = regexp.MustCompile(`(?s)<[^>]*>`)
	reHTMLTitle   = regexp.MustCompile(`(?is)<title[^>]*>(.*?)</title>`)
	reMetaDesc1   = regexp.MustCompile(`(?is)<meta\s+[^>]*name\s*=\s*["']description["'][^>]*content\s*=\s*["'](.*?)["'][^>]*>`)
	reMetaDesc2   = regexp.MustCompile(`(?is)<meta\s+[^>]*content\s*=\s*["'](.*?)["'][^>]*name\s*=\s*["']description["'][^>]*>`)
	reHTMLBody    = regexp.MustCompile(`(?is)<body[^>]*>(.*?)</body>`)

	reMDImage   = regexp.MustCompile(`!\[([^\]]*)\]\([^)]*\)`)
	reMDLink    = regexp.MustCompile(`\[([^\]]+)\]\([^)]*\)`)
	reMDCodeBlk = regexp.MustCompile("(?s)```.*?```")
	reMDInline  = regexp.MustCompile("`([^`]*)`")
	reMDHeading = regexp.MustCompile(`(?m)^#{1,6}\s+`)
	reMDQuote   = regexp.MustCompile(`(?m)^>\s*`)
	reMDList    = regexp.MustCompile(`(?m)^\s*([-*+]|\d+\.)\s+`)
	reMDHR      = regexp.MustCompile(`(?m)^[-*_]{3,}\s*$`)
	reMDEmph    = regexp.MustCompile(`(\*\*|__|\*|_|~~)`)
)

// GetSummaryLen 返回配置的摘要长度 (支持环境变量 AM_GALLERY_SUMMARY_LEN，默认 200)
func GetSummaryLen() int {
	if raw := strings.TrimSpace(os.Getenv("AM_GALLERY_SUMMARY_LEN")); raw != "" {
		if n, err := strconv.Atoi(raw); err == nil && n > 0 {
			return n
		}
	}
	return DefaultSummaryLen
}

func galleryFilePath() (string, error) {
	if envDir := strings.TrimSpace(os.Getenv("AM_CONFIG_DIR")); envDir != "" {
		return filepath.Join(filepath.Clean(envDir), "gallery.json"), nil
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return "", err
	}
	return filepath.Join(home, ".config", "agents-management", "gallery.json"), nil
}

// LoadIndex 读取本地全局 gallery.json 索引
func LoadIndex() (*GalleryIndex, error) {
	path, err := galleryFilePath()
	if err != nil {
		return nil, err
	}
	if _, err := os.Stat(path); os.IsNotExist(err) {
		return &GalleryIndex{Repos: make(map[string]RepoGallery)}, nil
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	var idx GalleryIndex
	if len(strings.TrimSpace(string(data))) == 0 {
		return &GalleryIndex{Repos: make(map[string]RepoGallery)}, nil
	}
	if err := json.Unmarshal(data, &idx); err != nil {
		return nil, err
	}
	if idx.Repos == nil {
		idx.Repos = make(map[string]RepoGallery)
	}
	return &idx, nil
}

// SaveIndex 将 gallery.json 索引写回磁盘
func SaveIndex(idx *GalleryIndex) error {
	path, err := galleryFilePath()
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0755); err != nil {
		return err
	}
	if idx.Repos == nil {
		idx.Repos = make(map[string]RepoGallery)
	}
	data, err := json.MarshalIndent(idx, "", "  ")
	if err != nil {
		return err
	}
	return os.WriteFile(path, data, 0644)
}

// Update 扫描指定仓库目录并更新其在 gallery.json 中的最新文档/站点索引（按 hash 跳过未变更文件的重复提取）
func Update(repoRoot, repoRelPath string) (*RepoGallery, UpdateStats, error) {
	var stats UpdateStats
	idx, err := LoadIndex()
	if err != nil {
		return nil, stats, err
	}

	oldItems := make(map[string]GalleryItem)
	if prev, ok := idx.Repos[repoRelPath]; ok {
		for _, it := range prev.Items {
			oldItems[string(it.Type)+":"+it.DocRelPath] = it
		}
	}

	summaryLen := GetSummaryLen()
	nowStr := time.Now().Format(time.RFC3339)
	var items []GalleryItem

	err = filepath.Walk(repoRoot, func(path string, info os.FileInfo, wErr error) error {
		if wErr != nil || info == nil {
			return nil
		}
		name := info.Name()

		if info.IsDir() {
			if path != repoRoot && ignoredDirs[strings.ToLower(name)] {
				return filepath.SkipDir
			}
			// 若是 dist 目录且含 index.html，将其作为 site 记录后跳过内部 HTML 散文件扫描
			if path != repoRoot && strings.EqualFold(name, "dist") {
				indexFile := filepath.Join(path, "index.html")
				if fi, err := os.Stat(indexFile); err == nil && !fi.IsDir() {
					rel, _ := filepath.Rel(repoRoot, indexFile)
					relSlash := filepath.ToSlash(rel)
					it, hit := processHTMLOrDistSite(indexFile, relSlash, TypeSite, "", oldItems, summaryLen, nowStr)
					items = append(items, it)
					if hit {
						stats.CacheHits++
					} else {
						stats.NewlyParsed++
					}
					return filepath.SkipDir
				}
			}
			return nil
		}

		if defaultExcludeFiles[name] {
			return nil
		}

		rel, rErr := filepath.Rel(repoRoot, path)
		if rErr != nil {
			return nil
		}
		relSlash := filepath.ToSlash(rel)
		lowerName := strings.ToLower(name)

		switch {
		case lowerName == "makefile":
			if it, ok, hit := processMakefileSite(path, relSlash, repoRoot, oldItems, summaryLen, nowStr); ok {
				items = append(items, it)
				if hit {
					stats.CacheHits++
				} else {
					stats.NewlyParsed++
				}
			}

		case lowerName == "package.json":
			if it, ok, hit := processPackageJSONSite(path, relSlash, repoRoot, oldItems, summaryLen, nowStr); ok {
				items = append(items, it)
				if hit {
					stats.CacheHits++
				} else {
					stats.NewlyParsed++
				}
			}

		case strings.HasSuffix(lowerName, ".md") || strings.HasSuffix(lowerName, ".markdown"):
			it, hit := processMarkdown(path, relSlash, oldItems, summaryLen, nowStr)
			items = append(items, it)
			if hit {
				stats.CacheHits++
			} else {
				stats.NewlyParsed++
			}

		case strings.HasSuffix(lowerName, ".html") || strings.HasSuffix(lowerName, ".htm"):
			it, hit := processHTMLOrDistSite(path, relSlash, TypeHTML, "", oldItems, summaryLen, nowStr)
			items = append(items, it)
			if hit {
				stats.CacheHits++
			} else {
				stats.NewlyParsed++
			}

		case strings.HasSuffix(lowerName, ".pdf"):
			it, hit, warn := processPDF(path, relSlash, oldItems, summaryLen, nowStr)
			items = append(items, it)
			if hit {
				stats.CacheHits++
			} else {
				stats.NewlyParsed++
			}
			if warn != "" {
				stats.Warnings = append(stats.Warnings, warn)
			}
		}

		return nil
	})
	if err != nil {
		return nil, stats, err
	}

	sort.Slice(items, func(i, j int) bool {
		if items[i].Type != items[j].Type {
			return items[i].Type < items[j].Type
		}
		return items[i].DocRelPath < items[j].DocRelPath
	})

	repoGallery := RepoGallery{
		RepoRelPath: repoRelPath,
		UpdatedAt:   nowStr,
		Items:       items,
	}
	idx.Repos[repoRelPath] = repoGallery
	stats.TotalItems = len(items)

	if err := SaveIndex(idx); err != nil {
		return nil, stats, err
	}
	return &repoGallery, stats, nil
}

// Remove 从 gallery.json 中移除指定仓库的索引记录
func Remove(repoRelPath string) (bool, error) {
	idx, err := LoadIndex()
	if err != nil {
		return false, err
	}
	if _, exists := idx.Repos[repoRelPath]; !exists {
		return false, nil
	}
	delete(idx.Repos, repoRelPath)
	if err := SaveIndex(idx); err != nil {
		return false, err
	}
	return true, nil
}

// RenameRepo 将 gallery.json 中旧路径下的仓库索引及缓存摘要无损迁移到新路径
func RenameRepo(oldRelPath, newRelPath string) (bool, error) {
	oldKey := filepath.ToSlash(strings.TrimSpace(oldRelPath))
	newKey := filepath.ToSlash(strings.TrimSpace(newRelPath))
	if oldKey == "" || newKey == "" || oldKey == newKey {
		return false, nil
	}

	idx, err := LoadIndex()
	if err != nil {
		return false, err
	}
	repo, exists := idx.Repos[oldKey]
	if !exists {
		return false, nil
	}
	repo.RepoRelPath = newKey
	repo.UpdatedAt = time.Now().UTC().Format(time.RFC3339)
	idx.Repos[newKey] = repo
	delete(idx.Repos, oldKey)

	if err := SaveIndex(idx); err != nil {
		return false, err
	}
	return true, nil
}

// PrintList 打印已收录的 gallery 清单
func PrintList(filterRelPath string, jsonOutput bool) error {
	idx, err := LoadIndex()
	if err != nil {
		return err
	}

	if jsonOutput {
		enc := json.NewEncoder(os.Stdout)
		enc.SetIndent("", "  ")
		if filterRelPath != "" {
			if repo, ok := idx.Repos[filterRelPath]; ok {
				return enc.Encode(repo)
			}
			return enc.Encode(RepoGallery{RepoRelPath: filterRelPath, Items: []GalleryItem{}})
		}
		return enc.Encode(idx)
	}

	var keys []string
	for k := range idx.Repos {
		if filterRelPath != "" && k != filterRelPath {
			continue
		}
		keys = append(keys, k)
	}
	sort.Strings(keys)

	if len(keys) == 0 {
		if filterRelPath != "" {
			fmt.Printf("ℹ️  No gallery records found for %s.\n👉 Run 'am gallery update' inside the repository to index it.\n", filterRelPath)
		} else {
			fmt.Println("ℹ️  Gallery index is empty.")
			fmt.Println("👉 Run 'am gallery update' inside a workspace repository to collect docs & sites.")
		}
		return nil
	}

	fmt.Printf("🖼️  Agents Management Gallery (%d repo(s)):\n\n", len(keys))
	for _, k := range keys {
		repo := idx.Repos[k]
		fmt.Printf("📁 %s (%d item(s))\n", ui.BoldCyan(repo.RepoRelPath), len(repo.Items))
		for _, it := range repo.Items {
			extra := ""
			if it.SiteCmd != "" {
				extra = fmt.Sprintf(" [%s]", ui.Yellow(it.SiteCmd))
			}
			fmt.Printf("   - [%-4s] %-35s %s%s\n", it.Type, it.DocRelPath, ui.Bold(it.Title), extra)
			if it.Summary != "" {
				fmt.Printf("            %s\n", ui.Gray(it.Summary))
			}
		}
		fmt.Println()
	}
	return nil
}

func processMarkdown(absPath, relPath string, oldItems map[string]GalleryItem, summaryLen int, nowStr string) (GalleryItem, bool) {
	hash := fileSHA256(absPath)
	key := string(TypeMD) + ":" + relPath
	if old, ok := oldItems[key]; ok && hash != "" && old.Hash == hash {
		return old, true
	}

	data, _ := os.ReadFile(absPath)
	raw := string(data)
	title := extractMarkdownTitle(raw, relPath)
	summary := truncateRunes(stripMarkdown(raw), summaryLen)

	return GalleryItem{
		Type:       TypeMD,
		DocRelPath: relPath,
		Title:      title,
		Summary:    summary,
		Hash:       hash,
		UpdatedAt:  nowStr,
	}, false
}

func processHTMLOrDistSite(absPath, relPath string, typ DocType, siteCmd string, oldItems map[string]GalleryItem, summaryLen int, nowStr string) (GalleryItem, bool) {
	hash := fileSHA256(absPath)
	key := string(typ) + ":" + relPath
	if old, ok := oldItems[key]; ok && hash != "" && old.Hash == hash {
		return old, true
	}

	data, _ := os.ReadFile(absPath)
	title, summary := extractHTMLInfo(string(data), relPath, summaryLen)

	return GalleryItem{
		Type:       typ,
		DocRelPath: relPath,
		Title:      title,
		Summary:    summary,
		SiteCmd:    siteCmd,
		Hash:       hash,
		UpdatedAt:  nowStr,
	}, false
}

func processPDF(absPath, relPath string, oldItems map[string]GalleryItem, summaryLen int, nowStr string) (GalleryItem, bool, string) {
	hash := fileSHA256(absPath)
	key := string(TypePDF) + ":" + relPath
	if old, ok := oldItems[key]; ok && hash != "" && old.Hash == hash && old.Summary != "" {
		return old, true, ""
	}

	title := strings.TrimSuffix(filepath.Base(relPath), filepath.Ext(relPath))
	extracted, warn := extractPDFTextWithMTB(absPath)
	summary := ""
	if extracted != "" {
		summary = truncateRunes(stripMarkdown(extracted), summaryLen)
	}

	return GalleryItem{
		Type:       TypePDF,
		DocRelPath: relPath,
		Title:      title,
		Summary:    summary,
		Hash:       hash,
		UpdatedAt:  nowStr,
	}, false, warn
}

func extractPDFTextWithMTB(pdfPath string) (string, string) {
	mtbBin, err := exec.LookPath("mtb")
	if err != nil {
		return "", fmt.Sprintf("mtb not found in PATH; skipped text extraction for %s", filepath.Base(pdfPath))
	}

	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	// 优先使用 mtb pdf extract --stdout，避免在原仓库同级目录生成 .md 文件
	cmd := exec.CommandContext(ctx, mtbBin, "pdf", "extract", "--stdout", pdfPath)
	out, err := cmd.Output()
	if err == nil && len(out) > 0 {
		return string(out), ""
	}

	// 若当前安装的 mtb 尚不支持 --stdout，回退至临时文件模式 (-o <tmp>)
	tmpDir, tmpErr := os.MkdirTemp("", "am-gallery-pdf-*")
	if tmpErr != nil {
		return "", fmt.Sprintf("failed to create temp dir for PDF %s: %v", filepath.Base(pdfPath), tmpErr)
	}
	defer os.RemoveAll(tmpDir)

	tmpOut := filepath.Join(tmpDir, "extracted.md")
	ctx2, cancel2 := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel2()

	cmd2 := exec.CommandContext(ctx2, mtbBin, "pdf", "extract", "-o", tmpOut, pdfPath)
	if out2, err2 := cmd2.CombinedOutput(); err2 != nil {
		return "", fmt.Sprintf("mtb pdf extract failed for %s: %v (%s)", filepath.Base(pdfPath), err2, strings.TrimSpace(string(out2)))
	}
	data, readErr := os.ReadFile(tmpOut)
	if readErr != nil {
		return "", fmt.Sprintf("failed to read extracted PDF output for %s: %v", filepath.Base(pdfPath), readErr)
	}
	return string(data), ""
}

func processMakefileSite(absPath, relPath, repoRoot string, oldItems map[string]GalleryItem, summaryLen int, nowStr string) (GalleryItem, bool, bool) {
	data, err := os.ReadFile(absPath)
	if err != nil {
		return GalleryItem{}, false, false
	}
	if !hasMakeServeTarget(string(data)) {
		return GalleryItem{}, false, false
	}

	hash := sha256Hex(data)
	key := string(TypeSite) + ":" + relPath
	if old, ok := oldItems[key]; ok && old.Hash == hash {
		return old, true, true
	}

	dirName := filepath.Base(filepath.Dir(absPath))
	if filepath.Dir(absPath) == repoRoot {
		dirName = filepath.Base(repoRoot)
	}
	summary := readSiblingReadmeSummary(filepath.Dir(absPath), summaryLen)

	return GalleryItem{
		Type:       TypeSite,
		DocRelPath: relPath,
		Title:      dirName + " (make serve)",
		Summary:    summary,
		SiteCmd:    "make serve",
		Hash:       hash,
		UpdatedAt:  nowStr,
	}, true, false
}

func processPackageJSONSite(absPath, relPath, repoRoot string, oldItems map[string]GalleryItem, summaryLen int, nowStr string) (GalleryItem, bool, bool) {
	data, err := os.ReadFile(absPath)
	if err != nil {
		return GalleryItem{}, false, false
	}
	var pkg struct {
		Name        string            `json:"name"`
		Description string            `json:"description"`
		Scripts     map[string]string `json:"scripts"`
	}
	if err := json.Unmarshal(data, &pkg); err != nil {
		return GalleryItem{}, false, false
	}
	if strings.TrimSpace(pkg.Scripts["serve"]) == "" {
		return GalleryItem{}, false, false
	}

	hash := sha256Hex(data)
	key := string(TypeSite) + ":" + relPath
	if old, ok := oldItems[key]; ok && old.Hash == hash {
		return old, true, true
	}

	title := strings.TrimSpace(pkg.Name)
	if title == "" {
		title = filepath.Base(filepath.Dir(absPath))
	}
	summary := strings.TrimSpace(pkg.Description)
	if summary == "" {
		summary = readSiblingReadmeSummary(filepath.Dir(absPath), summaryLen)
	} else {
		summary = truncateRunes(summary, summaryLen)
	}

	return GalleryItem{
		Type:       TypeSite,
		DocRelPath: relPath,
		Title:      title,
		Summary:    summary,
		SiteCmd:    "npm run serve",
		Hash:       hash,
		UpdatedAt:  nowStr,
	}, true, false
}

func hasMakeServeTarget(content string) bool {
	for _, line := range strings.Split(content, "\n") {
		trimmed := strings.TrimSpace(line)
		if strings.HasPrefix(trimmed, "serve:") || strings.HasPrefix(trimmed, "serve :") {
			return true
		}
	}
	return false
}

func readSiblingReadmeSummary(dir string, summaryLen int) string {
	for _, name := range []string{"README.md", "readme.md", "README.MD"} {
		p := filepath.Join(dir, name)
		if data, err := os.ReadFile(p); err == nil {
			return truncateRunes(stripMarkdown(string(data)), summaryLen)
		}
	}
	return ""
}

func extractMarkdownTitle(raw, relPath string) string {
	for _, line := range strings.Split(raw, "\n") {
		trimmed := strings.TrimSpace(line)
		if strings.HasPrefix(trimmed, "# ") {
			title := strings.TrimSpace(strings.TrimPrefix(trimmed, "# "))
			if title != "" {
				return title
			}
		}
	}
	base := filepath.Base(relPath)
	return strings.TrimSuffix(base, filepath.Ext(base))
}

func stripMarkdown(raw string) string {
	s := reMDCodeBlk.ReplaceAllString(raw, " ")
	s = reMDImage.ReplaceAllString(s, "$1")
	s = reMDLink.ReplaceAllString(s, "$1")
	s = reMDInline.ReplaceAllString(s, "$1")
	s = reMDHeading.ReplaceAllString(s, "")
	s = reMDQuote.ReplaceAllString(s, "")
	s = reMDList.ReplaceAllString(s, "")
	s = reMDHR.ReplaceAllString(s, " ")
	s = reMDEmph.ReplaceAllString(s, "")
	s = reHTMLTag.ReplaceAllString(s, " ")
	s = html.UnescapeString(s)
	return strings.Join(strings.Fields(s), " ")
}

// ExtractHTMLSummary 从 HTML 内容中提取标题与摘要，供 gallery 与 shelf 共用
func ExtractHTMLSummary(raw, fallbackRelPath string, summaryLen int) (string, string) {
	if summaryLen <= 0 {
		summaryLen = DefaultSummaryLen
	}
	return extractHTMLInfo(raw, fallbackRelPath, summaryLen)
}

func extractHTMLInfo(raw, relPath string, summaryLen int) (string, string) {
	title := ""
	if m := reHTMLTitle.FindStringSubmatch(raw); len(m) > 1 {
		title = strings.Join(strings.Fields(html.UnescapeString(reHTMLTag.ReplaceAllString(m[1], ""))), " ")
	}
	if title == "" {
		base := filepath.Base(relPath)
		title = strings.TrimSuffix(base, filepath.Ext(base))
	}

	desc := ""
	if m := reMetaDesc1.FindStringSubmatch(raw); len(m) > 1 {
		desc = strings.Join(strings.Fields(html.UnescapeString(m[1])), " ")
	} else if m := reMetaDesc2.FindStringSubmatch(raw); len(m) > 1 {
		desc = strings.Join(strings.Fields(html.UnescapeString(m[1])), " ")
	}

	// 若 description 为空或长度不足，继续抽取 body 纯文本补足
	if len([]rune(desc)) < summaryLen {
		bodyRaw := raw
		if bm := reHTMLBody.FindStringSubmatch(raw); len(bm) > 1 {
			bodyRaw = bm[1]
		}
		bodyClean := reScriptStyle.ReplaceAllString(bodyRaw, " ")
		bodyClean = reHTMLTag.ReplaceAllString(bodyClean, " ")
		bodyClean = strings.Join(strings.Fields(html.UnescapeString(bodyClean)), " ")
		if desc == "" {
			desc = bodyClean
		} else if bodyClean != "" && !strings.Contains(bodyClean, desc) {
			desc = desc + " — " + bodyClean
		}
	}

	return title, truncateRunes(desc, summaryLen)
}

func truncateRunes(s string, maxRunes int) string {
	s = strings.TrimSpace(s)
	if maxRunes <= 0 {
		return s
	}
	runes := []rune(s)
	if len(runes) <= maxRunes {
		return s
	}
	return strings.TrimSpace(string(runes[:maxRunes])) + "..."
}

func fileSHA256(path string) string {
	f, err := os.Open(path)
	if err != nil {
		return ""
	}
	defer f.Close()
	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		return ""
	}
	return hex.EncodeToString(h.Sum(nil))
}

func sha256Hex(data []byte) string {
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}
