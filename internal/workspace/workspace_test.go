package workspace

import (
	"os"
	"os/exec"
	"path/filepath"
	"testing"
)

func TestDetectContextInCurrentRepo(t *testing.T) {
	worksRoot := t.TempDir()
	t.Setenv("AM_WORKS_ROOT", worksRoot)
	repoRoot := filepath.Join(worksRoot, "team", "project")
	if err := os.MkdirAll(repoRoot, 0755); err != nil {
		t.Fatal(err)
	}
	for _, args := range [][]string{
		{"init", "--initial-branch=main"},
		{"-c", "user.name=Test", "-c", "user.email=test@example.com", "commit", "--allow-empty", "-m", "Initial commit"},
	} {
		cmd := exec.Command("git", args...)
		cmd.Dir = repoRoot
		if output, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v\n%s", args, err, output)
		}
	}
	t.Chdir(repoRoot)

	info, err := DetectContext()
	if err != nil {
		t.Fatalf("DetectContext failed: %v", err)
	}

	if info.RepoRoot == "" {
		t.Errorf("expected non-empty RepoRoot")
	}

	if info.RelPath == "" {
		t.Errorf("expected non-empty RelPath")
	}

	expectedRel := "team/project"
	if info.RelPath != expectedRel {
		t.Errorf("expected RelPath %q, got %q", expectedRel, info.RelPath)
	}

	if info.Branch == "" {
		t.Errorf("expected non-empty Branch")
	}

	if !info.IsGitRepo {
		t.Errorf("expected IsGitRepo to be true")
	}
}

func TestWorksValidationOutsideWorks(t *testing.T) {
	// Create a temporary directory outside the Works root for an isolated test.
	tempDir, err := os.MkdirTemp("", "not_in_works_*")
	if err != nil {
		t.Fatal(err)
	}
	defer os.RemoveAll(tempDir)

	origWd, _ := os.Getwd()
	defer os.Chdir(origWd)

	if err := os.Chdir(tempDir); err != nil {
		t.Fatal(err)
	}

	_, err = DetectContext()
	if err == nil {
		t.Errorf("expected error when detecting context outside git repo and outside ~/Works/, got nil")
	}
}

func TestDetectContextInNonGitWorksDir(t *testing.T) {
	tempWorks := t.TempDir()
	t.Setenv("AM_WORKS_ROOT", tempWorks)

	subProj := filepath.Join(tempWorks, "category", "my-new-project")
	if err := os.MkdirAll(subProj, 0755); err != nil {
		t.Fatal(err)
	}

	origWd, _ := os.Getwd()
	defer os.Chdir(origWd)

	if err := os.Chdir(subProj); err != nil {
		t.Fatal(err)
	}

	info, err := DetectContext()
	if err != nil {
		t.Fatalf("DetectContext failed in non-git works directory: %v", err)
	}

	if info.IsGitRepo {
		t.Errorf("expected IsGitRepo to be false, got true")
	}

	if info.Branch != "" {
		t.Errorf("expected empty Branch, got %q", info.Branch)
	}

	expectedRel := filepath.ToSlash("category/my-new-project")
	if info.RelPath != expectedRel {
		t.Errorf("expected RelPath %q, got %q", expectedRel, info.RelPath)
	}

	expectedRoot, _ := filepath.EvalSymlinks(subProj)
	if info.RepoRoot != expectedRoot {
		t.Errorf("expected RepoRoot %q, got %q", expectedRoot, info.RepoRoot)
	}
}
