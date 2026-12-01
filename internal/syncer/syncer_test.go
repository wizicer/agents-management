package syncer

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"agents_management/internal/runner"
	"agents_management/internal/workspace"
)

func TestSyncerInit(t *testing.T) {
	r := runner.New(false, true)
	ws := &workspace.Info{
		RepoRoot: "/tmp/test",
		RelPath:  "ops/test",
		Branch:   "main",
	}
	s := New(r, ws)
	if s.WS.RelPath != "ops/test" {
		t.Fatalf("expected RelPath ops/test, got %s", s.WS.RelPath)
	}
	if s.WS.Branch != "main" {
		t.Fatalf("expected Branch main, got %s", s.WS.Branch)
	}
}

func TestPullOptions(t *testing.T) {
	opts := PullOptions{
		Branch: "feature-1",
		Rebase: true,
	}
	if opts.Branch != "feature-1" || !opts.Rebase {
		t.Fatalf("unexpected PullOptions values: %+v", opts)
	}
}

func TestVerifyLocalDirCleanForClone_EmptyDir(t *testing.T) {
	tmpDir := t.TempDir()
	if err := VerifyLocalDirCleanForClone(tmpDir); err != nil {
		t.Fatalf("expected nil for empty dir, got %v", err)
	}
}

func TestVerifyLocalDirCleanForClone_BenignSystemFiles(t *testing.T) {
	tmpDir := t.TempDir()
	dsStore := filepath.Join(tmpDir, ".DS_Store")
	thumbs := filepath.Join(tmpDir, "Thumbs.db")
	if err := os.WriteFile(dsStore, []byte("dummy"), 0644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(thumbs, []byte("dummy"), 0644); err != nil {
		t.Fatal(err)
	}

	if err := VerifyLocalDirCleanForClone(tmpDir); err != nil {
		t.Fatalf("expected nil for dir with benign files, got %v", err)
	}

	// Verify benign files were cleaned up
	entries, err := os.ReadDir(tmpDir)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 0 {
		t.Fatalf("expected 0 entries after cleanup, got %d", len(entries))
	}
}

func TestVerifyLocalDirCleanForClone_NonEmptyDir(t *testing.T) {
	tmpDir := t.TempDir()
	filePath := filepath.Join(tmpDir, "preexisting.txt")
	subDirPath := filepath.Join(tmpDir, "subdir")

	if err := os.WriteFile(filePath, []byte("user data"), 0644); err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(subDirPath, 0755); err != nil {
		t.Fatal(err)
	}

	err := VerifyLocalDirCleanForClone(tmpDir)
	if err == nil {
		t.Fatalf("expected error for non-empty dir, got nil")
	}

	errMsg := err.Error()
	if !strings.Contains(errMsg, "preexisting.txt") || !strings.Contains(errMsg, "subdir/") {
		t.Errorf("expected error message to contain existing items, got: %s", errMsg)
	}

	// Verify user files were NOT deleted
	if _, err := os.Stat(filePath); os.IsNotExist(err) {
		t.Errorf("preexisting.txt was unexpectedly deleted")
	}
}

func TestVerifyLocalDirCleanForClone_NonExistentDir(t *testing.T) {
	tmpDir := t.TempDir()
	targetDir := filepath.Join(tmpDir, "new_project")

	if err := VerifyLocalDirCleanForClone(targetDir); err != nil {
		t.Fatalf("expected nil for non-existent dir, got %v", err)
	}

	if fi, err := os.Stat(targetDir); err != nil || !fi.IsDir() {
		t.Fatalf("expected targetDir to be created as directory")
	}
}

func TestColdStartCloneRemovesOrigin(t *testing.T) {
	sourceDir := t.TempDir()
	r := runner.New(false, true)
	if _, err := r.RunLocal(sourceDir, "git", "init"); err != nil {
		t.Skip("git not available")
	}
	_ = os.WriteFile(filepath.Join(sourceDir, "file.txt"), []byte("hello"), 0644)
	_, _ = r.RunLocal(sourceDir, "git", "config", "user.name", "TestUser")
	_, _ = r.RunLocal(sourceDir, "git", "config", "user.email", "test@example.com")
	_, _ = r.RunLocal(sourceDir, "git", "add", "file.txt")
	_, _ = r.RunLocal(sourceDir, "git", "commit", "-m", "init")

	destDir := t.TempDir()
	if _, err := r.RunLocal(destDir, "git", "clone", sourceDir, "."); err != nil {
		t.Fatalf("failed to clone: %v", err)
	}

	resBefore, _ := r.RunLocal(destDir, "git", "remote")
	if !strings.Contains(resBefore.Stdout, "origin") {
		t.Fatalf("expected origin remote before cleanup, got %q", resBefore.Stdout)
	}

	_, err := r.RunLocal(destDir, "git", "remote", "remove", "origin")
	if err != nil {
		t.Fatalf("failed to remove origin: %v", err)
	}

	resAfter, _ := r.RunLocal(destDir, "git", "remote")
	if strings.TrimSpace(resAfter.Stdout) != "" {
		t.Fatalf("expected empty remotes after cleanup, got %q", resAfter.Stdout)
	}
}

func TestForcePullBlockedWhenLocalDirty(t *testing.T) {
	repoDir := t.TempDir()
	r := runner.New(false, true)
	if _, err := r.RunLocal(repoDir, "git", "init", "-b", "main"); err != nil {
		t.Skip("git not available")
	}
	_ = os.WriteFile(filepath.Join(repoDir, "file.txt"), []byte("v1\n"), 0644)
	_, _ = r.RunLocal(repoDir, "git", "config", "user.name", "TestUser")
	_, _ = r.RunLocal(repoDir, "git", "config", "user.email", "test@example.com")
	_, _ = r.RunLocal(repoDir, "git", "add", "file.txt")
	_, _ = r.RunLocal(repoDir, "git", "commit", "-m", "init")

	// Create an uncommitted change in a local tracked file.
	_ = os.WriteFile(filepath.Join(repoDir, "file.txt"), []byte("v2-dirty\n"), 0644)

	s := New(r, &workspace.Info{
		RepoRoot:  repoDir,
		RelPath:   "2-scripts/test",
		Branch:    "main",
		IsGitRepo: true,
	})
	err := s.Pull("dummy-node", PullOptions{Branch: "main", Force: true})
	if err == nil || !strings.Contains(err.Error(), "uncommitted tracked changes") {
		t.Fatalf("expected force-pull dirty guard error, got: %v", err)
	}
}
