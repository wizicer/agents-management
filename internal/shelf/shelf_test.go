package shelf

import (
	"archive/zip"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"agents_management/internal/config"
	"agents_management/internal/workspace"
)

func setupTestEnv(t *testing.T) (*Manager, string, string) {
	t.Helper()
	tmp := t.TempDir()
	works := filepath.Join(tmp, "Works")
	shelfRoot := filepath.Join(tmp, "OneDrive", "shelf")
	cfgDir := filepath.Join(tmp, "cfg")
	repoDir := filepath.Join(works, "2-scripts", "demo_repo")

	if err := os.MkdirAll(repoDir, 0755); err != nil {
		t.Fatalf("mkdir repoDir: %v", err)
	}
	t.Setenv("AM_WORKS_ROOT", works)
	t.Setenv("AM_SHELF_ROOT", shelfRoot)
	t.Setenv("AM_CONFIG_DIR", cfgDir)

	cfg, err := config.New()
	if err != nil {
		t.Fatalf("config.New: %v", err)
	}
	ws := &workspace.Info{
		RepoRoot: repoDir,
		RelPath:  "2-scripts/demo_repo",
	}
	mgr, err := New(cfg, ws)
	if err != nil {
		t.Fatalf("shelf.New: %v", err)
	}
	return mgr, repoDir, shelfRoot
}

func zipFileEntries(t *testing.T, zipPath string) map[string]bool {
	t.Helper()
	r, err := zip.OpenReader(zipPath)
	if err != nil {
		t.Fatalf("open zip %s: %v", zipPath, err)
	}
	defer r.Close()
	out := make(map[string]bool)
	for _, f := range r.File {
		out[f.Name] = true
	}
	return out
}

func TestValidateShelfNameAndDefaultName(t *testing.T) {
	for _, bad := range []string{"", " ", "2026/report", `a\b`, "../x", "..", "foo\x03bar", "foo\x1bbar"} {
		if _, err := ValidateShelfName(bad); err == nil {
			t.Fatalf("expected error for invalid shelf name %q", bad)
		}
	}

	if got := DefaultShelfName("2-scripts/demo_repo", "README.md", TypeMD); got != "demo_repo_README" {
		t.Fatalf("expected demo_repo_README, got %q", got)
	}
	if got := DefaultShelfName("2-scripts/demo_repo", "dist", TypeSite); got != "demo_repo_dist" {
		t.Fatalf("expected demo_repo_dist, got %q", got)
	}
	if got := DefaultShelfName("2-scripts/demo_repo", "docs/architecture.pdf", TypePDF); got != "architecture" {
		t.Fatalf("expected architecture, got %q", got)
	}

	sugs := SuggestShelfNames("2-scripts/demo_repo", "docs/architecture.pdf", TypePDF)
	expected := []string{
		"architecture",
		"docs_architecture",
		"demo_repo_architecture",
		"demo_repo_docs_architecture",
		"2-scripts_demo_repo_docs_architecture",
	}
	if len(sugs) != len(expected) {
		t.Fatalf("expected %v, got %v", expected, sugs)
	}
	for i := range expected {
		if sugs[i] != expected[i] {
			t.Fatalf("sugs[%d]=%q, want %q", i, sugs[i], expected[i])
		}
	}

	distSugs := SuggestShelfNames("2-scripts/zkTokyo2608", "slides/week1/dist", TypeSite)
	hasSlidesWeek1 := false
	for _, s := range distSugs {
		if s == "slides_week1" {
			hasSlidesWeek1 = true
			break
		}
	}
	if !hasSlidesWeek1 {
		t.Fatalf("expected 'slides_week1' (without trailing dist) in %v", distSugs)
	}

	indexSugs := SuggestShelfNames("2-scripts/zkTokyo2608", "slides/week1/index.html", TypeSite)
	hasIndexStripped := false
	for _, s := range indexSugs {
		if s == "slides_week1" {
			hasIndexStripped = true
			break
		}
	}
	if !hasIndexStripped {
		t.Fatalf("expected 'slides_week1' (without trailing index.html) in %v", indexSugs)
	}
}

