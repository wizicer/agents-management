package shelf

import (
	"archive/zip"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"time"
)

// SiteMeta describes _meta.json at the site ZIP root for readers and batch-processing scripts.
type SiteMeta struct {
	Name          string `json:"name"`
	Type          string `json:"type"`
	Title         string `json:"title"`
	Summary       string `json:"summary"`
	EntryHTML     string `json:"entry_html,omitempty"`
	RepoRelPath   string `json:"repo_rel_path"`
	SourceRelPath string `json:"source_rel_path"`
	SourceHash    string `json:"source_hash"`
	UpdatedAt     string `json:"updated_at"`
}

// BuildSiteMeta extracts the entry HTML's title and summary for _meta.json.
func BuildSiteMeta(baseDir string, files []string, item ShelfItem) SiteMeta {
	preferred := filepath.Base(filepath.FromSlash(item.SourceRelPath))
	var firstHTML, indexHTML, matchedHTML string
	for _, f := range files {
		ext := strings.ToLower(filepath.Ext(f))
		if ext != ".html" && ext != ".htm" {
			continue
		}
		if firstHTML == "" {
			firstHTML = f
		}
		if strings.EqualFold(filepath.Base(f), "index.html") && indexHTML == "" {
			indexHTML = f
		}
		if preferred != "" && strings.EqualFold(filepath.Base(f), preferred) && matchedHTML == "" {
			matchedHTML = f
		}
	}

	entryAbs := matchedHTML
	if entryAbs == "" {
		entryAbs = indexHTML
	}
	if entryAbs == "" {
		entryAbs = firstHTML
	}

	title := item.Name
	summary := ""
	entryRel := ""
	if entryAbs != "" {
		if rel, err := filepath.Rel(baseDir, entryAbs); err == nil {
			entryRel = filepath.ToSlash(rel)
		}
		if raw, err := os.ReadFile(entryAbs); err == nil {
			t, s := ExtractHTMLSummary(string(raw), item.SourceRelPath, 0)
			if t != "" {
				title = t
			}
			summary = s
		}
	}

	return SiteMeta{
		Name:          item.Name,
		Type:          string(item.Type),
		Title:         title,
		Summary:       summary,
		EntryHTML:     entryRel,
		RepoRelPath:   item.RepoRelPath,
		SourceRelPath: item.SourceRelPath,
		SourceHash:    item.SourceHash,
		UpdatedAt:     item.UpdatedAt,
	}
}

var (
	htmlAttrRe = regexp.MustCompile(`(?i)\b(?:src|href|poster)\s*=\s*(?:"([^"]+)"|'([^']+)')`)
	cssURLRe   = regexp.MustCompile(`(?i)url\(\s*(?:"([^"]+)"|'([^']+)'|([^)\s"']+))\s*\)`)
)

var ignoredWalkDirs = map[string]bool{
	".git":         true,
	"node_modules": true,
	".next":        true,
	".nuxt":        true,
	".trash":       true,
	"__pycache__":  true,
}

// DetectSourceType identifies Markdown, PDF, or site deliverables from a local path.
func DetectSourceType(sourceAbs string) (ItemType, error) {
	info, err := os.Stat(sourceAbs)
	if err != nil {
		return "", err
	}
	if info.IsDir() {
		return TypeSite, nil
	}
	switch strings.ToLower(filepath.Ext(sourceAbs)) {
	case ".md":
		return TypeMD, nil
	case ".pdf":
		return TypePDF, nil
	case ".html", ".htm":
		return TypeSite, nil
	default:
		return "", fmt.Errorf("unsupported file type %q (supported: .md, .pdf, .html, or site directory)", filepath.Ext(sourceAbs))
	}
}

// ExtractHTMLAssets finds local HTML assets and follows relative CSS url references.
func ExtractHTMLAssets(htmlAbs, scopeRoot string) ([]string, error) {
	htmlDir := filepath.Dir(htmlAbs)
	if scopeRoot == "" {
		scopeRoot = htmlDir
	}
	cleanScope := filepath.Clean(scopeRoot)

	seen := map[string]bool{filepath.Clean(htmlAbs): true}
	var assets []string

	collectFromRefs := func(baseDir string, refs []string) {
		for _, raw := range refs {
			resolved, ok := resolveRelativeAsset(baseDir, cleanScope, raw)
			if !ok || seen[resolved] {
				continue
			}
			seen[resolved] = true
			assets = append(assets, resolved)
		}
	}

	data, err := os.ReadFile(htmlAbs)
	if err != nil {
		return nil, err
	}
	collectFromRefs(htmlDir, extractRefsFromHTML(string(data)))

	// Also parse relative url references in referenced CSS files.
	for i := 0; i < len(assets); i++ {
		if strings.EqualFold(filepath.Ext(assets[i]), ".css") {
			if cssBytes, rErr := os.ReadFile(assets[i]); rErr == nil {
				collectFromRefs(filepath.Dir(assets[i]), extractRefsFromCSS(string(cssBytes)))
			}
		}
	}

	sort.Strings(assets)
	return assets, nil
}

