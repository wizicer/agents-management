package runner

import (
	"encoding/base64"
	"strings"
	"testing"
	"unicode/utf16"
)

func TestLocalRunner(t *testing.T) {
	r := New(false, false)
	res, err := r.RunLocal("", "echo", "hello", "am")
	if err != nil {
		t.Fatalf("RunLocal failed: %v", err)
	}
	if res.Stdout != "hello am" {
		t.Errorf("expected 'hello am', got %q", res.Stdout)
	}
}

func TestLocalRunnerPipe(t *testing.T) {
	r := New(false, false)
	reader := strings.NewReader("piped data test")
	res, err := r.RunLocalStreamInPipe("", reader, "cat")
	if err != nil {
		t.Fatalf("RunLocalStreamInPipe failed: %v", err)
	}
	if res.Stdout != "piped data test" {
		t.Errorf("expected 'piped data test', got %q", res.Stdout)
	}
}

func TestEncodePowerShell(t *testing.T) {
	original := "Write-Output 'Hello from Go'\n$var = 123"
	encoded := EncodePowerShell(original)
	if encoded == "" {
		t.Fatalf("EncodePowerShell returned empty string")
	}

	// 解码还原测试
	rawBytes, err := base64.StdEncoding.DecodeString(encoded)
	if err != nil {
		t.Fatalf("failed to decode base64: %v", err)
	}
	if len(rawBytes)%2 != 0 {
		t.Fatalf("UTF-16LE bytes length must be even, got %d", len(rawBytes))
	}

	u16s := make([]uint16, len(rawBytes)/2)
	for i := 0; i < len(u16s); i++ {
		u16s[i] = uint16(rawBytes[i*2]) | (uint16(rawBytes[i*2+1]) << 8)
	}
	decodedStr := string(utf16.Decode(u16s))

	if decodedStr != original {
		t.Errorf("roundtrip mismatch:\nexpected: %q\ngot:      %q", original, decodedStr)
	}
}
