package untracked

import (
	"testing"
)

func TestParseByteSize(t *testing.T) {
	tests := []struct {
		input    string
		expected int64
	}{
		{"", 25 * 1024 * 1024},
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
`
	files := parseRemoteFileList(raw)
	if len(files) != 3 {
		t.Fatalf("expected 3 files, got %d", len(files))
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
}