func extractRefsFromHTML(content string) []string {
	matches := htmlAttrRe.FindAllStringSubmatch(content, -1)
	refs := make([]string, 0, len(matches))
	for _, m := range matches {
		if m[1] != "" {
			refs = append(refs, m[1])
		} else if m[2] != "" {
			refs = append(refs, m[2])
		}
	}
	return refs
}

func extractRefsFromCSS(content string) []string {
	matches := cssURLRe.FindAllStringSubmatch(content, -1)
	refs := make([]string, 0, len(matches))
	for _, m := range matches {
		for idx := 1; idx <= 3; idx++ {
			if m[idx] != "" {
				refs = append(refs, m[idx])
				break
			}
		}
	}
	return refs
}

func resolveRelativeAsset(baseDir, scopeRoot, raw string) (string, bool) {
	ref := strings.TrimSpace(raw)
	if ref == "" {
		return "", false
	}
	low := strings.ToLower(ref)
	if strings.HasPrefix(low, "http://") ||
		strings.HasPrefix(low, "https://") ||
		strings.HasPrefix(low, "//") ||
		strings.HasPrefix(low, "data:") ||
		strings.HasPrefix(low, "mailto:") ||
		strings.HasPrefix(low, "tel:") ||
		strings.HasPrefix(low, "javascript:") ||
		strings.HasPrefix(ref, "#") ||
		strings.HasPrefix(ref, "/") {
		return "", false
	}

	if qIdx := strings.IndexAny(ref, "?#"); qIdx != -1 {
		ref = ref[:qIdx]
	}
	ref = strings.TrimSpace(ref)
	if ref == "" {
		return "", false
	}

	candidate := filepath.Clean(filepath.Join(baseDir, filepath.FromSlash(ref)))
	relToScope, err := filepath.Rel(scopeRoot, candidate)
	if err != nil || strings.HasPrefix(relToScope, "..") {
		return "", false
	}

	info, err := os.Stat(candidate)
	if err != nil || info.IsDir() {
		return "", false
	}
	return candidate, true
}

// CollectSourceFiles gathers files for hashing and packaging and returns their common base directory.
func CollectSourceFiles(sourceAbs, repoRoot string, t ItemType, wholeDir bool) (string, []string, error) {
	info, err := os.Stat(sourceAbs)
	if err != nil {
		return "", nil, err
	}

	if t == TypeMD || t == TypePDF {
		if info.IsDir() {
			return "", nil, fmt.Errorf("%s cannot be a directory: %s", t, sourceAbs)
		}
		return filepath.Dir(sourceAbs), []string{filepath.Clean(sourceAbs)}, nil
	}

	// Package site directories whole; HTML files use their assets unless wholeDir is enabled.
	if info.IsDir() {
		files, err := walkDirFiles(sourceAbs)
		return filepath.Clean(sourceAbs), files, err
	}

	htmlDir := filepath.Dir(sourceAbs)
	if wholeDir {
		files, err := walkDirFiles(htmlDir)
		return filepath.Clean(htmlDir), files, err
	}

	scope := repoRoot
	if scope == "" {
		scope = htmlDir
	}
	assets, err := ExtractHTMLAssets(sourceAbs, scope)
	if err != nil {
		return "", nil, err
	}

	all := append([]string{filepath.Clean(sourceAbs)}, assets...)
	baseDir := commonAncestorDir(all)
	sort.Strings(all)
	return baseDir, all, nil
}

func walkDirFiles(root string) ([]string, error) {
	var files []string
	err := filepath.WalkDir(root, func(path string, d os.DirEntry, wErr error) error {
		if wErr != nil {
			return wErr
		}
		name := d.Name()
		if d.IsDir() {
			if path != root && ignoredWalkDirs[name] {
				return filepath.SkipDir
			}
			return nil
		}
		if name == ".DS_Store" || name == "Thumbs.db" {
			return nil
		}
		files = append(files, filepath.Clean(path))
		return nil
	})
	sort.Strings(files)
	return files, err
}

func commonAncestorDir(paths []string) string {
	if len(paths) == 0 {
		return ""
	}
	dir := filepath.Dir(paths[0])
	for _, p := range paths[1:] {
		for {
			rel, err := filepath.Rel(dir, p)
			if err == nil && !strings.HasPrefix(rel, "..") {
				break
			}
			parent := filepath.Dir(dir)
			if parent == dir {
				return dir
			}
			dir = parent
		}
	}
	return dir
}

