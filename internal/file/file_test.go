package file

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"agents_management/internal/runner"
	"agents_management/internal/workspace"
)

func TestParseRemoteFileList(t *testing.T) {
	raw := `1024 target/debug/app
2048 ./target/release/app
512 "data/sample.json"
`
	files := parseRemoteFileList(raw)
	if len(files) != 3 {
		t.Fatalf("expected 3 files, got %d", len(files))
	}

	if files[0].RelPath != "data/sample.json" || files[0].SizeBytes != 512 {
		t.Errorf("unexpected file 0: %+v", files[0])
	}
	if files[1].RelPath != "target/debug/app" || files[1].SizeBytes != 1024 {
		t.Errorf("unexpected file 1: %+v", files[1])
	}
	if files[2].RelPath != "target/release/app" || files[2].SizeBytes != 2048 {
		t.Errorf("unexpected file 2: %+v", files[2])
	}
}

func TestCollectLocalFiles(t *testing.T) {
	tmpDir, err := os.MkdirTemp("", "am-file-test-*")
	if err != nil {
		t.Fatal(err)
	}
	defer os.RemoveAll(tmpDir)

	// 创建结构:
	// target/
	//   debug/
	//     app.exe (5 bytes)
	//   build.log (10 bytes)
	// single.txt (4 bytes)
	// .git/
	//   config (ignore)
	targetDir := filepath.Join(tmpDir, "target", "debug")
	if err := os.MkdirAll(targetDir, 0755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(targetDir, "app.exe"), []byte("hello"), 0644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(tmpDir, "target", "build.log"), []byte("0123456789"), 0644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(tmpDir, "single.txt"), []byte("test"), 0644); err != nil {
		t.Fatal(err)
	}

	gitDir := filepath.Join(tmpDir, ".git")
	_ = os.MkdirAll(gitDir, 0755)
	_ = os.WriteFile(filepath.Join(gitDir, "config"), []byte("git config"), 0644)

	ws := &workspace.Info{
		RepoRoot: tmpDir,
		RelPath:  "test/repo",
		Branch:   "main",
	}
	r := runner.New(false, true)
	mgr := New(r, ws)

	// 测试同时传入目录 target 与单个文件 single.txt
	files, err := mgr.collectLocalFiles([]string{
		filepath.Join(tmpDir, "target"),
		filepath.Join(tmpDir, "single.txt"),
	})
	if err != nil {
		t.Fatalf("collectLocalFiles error: %v", err)
	}

	if len(files) != 3 {
		t.Fatalf("expected 3 files, got %d", len(files))
	}

	expectedMap := map[string]int64{
		"single.txt":           4,
		"target/build.log":     10,
		"target/debug/app.exe": 5,
	}

	for _, f := range files {
		expectedSize, ok := expectedMap[f.RelPath]
		if !ok {
			t.Errorf("unexpected file in collected list: %s", f.RelPath)
		} else if f.SizeBytes != expectedSize {
			t.Errorf("file %s expected size %d, got %d", f.RelPath, expectedSize, f.SizeBytes)
		}
	}
}

func TestNormalizeTargetPaths(t *testing.T) {
	tmpDir, err := os.MkdirTemp("", "am-normalize-test-*")
	if err != nil {
		t.Fatal(err)
	}
	defer os.RemoveAll(tmpDir)

	ws := &workspace.Info{
		RepoRoot: tmpDir,
		RelPath:  "test/repo",
		Branch:   "main",
	}
	mgr := New(runner.New(false, true), ws)

	paths, err := mgr.normalizeTargetPaths([]string{
		filepath.Join(tmpDir, "target/debug"),
		filepath.Join(tmpDir, "dist"),
	})
	if err != nil {
		t.Fatalf("normalizeTargetPaths failed: %v", err)
	}

	if len(paths) != 2 || paths[0] != "target/debug" || paths[1] != "dist" {
		t.Fatalf("unexpected normalized paths: %+v", paths)
	}

	// 测试路径逃逸
	_, err = mgr.normalizeTargetPaths([]string{"/etc/passwd"})
	if err == nil {
		t.Errorf("expected error for path outside workspace")
	}
}

func TestParseScanError(t *testing.T) {
	// 1. 目标子路径不存在
	err1 := parseScanError(os.ErrNotExist, "AM_NOT_FOUND:ref\n", "node-a", "C:/Works/repo")
	if err1 == nil || !filepath.IsAbs(filepath.Clean("/dummy")) { // basic check
	}
	if !strings.Contains(err1.Error(), "remote path not found: \"ref\" on node-a") {
		t.Errorf("unexpected error message: %v", err1)
	}

	// 2. 远端工作区本身不存在
	err2 := parseScanError(os.ErrNotExist, "AM_WS_NOT_FOUND:C:/Works/repo\n", "node-a", "C:/Works/repo")
	if !strings.Contains(err2.Error(), "remote workspace does not exist at C:/Works/repo on node-a") {
		t.Errorf("unexpected error message: %v", err2)
	}
}

func TestHasWildcard(t *testing.T) {
	if !HasWildcard("*.zip") {
		t.Errorf("expected true for *.zip")
	}
	if !HasWildcard("data/file?.txt") {
		t.Errorf("expected true for ?")
	}
	if !HasWildcard("archive[0-9].tar") {
		t.Errorf("expected true for []")
	}
	if HasWildcard("regular/path/file.txt") {
		t.Errorf("expected false for regular path")
	}
}

func TestCollectLocalFiles_Wildcards(t *testing.T) {
	tmpDir := t.TempDir()

	_ = os.WriteFile(filepath.Join(tmpDir, "app.zip"), []byte("123"), 0644)
	_ = os.WriteFile(filepath.Join(tmpDir, "backup.zip"), []byte("4567"), 0644)
	_ = os.WriteFile(filepath.Join(tmpDir, "other.tar"), []byte("89"), 0644)

	subDir := filepath.Join(tmpDir, "nested")
	_ = os.MkdirAll(subDir, 0755)
	_ = os.WriteFile(filepath.Join(subDir, "inner.zip"), []byte("0"), 0644)

	ws := &workspace.Info{
		RepoRoot: tmpDir,
		RelPath:  "test/repo",
		Branch:   "main",
	}
	mgr := New(runner.New(false, true), ws)

	// 1. 使用 *.zip 递归收集所有 zip 文件
	files, err := mgr.collectLocalFiles([]string{filepath.Join(tmpDir, "*.zip")})
	if err != nil {
		t.Fatalf("collectLocalFiles with wildcard failed: %v", err)
	}

	if len(files) != 3 {
		t.Fatalf("expected 3 zip files, got %d: %+v", len(files), files)
	}

	// 2. 模式未匹配到任何文件报错
	_, err = mgr.collectLocalFiles([]string{filepath.Join(tmpDir, "*.nonexistent")})
	if err == nil {
		t.Fatalf("expected error for non-matching wildcard pattern, got nil")
	}

	// 3. 指定子目录通配符 nested/*.zip 仅匹配子目录
	subFiles, err := mgr.collectLocalFiles([]string{filepath.Join(tmpDir, "nested", "*.zip")})
	if err != nil {
		t.Fatalf("collectLocalFiles with nested/*.zip failed: %v", err)
	}
	if len(subFiles) != 1 || subFiles[0].RelPath != "nested/inner.zip" {
		t.Fatalf("expected 1 nested file, got %+v", subFiles)
	}
}