func TestShelf_AddScanUpdateRenameRemove(t *testing.T) {
	mgr, repoDir, shelfRoot := setupTestEnv(t)

	// Create md, pdf, html+assets, and dist/
	_ = os.MkdirAll(filepath.Join(repoDir, "assets"), 0755)
	_ = os.MkdirAll(filepath.Join(repoDir, "dist", "js"), 0755)
	_ = os.WriteFile(filepath.Join(repoDir, "notes.md"), []byte("# Notes v1\n"), 0644)
	_ = os.WriteFile(filepath.Join(repoDir, "report.pdf"), []byte("%PDF-1.4 v1"), 0644)
	_ = os.WriteFile(filepath.Join(repoDir, "assets", "style.css"), []byte("body { color: red; }"), 0644)
	_ = os.WriteFile(filepath.Join(repoDir, "unused.txt"), []byte("do not include"), 0644)
	_ = os.WriteFile(filepath.Join(repoDir, "view.html"), []byte(`<title>Demo Report</title><meta name="description" content="Quarterly summary"><link rel="stylesheet" href="assets/style.css"><script src="https://cdn.example.com/a.js"></script>`), 0644)
	_ = os.WriteFile(filepath.Join(repoDir, "dist", "index.html"), []byte("<h1>dist</h1>"), 0644)
	_ = os.WriteFile(filepath.Join(repoDir, "dist", "js", "app.js"), []byte("console.log(1)"), 0644)

	// 1. Add md with custom name
	mdItem, err := mgr.Add(AddOptions{Source: "notes.md", Name: "my-notes"})
	if err != nil {
		t.Fatalf("Add md failed: %v", err)
	}
	if mdItem.ShelfRelPath != "md/my-notes.md" {
		t.Fatalf("unexpected md ShelfRelPath: %q", mdItem.ShelfRelPath)
	}

	// 1b. Adding the exact same source again with a different name must be blocked unless -f
	if _, dupErr := mgr.Add(AddOptions{Source: "notes.md", Name: "my-notes-dup"}); dupErr == nil || !strings.Contains(dupErr.Error(), "already shelved") {
		t.Fatalf("expected duplicate source error, got: %v", dupErr)
	}

	// 2. Add html (parsed assets -> site/view.zip containing view.html + assets/style.css, NOT unused.txt)
	htmlItem, err := mgr.Add(AddOptions{Source: "view.html"})
	if err != nil {
		t.Fatalf("Add html failed: %v", err)
	}
	if htmlItem.Type != TypeSite || htmlItem.ShelfRelPath != "site/view.zip" {
		t.Fatalf("unexpected html item: %+v", htmlItem)
	}
	entries := zipFileEntries(t, filepath.Join(shelfRoot, "site", "view.zip"))
	if !entries["view.html"] || !entries["assets/style.css"] || !entries["_meta.json"] || entries["unused.txt"] {
		t.Fatalf("unexpected html zip entries: %+v", entries)
	}

	// Verify _meta.json inside view.zip
	zr, err := zip.OpenReader(filepath.Join(shelfRoot, "site", "view.zip"))
	if err != nil {
		t.Fatalf("open view.zip: %v", err)
	}
	var meta SiteMeta
	for _, f := range zr.File {
		if f.Name == "_meta.json" {
			rc, _ := f.Open()
			b, _ := io.ReadAll(rc)
			rc.Close()
			if uErr := json.Unmarshal(b, &meta); uErr != nil {
				t.Fatalf("unmarshal _meta.json: %v", uErr)
			}
		}
	}
	zr.Close()
	if meta.Title != "Demo Report" || !strings.Contains(meta.Summary, "Quarterly summary") || meta.EntryHTML != "view.html" {
		t.Fatalf("unexpected _meta.json content: %+v", meta)
	}

	// 3. Add dist/ (whole dir zip -> site/demo_repo_dist.zip)
	distItem, err := mgr.Add(AddOptions{Source: "dist"})
	if err != nil {
		t.Fatalf("Add dist failed: %v", err)
	}
	distEntries := zipFileEntries(t, filepath.Join(shelfRoot, filepath.FromSlash(distItem.ShelfRelPath)))
	if !distEntries["index.html"] || !distEntries["js/app.js"] {
		t.Fatalf("unexpected dist zip entries: %+v", distEntries)
	}

	// 3b. Any subdirectory with index.html (not only dist/) is scanned as a directory site candidate
	_ = os.MkdirAll(filepath.Join(repoDir, "japan_dc_registry"), 0755)
	_ = os.WriteFile(filepath.Join(repoDir, "japan_dc_registry", "index.html"), []byte("<h1>Registry</h1>"), 0644)
	_ = os.WriteFile(filepath.Join(repoDir, "japan_dc_registry", "data.json"), []byte(`{"ok":true}`), 0644)

	// 4. Scan should show up_to_date for added and not_shelved for report.pdf & japan_dc_registry
	cands, err := mgr.Scan()
	if err != nil {
		t.Fatalf("Scan failed: %v", err)
	}
	if len(cands) != 7 {
		t.Fatalf("expected 7 candidates, got %d: %+v", len(cands), cands)
	}
	foundRegistryDir := false
	for _, c := range cands {
		if c.SourceRelPath == "japan_dc_registry" && c.Type == TypeSite {
			foundRegistryDir = true
		}
	}
	if !foundRegistryDir {
		t.Fatalf("expected japan_dc_registry directory as TypeSite candidate, got: %+v", cands)
	}

	// 5. Modify assets/style.css -> Scan shows outdated -> Update refreshes view.zip
	_ = os.WriteFile(filepath.Join(repoDir, "assets", "style.css"), []byte("body { color: blue; }"), 0644)
	resList, err := mgr.Update(UpdateOptions{})
	if err != nil {
		t.Fatalf("Update failed: %v", err)
	}
	updatedCount := 0
	for _, r := range resList {
		if r.Action == "updated" && r.Item.Name == "view" {
			updatedCount++
		}
	}
	if updatedCount != 1 {
		t.Fatalf("expected view to be updated once, got results: %+v", resList)
	}

	// 6. Rename view -> final-view (must NOT rename local view.html)
	renamed, err := mgr.Rename("view", "final-view")
	if err != nil {
		t.Fatalf("Rename failed: %v", err)
	}
	if renamed.ShelfRelPath != "site/final-view.zip" {
		t.Fatalf("unexpected renamed path: %q", renamed.ShelfRelPath)
	}
	if _, err := os.Stat(filepath.Join(shelfRoot, "site", "final-view.zip")); err != nil {
		t.Fatalf("expected renamed zip on disk: %v", err)
	}
	if _, err := os.Stat(filepath.Join(repoDir, "view.html")); err != nil {
		t.Fatalf("local view.html must remain untouched: %v", err)
	}

	// 7. Reject slash in Rename
	if _, err := mgr.Rename("final-view", "2026/final-view"); err == nil || !strings.Contains(err.Error(), "not allowed") {
		t.Fatalf("expected slash rejection in Rename, got: %v", err)
	}

	// 8. RenameRepoRelPath updates repo_rel_path when repo moves
	n, err := RenameRepoRelPath("2-scripts/demo_repo", "1-playground/demo_repo_v2")
	if err != nil || n != 3 {
		t.Fatalf("expected 3 items updated on RenameRepoRelPath, got n=%d err=%v", n, err)
	}

	// 9. Remove
	removed, err := mgr.Remove(RemoveOptions{Name: "final-view"})
	if err != nil || removed.Name != "final-view" {
		t.Fatalf("Remove failed: %+v err=%v", removed, err)
	}
	if _, err := os.Stat(filepath.Join(shelfRoot, "site", "final-view.zip")); !os.IsNotExist(err) {
		t.Fatal("expected final-view.zip deleted from disk")
	}
}

