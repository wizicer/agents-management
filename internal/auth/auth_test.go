package auth

import (
	"testing"
)

func TestParseKeyMeta(t *testing.T) {
	// 标准 dummy ed25519 公钥测试
	dummyKey := "ssh-ed25519 AAAAC3NzaC1lZDI1NTE5AAAAIG... am-test@controller"
	keyType, fp := parseKeyMeta(dummyKey)
	if keyType != "ssh-ed25519" {
		t.Errorf("expected ssh-ed25519, got %s", keyType)
	}
	if fp == "" {
		t.Errorf("expected non-empty fingerprint")
	}
}

func TestExtractTagParam(t *testing.T) {
	tag := "# am-managed: from=18835 granted_at=2026-11-09T23:05:00Z by=control"
	from := extractTagParam(tag, "from")
	if from != "18835" {
		t.Errorf("expected '18835', got %q", from)
	}

	date := extractTagParam(tag, "granted_at")
	if date != "2026-11-09T23:05:00Z" {
		t.Errorf("expected '2026-11-09T23:05:00Z', got %q", date)
	}
}
