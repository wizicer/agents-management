package auth

import (
	"strings"
	"testing"
)

func TestParseKeyMeta(t *testing.T) {
	// 标准 dummy ed25519 公钥测试
	dummyKey := "ssh-ed25519 AAAAC3NzaC1lZDI1NTE5AAAAINdamAGCsQq31Uv+08lkBzoO4XLz2qYjJa8CGmj3B1Ea test@node"
	keyType, fp := parseKeyMeta(dummyKey)
	if keyType != "ssh-ed25519" {
		t.Errorf("expected ssh-ed25519, got %s", keyType)
	}
	if !strings.HasPrefix(fp, "SHA256:") {
		t.Errorf("expected SHA256: prefix in fingerprint, got %q", fp)
	}

	// 错误格式公钥
	badType, badFp := parseKeyMeta("invalid-key")
	if badType != "unknown" || badFp != "unknown" {
		t.Errorf("expected unknown for invalid key, got %s, %s", badType, badFp)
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

	missing := extractTagParam(tag, "nonexistent")
	if missing != "" {
		t.Errorf("expected empty string for missing tag param, got %q", missing)
	}
}

func TestExtractAndValidatePublicKey(t *testing.T) {
	validEd25519 := "ssh-ed25519 AAAAC3NzaC1lZDI1NTE5AAAAINdamAGCsQq31Uv+08lkBzoO4XLz2qYjJa8CGmj3B1Ea test@node-a"
	validRSA := "ssh-rsa dGhpcy1pcy1hLXZhbGlkLXJzYS1rZXktcGF5bG9hZC1mb3ItdGVzdGluZw== user@host"
	validECDSA := "ecdsa-sha2-nistp256 dGhpcy1pcy1hLXZhbGlkLWVjZHNhLWtleS1wYXlsb2FkLXRlc3Rpbmc= admin@cluster"

	// 1. 单行合法公钥测试
	key, err := ExtractAndValidatePublicKey(validEd25519)
	if err != nil || key != validEd25519 {
		t.Fatalf("failed to validate valid ed25519 key: %v", err)
	}

	// 2. 带 Windows CRLF 换行测试
	keyWithCRLF := "\r\n  " + validRSA + "  \r\n"
	key, err = ExtractAndValidatePublicKey(keyWithCRLF)
	if err != nil || key != validRSA {
		t.Fatalf("failed to validate key with CRLF: %v", err)
	}

	// 3. 夹杂在复杂多行输出、CLIXML 进度流、MOTD 问候语中的公钥提取测试
	noisyOutput := `
#< CLIXML
<Objs Version="1.1.0.1" xmlns="http://schemas.microsoft.com/powershell/2004/04"><Obj S="progress" RefId="0"><TN RefId="0"><T>System.Management.Automation.PSCustomObject</T><T>System.Object</T></TN><MS><I64 N="SourceId">1</I64><PR N="Record"><AV>Preparing modules for first use.</AV><AI>0</AI><Nil /><PI>-1</PI><PC>-1</PC><T>Completed</T><SR>-1</SR><SD> </SD></PR></MS></Obj></Objs>
Welcome to Ubuntu 22.04.4 LTS (GNU/Linux 5.15.0-generic x86_64)
# System information as of Mon Nov 9 23:42:00 CST 2026

` + validECDSA + `

Have a lot of fun...
`
	key, err = ExtractAndValidatePublicKey(noisyOutput)
	if err != nil || key != validECDSA {
		t.Fatalf("failed to extract valid ECDSA key from noisy stream: %v (got %q)", err, key)
	}

	// 4. 空字符串测试
	if _, err := ExtractAndValidatePublicKey(""); err == nil {
		t.Errorf("expected error for empty string, got nil")
	}

	// 5. 纯空白与换行测试
	if _, err := ExtractAndValidatePublicKey("   \r\n\t  \n  "); err == nil {
		t.Errorf("expected error for whitespace only, got nil")
	}

	// 6. 纯注释与无效文本测试
	if _, err := ExtractAndValidatePublicKey("# Just a comment\nSome invalid output text"); err == nil {
		t.Errorf("expected error for text without valid key, got nil")
	}

	// 7. 未知或不支持的公钥类型
	if _, err := ExtractAndValidatePublicKey("ssh-unknown-type AAAAC3NzaC1... test@host"); err == nil {
		t.Errorf("expected error for unsupported key type, got nil")
	}

	// 8. 非法 Base64 编码
	if _, err := ExtractAndValidatePublicKey("ssh-ed25519 !!!not-a-valid-base64!!! test@host"); err == nil {
		t.Errorf("expected error for invalid base64, got nil")
	}

	// 9. 字段不全（缺少 base64 数据）
	if _, err := ExtractAndValidatePublicKey("ssh-ed25519"); err == nil {
		t.Errorf("expected error for incomplete key, got nil")
	}
}

func TestParseManagedAuthorizedKeys(t *testing.T) {
	raw := `
# An unmanaged existing public key
ssh-ed25519 AAAAC3NzaC1lZDI1NTE5AAAAIExistingAdminKey111111111111111111111 admin@master

# am-managed: from=18835 granted_at=2026-11-09T23:00:00Z
ssh-ed25519 AAAAC3NzaC1lZDI1NTE5AAAAINdamAGCsQq31Uv+08lkBzoO4XLz2qYjJa8CGmj3B1Ea test@node-a

# am-managed: from=node-b granted_at=2026-11-09T23:10:00Z
ecdsa-sha2-nistp256 AAAAE2VjZHNhLXNoYTItbmlzdHAyNTYAAAAIbmlzdHAyNTYAAABB... bot@worker

# Duplicate entry (e.g. from user auth and admin auth files)
# am-managed: from=18835 granted_at=2026-11-09T23:00:00Z
ssh-ed25519 AAAAC3NzaC1lZDI1NTE5AAAAINdamAGCsQq31Uv+08lkBzoO4XLz2qYjJa8CGmj3B1Ea test@node-a
`
	entries := parseManagedAuthorizedKeys(raw)
	if len(entries) != 2 {
		t.Fatalf("expected exactly 2 managed entries (with duplicates removed and unmanaged key ignored), got %d", len(entries))
	}

	if entries[0].FromNode != "18835" || entries[0].KeyType != "ssh-ed25519" {
		t.Errorf("unexpected entry 0: %+v", entries[0])
	}
	if entries[1].FromNode != "node-b" || entries[1].KeyType != "ecdsa-sha2-nistp256" {
		t.Errorf("unexpected entry 1: %+v", entries[1])
	}
}

func TestParseSSHConfigGOutput(t *testing.T) {
	sampleGOutput := `
host node-lab
user testuser
hostname 192.0.2.10
port 2200
addressfamily any
batchmode no
`
	cfg := ParseSSHConfigGOutput(sampleGOutput, "node-lab")
	if cfg.Host != "node-lab" {
		t.Errorf("expected Host=node-lab, got %q", cfg.Host)
	}
	if cfg.HostName != "192.0.2.10" {
		t.Errorf("expected HostName=192.0.2.10, got %q", cfg.HostName)
	}
	if cfg.User != "testuser" {
		t.Errorf("expected User=testuser, got %q", cfg.User)
	}
	if cfg.Port != "2200" {
		t.Errorf("expected Port=2200, got %q", cfg.Port)
	}

	// 默认回退测试
	defaultOutput := `
host direct-ip
hostname direct-ip
port 22
`
	defaultCfg := ParseSSHConfigGOutput(defaultOutput, "direct-ip")
	if defaultCfg.HostName != "direct-ip" || defaultCfg.Port != "22" {
		t.Errorf("unexpected default config: %+v", defaultCfg)
	}
}

func TestPublicKeyGenerationStatus(t *testing.T) {
	existingOutput := "STATUS:EXISTING\nssh-ed25519 AAAAC3NzaC1lZDI1NTE5AAAAINdamAGCsQq31Uv+08lkBzoO4XLz2qYjJa8CGmj3B1Ea test@node-a"
	if strings.Contains(existingOutput, "STATUS:GENERATED") {
		t.Errorf("expected isGenerated=false for existing output")
	}
	key, err := ExtractAndValidatePublicKey(existingOutput)
	if err != nil || !strings.HasPrefix(key, "ssh-ed25519") {
		t.Errorf("failed to extract key from existing output: %v, got %q", err, key)
	}

	generatedOutput := "STATUS:GENERATED\nssh-ed25519 AAAAC3NzaC1lZDI1NTE5AAAAINdamAGCsQq31Uv+08lkBzoO4XLz2qYjJa8CGmj3B1Ea test@node-a"
	if !strings.Contains(generatedOutput, "STATUS:GENERATED") {
		t.Errorf("expected isGenerated=true for generated output")
	}
	key2, err := ExtractAndValidatePublicKey(generatedOutput)
	if err != nil || !strings.HasPrefix(key2, "ssh-ed25519") {
		t.Errorf("failed to extract key from generated output: %v, got %q", err, key2)
	}
}