func TestScanOffersDirectorySiteAndIndependentContents(t *testing.T) {
	mgr, repoDir, _ := setupTestEnv(t)
	sources := map[string]string{
		"dist/index.html":                "<h1>Home</h1>",
		"dist/report.html":               "<h1>Report</h1>",
		"dist/notes.md":                  "# Notes",
		"dist/manual.pdf":                "%PDF-1.4",
		"dist/nested/index.html":         "<h1>Nested</h1>",
		"dist/nested/guide.htm":          "<h1>Guide</h1>",
		"dist/node_modules/ignored.html": "ignored",
		"dist/assets/app.js":             "console.log('asset')",
	}
	for rel, content := range sources {
		target := filepath.Join(repoDir, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(target), 0755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(target, []byte(content), 0644); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := mgr.Add(AddOptions{Source: "dist"}); err != nil {
		t.Fatal(err)
	}
	cands, err := mgr.Scan()
	if err != nil {
		t.Fatal(err)
	}
	expected := map[string]ItemType{
		"dist":                   TypeSite,
		"dist/index.html":        TypeSite,
		"dist/report.html":       TypeSite,
		"dist/notes.md":          TypeMD,
		"dist/manual.pdf":        TypePDF,
		"dist/nested":            TypeSite,
		"dist/nested/index.html": TypeSite,
		"dist/nested/guide.htm":  TypeSite,
	}
	if len(cands) != len(expected) {
		t.Fatalf("unexpected candidates: %+v", cands)
	}
	for _, cand := range cands {
		if typ, ok := expected[cand.SourceRelPath]; !ok || typ != cand.Type {
			t.Fatalf("unexpected candidate: %+v", cand)
		}
		wantStatus := StatusNotShelved
		if cand.SourceRelPath == "dist" {
			wantStatus = StatusUpToDate
		}
		if cand.Status != wantStatus {
			t.Fatalf("status for %s: got %s, want %s", cand.SourceRelPath, cand.Status, wantStatus)
		}
	}
	// The directory package and its entry HTML remain separately selectable in Scan.
	rows := buildScanRows(cands, "", false, nil)
	if len(rows) != len(expected) {
		t.Fatalf("Scan rows hide candidates: %+v", rows)
	}
	if _, err := mgr.Add(AddOptions{Source: "dist/index.html", Name: "dist_entry"}); err != nil {
		t.Fatalf("independent entry HTML must remain shelfable: %v", err)
	}
}
