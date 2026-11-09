package workspace

import (
	"os"
	"path/filepath"
	"testing"
)

func TestDetectContextInCurrentRepo(t *testing.T) {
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

	expectedRel := filepath.ToSlash("2-scripts/ops/agents_management")
	if info.RelPath != expectedRel {
		t.Errorf("expected RelPath %q, got %q", expectedRel, info.RelPath)
	}

	if info.Branch == "" {
		t.Errorf("expected non-empty Branch")
	}
}

func TestWorksValidationOutsideWorks(t *testing.T) {
	// 创建临时目录（非 ~/Works/ 下）进行独立测试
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
