package untracked

import (
	"os"
	"path/filepath"
	"testing"

	"agents_management/internal/runner"
	"agents_management/internal/workspace"
)

func TestParseByteSize(t *testing.T) {
	tests := []struct {
		input    string
		expected int64
	}{
		{"", 300 * 1024 * 1024},
		{"10M", 10 * 1024 * 1024},
		{"10MB", 10 * 1024 * 1024},
		{"500K", 500 * 1024},
		{"1G", 1024 * 1024 * 1024},
		{"1024B", 1024},
		{"0", 0},
		{"none", 0},
		{"unlimited", 0},
	}

	for _, tt := range tests {
		actual, err := parseByteSize(tt.input)
		if err != nil {
			t.Errorf("parseByteSize(%q) unexpected error: %v", tt.input, err)
		}
		if actual != tt.expected {
			t.Errorf("parseByteSize(%q) = %d, expected %d", tt.input, actual, tt.expected)
		}
	}
}

func TestFormatBytes(t *testing.T) {
	if s := formatBytes(500); s != "500 B" {
		t.Errorf("expected '500 B', got %q", s)
	}
	if s := formatBytes(10 * 1024 * 1024); s != "10.0 MB" {
		t.Errorf("expected '10.0 MB', got %q", s)
	}
}

func TestParseRemoteFileList(t *testing.T) {
	raw := `
1048576 file1.bin
2048 notes.txt
52428800 "nested/big_data.csv"
1024 "space name.json"
2048 nested/path with space/report.pdf
4096 "中文 报告.txt"
`
	files := parseRemoteFileList(raw)
	if len(files) != 6 {
		t.Fatalf("expected 6 files, got %d", len(files))
	}
	if files[0].RelPath != "file1.bin" || files[0].SizeBytes != 1048576 {
		t.Errorf("unexpected file 0: %+v", files[0])
	}
	if files[1].RelPath != "notes.txt" || files[1].SizeBytes != 2048 {
		t.Errorf("unexpected file 1: %+v", files[1])
	}
	if files[2].RelPath != "nested/big_data.csv" || files[2].SizeBytes != 52428800 {
		t.Errorf("unexpected file 2: %+v", files[2])
	}
	if files[3].RelPath != "space name.json" || files[3].SizeBytes != 1024 {
		t.Errorf("unexpected file 3: %+v", files[3])
	}
	if files[4].RelPath != "nested/path with space/report.pdf" || files[4].SizeBytes != 2048 {
		t.Errorf("unexpected file 4: %+v", files[4])
	}
	if files[5].RelPath != "中文 报告.txt" || files[5].SizeBytes != 4096 {
		t.Errorf("unexpected file 5: %+v", files[5])
	}
}

func TestFilterFilesByPaths(t *testing.T) {
	files := []string{"ref/a.pdf", "ref/b.pdf", "doc/readme.md", "main.go"}

	// 1. Select the entire workspace with ".".
	f1 := FilterFilesByPaths(files, []string{"."})
	if len(f1) != 4 {
		t.Errorf("expected 4 files for '.', got %d", len(f1))
	}

	// 2. Select one directory.
	f2 := FilterFilesByPaths(files, []string{"ref"})
	if len(f2) != 2 || f2[0] != "ref/a.pdf" {
		t.Errorf("expected 2 ref files, got %v", f2)
	}

	// 3. Select multiple paths.
	f3 := FilterFilesByPaths(files, []string{"doc/readme.md", "main.go"})
	if len(f3) != 2 {
		t.Errorf("expected 2 files, got %v", f3)
	}

	// 4. An empty path list selects everything.
	f4 := FilterFilesByPaths(files, nil)
	if len(f4) != 4 {
		t.Errorf("expected 4 files for nil paths, got %d", len(f4))
	}
}

func TestFilterFilesByPaths_Wildcards(t *testing.T) {
	files := []string{
		"archive.zip",
		"backup.zip",
		"data/dump.zip",
		"data/sample.json",
		"images/logo.png",
		"src/main.go",
	}

	// 1. Match all ZIP files recursively with *.zip.
	f1 := FilterFilesByPaths(files, []string{"*.zip"})
	if len(f1) != 3 {
		t.Fatalf("expected 3 zip files, got %d: %v", len(f1), f1)
	}

	// 2. Restrict a wildcard to data/*.zip.
	f2 := FilterFilesByPaths(files, []string{"data/*.zip"})
	if len(f2) != 1 || f2[0] != "data/dump.zip" {
		t.Fatalf("expected 1 data zip file, got %v", f2)
	}

	// 3. Combine multiple wildcard patterns.
	f3 := FilterFilesByPaths(files, []string{"*.png", "*.json"})
	if len(f3) != 2 {
		t.Fatalf("expected 2 files for png and json, got %d: %v", len(f3), f3)
	}
}

func TestGetLocalUntrackedFiles_SpacesAndUnicode(t *testing.T) {
	tempDir := t.TempDir()
	r := runner.New(false, true)
	_, err := r.RunLocal(tempDir, "git", "init")
	if err != nil {
		t.Fatalf("git init failed: %v", err)
	}

	f1 := filepath.Join(tempDir, "space file.txt")
	f2 := filepath.Join(tempDir, "中文 测试.txt")
	if err := os.WriteFile(f1, []byte("123"), 0644); err != nil {
		t.Fatalf("write f1 failed: %v", err)
	}
	if err := os.WriteFile(f2, []byte("456"), 0644); err != nil {
		t.Fatalf("write f2 failed: %v", err)
	}

	mgr := &UntrackedManager{
		Runner: r,
		WS: &workspace.Info{
			RepoRoot: tempDir,
		},
	}
	files, err := mgr.getLocalUntrackedFiles()
	if err != nil {
		t.Fatalf("getLocalUntrackedFiles failed: %v", err)
	}

	if len(files) != 2 {
		t.Fatalf("expected 2 files, got %d: %v", len(files), files)
	}

	hasSpace := false
	hasChinese := false
	for _, f := range files {
		if f == "space file.txt" {
			hasSpace = true
		}
		if f == "中文 测试.txt" {
			hasChinese = true
		}
	}

	if !hasSpace {
		t.Errorf("expected 'space file.txt' in untracked files: %v", files)
	}
	if !hasChinese {
		t.Errorf("expected '中文 测试.txt' in untracked files: %v", files)
	}
}
