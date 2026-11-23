package gallery

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestStripMarkdownAndHTMLInfo(t *testing.T) {
	md := "# 项目设计文档\n\n这是一个 **重要** 的 [设计方案](https://example.com) 文档。\n- 要点 1\n- 要点 2\n"
	title := extractMarkdownTitle(md, "docs/design.md")
	if title != "项目设计文档" {
		t.Fatalf("expected title '项目设计文档', got %q", title)
	}
	clean := stripMarkdown(md)
	if strings.Contains(clean, "**") || strings.Contains(clean, "https://") || strings.Contains(clean, "#") {
		t.Fatalf("markdown syntax not stripped cleanly: %q", clean)
	}
	if !strings.Contains(clean, "设计方案") {
		t.Fatalf("expected link text preserved, got %q", clean)
	}

	htmlDoc := `<html><head><title>Dashboard</title><meta name="description" content="Short desc"></head><body><script>alert(1)</script><p>Body text with details.</p></body></html>`
	hTitle, hSummary := extractHTMLInfo(htmlDoc, "report.html", 200)
	if hTitle != "Dashboard" {
		t.Fatalf("expected HTML title 'Dashboard', got %q", hTitle)
	}
	if !strings.Contains(hSummary, "Short desc") || !strings.Contains(hSummary, "Body text with details.") {
		t.Fatalf("expected description + body fallback, got %q", hSummary)
	}
	if strings.Contains(hSummary, "alert(1)") {
		t.Fatalf("script content leaked into summary: %q", hSummary)
	}
}

func TestGalleryUpdateCacheAndRemove(t *testing.T) {
	cfgDir := t.TempDir()
	t.Setenv("AM_CONFIG_DIR", cfgDir)
	t.Setenv("AM_GALLERY_SUMMARY_LEN", "50")

	repoDir := t.TempDir()
	// 1. Markdown
	_ = os.MkdirAll(filepath.Join(repoDir, "docs"), 0755)
	_ = os.WriteFile(filepath.Join(repoDir, "docs", "intro.md"), []byte("# Intro\n\nWelcome to the project documentation for testing."), 0644)

	// 2. HTML
	_ = os.WriteFile(filepath.Join(repoDir, "view.html"), []byte("<html><head><title>Viewer</title></head><body>Hello world</body></html>"), 0644)

	// 3. Site: package.json (serve) + dist/index.html -> 应分成两条 site 记录
	_ = os.WriteFile(filepath.Join(repoDir, "package.json"), []byte(`{"name":"my-web","description":"Web UI","scripts":{"serve":"vite"}}`), 0644)
	_ = os.MkdirAll(filepath.Join(repoDir, "dist"), 0755)
	_ = os.WriteFile(filepath.Join(repoDir, "dist", "index.html"), []byte("<html><head><title>Built App</title></head><body>App</body></html>"), 0644)
	_ = os.WriteFile(filepath.Join(repoDir, "dist", "extra.html"), []byte("<html><body>Should be skipped</body></html>"), 0644)

	// 4. Site: Makefile (serve:)
	_ = os.WriteFile(filepath.Join(repoDir, "Makefile"), []byte("serve:\n\tpython3 -m http.server\n"), 0644)

	relPath := "2-scripts/demo_gallery"
	rg, stats, err := Update(repoDir, relPath)
	if err != nil {
		t.Fatalf("Update failed: %v", err)
	}
	if stats.TotalItems != 5 || stats.NewlyParsed != 5 || stats.CacheHits != 0 {
		t.Fatalf("unexpected initial stats: %+v", stats)
	}

	siteCount := 0
	for _, it := range rg.Items {
		if it.Type == TypeSite {
			siteCount++
		}
		if it.DocRelPath == "dist/extra.html" {
			t.Fatalf("dist/extra.html should not be indexed when dist/index.html is a site")
		}
		if it.Hash == "" {
			t.Fatalf("expected non-empty hash for %s", it.DocRelPath)
		}
	}
	if siteCount != 3 { // package.json + dist/index.html + Makefile
		t.Fatalf("expected 3 site items (package.json, dist/index.html, Makefile), got %d", siteCount)
	}

	// 二次更新：文件未变，全部应命中 hash 缓存
	_, stats2, err := Update(repoDir, relPath)
	if err != nil {
		t.Fatalf("second Update failed: %v", err)
	}
	if stats2.CacheHits != 5 || stats2.NewlyParsed != 0 {
		t.Fatalf("expected all 5 items to hit hash cache, got %+v", stats2)
	}

	// 删除 view.html 后更新，索引应自动剔除已删除文件
	_ = os.Remove(filepath.Join(repoDir, "view.html"))
	rg3, stats3, err := Update(repoDir, relPath)
	if err != nil {
		t.Fatalf("third Update failed: %v", err)
	}
	if stats3.TotalItems != 4 || len(rg3.Items) != 4 {
		t.Fatalf("expected 4 items after deleting view.html, got %d", len(rg3.Items))
	}

	// 验证 Remove
	removed, err := Remove(relPath)
	if err != nil || !removed {
		t.Fatalf("expected Remove to return true, got removed=%v err=%v", removed, err)
	}
	idx, _ := LoadIndex()
	if _, exists := idx.Repos[relPath]; exists {
		t.Fatalf("expected repo removed from gallery.json")
	}
}

func TestRenameRepo(t *testing.T) {
	t.Setenv("AM_CONFIG_DIR", t.TempDir())

	idx := &GalleryIndex{
		Repos: map[string]RepoGallery{
			"old/proj": {
				RepoRelPath: "old/proj",
				Items: []GalleryItem{
					{DocRelPath: "README.md", Title: "Doc"},
				},
			},
		},
	}
	if err := SaveIndex(idx); err != nil {
		t.Fatalf("SaveIndex failed: %v", err)
	}

	moved, err := RenameRepo("old/proj", "new/proj")
	if err != nil || !moved {
		t.Fatalf("expected RenameRepo true, got moved=%v err=%v", moved, err)
	}

	loaded, err := LoadIndex()
	if err != nil {
		t.Fatalf("LoadIndex failed: %v", err)
	}
	if _, ok := loaded.Repos["old/proj"]; ok {
		t.Fatal("expected old/proj key removed")
	}
	got, ok := loaded.Repos["new/proj"]
	if !ok || got.RepoRelPath != "new/proj" || len(got.Items) != 1 {
		t.Fatalf("unexpected migrated repo: %+v (ok=%v)", got, ok)
	}
}
