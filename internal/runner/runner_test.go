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

func TestNodeEnvPersistentCache(t *testing.T) {
	cfgDir := t.TempDir()
	t.Setenv("AM_CONFIG_DIR", cfgDir)

	r1 := New(false, true)
	r1.cacheNodeEnv("macmini", &NodeEnv{OS: "darwin", IsWindows: false})

	// 新的 Runner 实例应直接从全局磁盘缓存命中，无需任何 SSH 连接
	r2 := New(false, true)
	env, err := r2.DetectNodeEnv("macmini")
	if err != nil {
		t.Fatalf("expected disk cache hit, got err: %v", err)
	}
	if env.OS != "darwin" || env.IsWindows {
		t.Fatalf("unexpected cached env: %+v", env)
	}

	// 验证 InvalidateNodeEnv 同步清除内存与磁盘缓存
	r2.InvalidateNodeEnv("macmini")
	if _, ok := loadNodeEnvFromDisk("macmini"); ok {
		t.Fatalf("expected node_env_cache.json entry removed after InvalidateNodeEnv")
	}
}
