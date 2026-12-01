package archive

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"agents_management/internal/config"
	"agents_management/internal/runner"
	"agents_management/internal/workspace"
)

func TestArchiveTUIModelFilterAndRestoreGuard(t *testing.T) {
	tmpBase := t.TempDir()
	worksRoot := filepath.Join(tmpBase, "Works")
	archiveRoot := filepath.Join(tmpBase, "OneDrive", "Backup", "git")

	repoA := filepath.Join(worksRoot, "1-app", "alpha")
	repoB := filepath.Join(worksRoot, "2-scripts", "beta")
	if err := os.MkdirAll(repoA, 0755); err != nil {
		t.Fatal(err)
	}
	initTestRepo(t, repoA)
	if err := os.MkdirAll(repoB, 0755); err != nil {
		t.Fatal(err)
	}
	initTestRepo(t, repoB)

	t.Setenv("HOME", tmpBase)
	t.Setenv("AM_WORKS_ROOT", worksRoot)
	t.Setenv("AM_ARCHIVE_DIR", archiveRoot)

	cfg, err := config.New()
	if err != nil {
		t.Fatal(err)
	}

	// Archive repoA and repoB.
	mgrA := New(runner.New(false, true), &workspace.Info{RepoRoot: repoA, RelPath: "1-app/alpha", Branch: "main", IsGitRepo: true}, cfg)
	if err := mgrA.Archive(ArchiveOptions{Force: true, Purge: true, WithIgnored: true}); err != nil {
		t.Fatalf("archive A failed: %v", err)
	}
	mgrB := New(runner.New(false, true), &workspace.Info{RepoRoot: repoB, RelPath: "2-scripts/beta", Branch: "main", IsGitRepo: true}, cfg)
	if err := mgrB.Archive(ArchiveOptions{Force: true, Purge: true, WithIgnored: true}); err != nil {
		t.Fatalf("archive B failed: %v", err)
	}

	model := &archiveTUIModel{
		Mgr:         mgrA,
		ArchiveRoot: archiveRoot,
		WorksRoot:   worksRoot,
		Screen:      tuiScreenRepos,
	}
	model.reloadRepos()

	if len(model.Repos) != 2 {
		t.Fatalf("expected 2 archived repos, got %d", len(model.Repos))
	}

	// Test filtering.
	model.FilterQuery = "beta"
	model.applyFilter()
	if len(model.FilteredIdx) != 1 || model.currentRepo().RelPath != "2-scripts/beta" {
		t.Fatalf("expected filter 'beta' to match 2-scripts/beta")
	}

	// Reject restoration into a non-empty local directory.
	if err := os.WriteFile(filepath.Join(repoB, "blocker.txt"), []byte("x"), 0644); err != nil {
		t.Fatal(err)
	}
	model.Screen = tuiScreenVersions
	model.promptRestoreSelected()
	if model.ConfirmPrompt != "" {
		t.Fatalf("expected no confirm prompt when target dir is non-empty")
	}
	if !model.StatusIsError || !strings.Contains(model.StatusMessage, "not empty") {
		t.Fatalf("expected non-empty error status, got: %q", model.StatusMessage)
	}

	// Allow restoration after removing the blocker.
	_ = os.Remove(filepath.Join(repoB, "blocker.txt"))
	model.StatusMessage = ""
	model.StatusIsError = false
	model.promptRestoreSelected()
	if model.ConfirmPrompt == "" || model.ConfirmAction == nil {
		t.Fatalf("expected confirm prompt when target dir is empty")
	}
	model.ConfirmAction()
	if model.StatusIsError {
		t.Fatalf("expected restore success, got error: %s", model.StatusMessage)
	}
	if _, err := os.Stat(filepath.Join(repoB, "README.md")); err != nil {
		t.Fatalf("expected README.md restored: %v", err)
	}
}

func TestInspectLocalStatusAndFormatBytes(t *testing.T) {
	tmp := t.TempDir()
	missing := filepath.Join(tmp, "missing")
	if got := inspectLocalStatus(missing); got != "missing" {
		t.Fatalf("expected missing, got %s", got)
	}

	empty := filepath.Join(tmp, "empty")
	_ = os.MkdirAll(empty, 0755)
	if got := inspectLocalStatus(empty); got != "empty" {
		t.Fatalf("expected empty, got %s", got)
	}

	_ = os.WriteFile(filepath.Join(empty, "f"), []byte("1"), 0644)
	if got := inspectLocalStatus(empty); got != "non-empty" {
		t.Fatalf("expected non-empty, got %s", got)
	}

	if got := formatArchiveBytes(1536); got != "1.5 KB" {
		t.Fatalf("expected 1.5 KB, got %s", got)
	}
}
