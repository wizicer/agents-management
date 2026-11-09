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