// ComputeSourceHash hashes relative paths and file contents deterministically with SHA-256.
func ComputeSourceHash(baseDir string, files []string) (string, error) {
	sorted := append([]string(nil), files...)
	sort.Strings(sorted)

	h := sha256.New()
	for _, fpath := range sorted {
		rel, err := filepath.Rel(baseDir, fpath)
		if err != nil {
			rel = filepath.Base(fpath)
		}
		relSlash := filepath.ToSlash(rel)
		_, _ = io.WriteString(h, relSlash+"\x00")

		f, err := os.Open(fpath)
		if err != nil {
			return "", err
		}
		if _, err := io.Copy(h, f); err != nil {
			f.Close()
			return "", err
		}
		f.Close()
		_, _ = io.WriteString(h, "\x00")
	}
	return "sha256:" + hex.EncodeToString(h.Sum(nil)), nil
}

// CopyDeliverable atomically copies one file to its shelf destination.
func CopyDeliverable(srcPath, dstPath string) (int64, error) {
	if err := os.MkdirAll(filepath.Dir(dstPath), 0755); err != nil {
		return 0, err
	}
	src, err := os.Open(srcPath)
	if err != nil {
		return 0, err
	}
	defer src.Close()

	tmpFile, err := os.CreateTemp(filepath.Dir(dstPath), ".am-shelf-*")
	if err != nil {
		return 0, err
	}
	tmpPath := tmpFile.Name()
	cleanup := true
	defer func() {
		if cleanup {
			_ = os.Remove(tmpPath)
		}
	}()

	n, err := io.Copy(tmpFile, src)
	if err != nil {
		tmpFile.Close()
		return 0, err
	}
	if err := tmpFile.Close(); err != nil {
		return 0, err
	}
	if err := os.Rename(tmpPath, dstPath); err != nil {
		return 0, err
	}
	cleanup = false
	return n, nil
}

// PackSiteZip packages files relative to baseDir and adds _meta.json at the ZIP root.
func PackSiteZip(baseDir string, files []string, dstZip string, meta *SiteMeta) (int64, error) {
	if err := os.MkdirAll(filepath.Dir(dstZip), 0755); err != nil {
		return 0, err
	}

	tmpFile, err := os.CreateTemp(filepath.Dir(dstZip), ".am-shelf-zip-*")
	if err != nil {
		return 0, err
	}
	tmpPath := tmpFile.Name()
	cleanup := true
	defer func() {
		if cleanup {
			_ = os.Remove(tmpPath)
		}
	}()

	zw := zip.NewWriter(tmpFile)
	for _, fpath := range files {
		rel, err := filepath.Rel(baseDir, fpath)
		if err != nil {
			rel = filepath.Base(fpath)
		}
		zipRel := filepath.ToSlash(rel)
		if meta != nil && zipRel == "_meta.json" {
			continue
		}

		info, err := os.Stat(fpath)
		if err != nil {
			zw.Close()
			tmpFile.Close()
			return 0, err
		}
		hdr, err := zip.FileInfoHeader(info)
		if err != nil {
			zw.Close()
			tmpFile.Close()
			return 0, err
		}
		hdr.Name = zipRel
		hdr.Method = zip.Deflate

		w, err := zw.CreateHeader(hdr)
		if err != nil {
			zw.Close()
			tmpFile.Close()
			return 0, err
		}
		f, err := os.Open(fpath)
		if err != nil {
			zw.Close()
			tmpFile.Close()
			return 0, err
		}
		if _, err := io.Copy(w, f); err != nil {
			f.Close()
			zw.Close()
			tmpFile.Close()
			return 0, err
		}
		f.Close()
	}

	if meta != nil {
		metaBytes, mErr := json.MarshalIndent(meta, "", "  ")
		if mErr != nil {
			zw.Close()
			tmpFile.Close()
			return 0, mErr
		}
		metaHdr := &zip.FileHeader{
			Name:     "_meta.json",
			Method:   zip.Deflate,
			Modified: time.Now().UTC(),
		}
		mw, mErr := zw.CreateHeader(metaHdr)
		if mErr != nil {
			zw.Close()
			tmpFile.Close()
			return 0, mErr
		}
		if _, wErr := mw.Write(metaBytes); wErr != nil {
			zw.Close()
			tmpFile.Close()
			return 0, wErr
		}
	}

	if err := zw.Close(); err != nil {
		tmpFile.Close()
		return 0, err
	}
	if err := tmpFile.Close(); err != nil {
		return 0, err
	}
	if err := os.Rename(tmpPath, dstZip); err != nil {
		return 0, err
	}
	cleanup = false

	st, err := os.Stat(dstZip)
	if err != nil {
		return 0, nil
	}
	return st.Size(), nil
}
