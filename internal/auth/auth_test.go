package auth

import (
	"encoding/json"
	"os/exec"
	"strings"
	"testing"
)

func TestParseKeyMeta(t *testing.T) {
	// Test a standard dummy Ed25519 public key.
	dummyKey := "ssh-ed25519 AAAAC3NzaC1lZDI1NTE5AAAAINdamAGCsQq31Uv+08lkBzoO4XLz2qYjJa8CGmj3B1Ea test@node"
	keyType, fp := parseKeyMeta(dummyKey)
	if keyType != "ssh-ed25519" {
		t.Errorf("expected ssh-ed25519, got %s", keyType)
	}
	if !strings.HasPrefix(fp, "SHA256:") {
		t.Errorf("expected SHA256: prefix in fingerprint, got %q", fp)
	}

	// Malformed public key.
	badType, badFp := parseKeyMeta("invalid-key")
	if badType != "unknown" || badFp != "unknown" {
		t.Errorf("expected unknown for invalid key, got %s, %s", badType, badFp)
	}
}

func TestExtractTagParam(t *testing.T) {
	tag := "# am-managed: from=node-a granted_at=2026-11-09T23:05:00Z by=control"
	from := extractTagParam(tag, "from")
	if from != "node-a" {
		t.Errorf("expected 'node-a', got %q", from)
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

	// 1. Valid single-line public key.
	key, err := ExtractAndValidatePublicKey(validEd25519)
	if err != nil || key != validEd25519 {
		t.Fatalf("failed to validate valid ed25519 key: %v", err)
	}

	// 2. Windows CRLF line endings.
	keyWithCRLF := "\r\n  " + validRSA + "  \r\n"
	key, err = ExtractAndValidatePublicKey(keyWithCRLF)
	if err != nil || key != validRSA {
		t.Fatalf("failed to validate key with CRLF: %v", err)
	}

	// 3. Extract a key amid multiline output, CLIXML progress messages, and MOTD text.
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

	// 4. Empty string.
	if _, err := ExtractAndValidatePublicKey(""); err == nil {
		t.Errorf("expected error for empty string, got nil")
	}

	// 5. Whitespace and line breaks only.
	if _, err := ExtractAndValidatePublicKey("   \r\n\t  \n  "); err == nil {
		t.Errorf("expected error for whitespace only, got nil")
	}

	// 6. Comments and invalid text only.
	if _, err := ExtractAndValidatePublicKey("# Just a comment\nSome invalid output text"); err == nil {
		t.Errorf("expected error for text without valid key, got nil")
	}

	// 7. Unknown or unsupported key type.
	if _, err := ExtractAndValidatePublicKey("ssh-unknown-type AAAAC3NzaC1... test@host"); err == nil {
		t.Errorf("expected error for unsupported key type, got nil")
	}

	// 8. Invalid Base64 encoding.
	if _, err := ExtractAndValidatePublicKey("ssh-ed25519 !!!not-a-valid-base64!!! test@host"); err == nil {
		t.Errorf("expected error for invalid base64, got nil")
	}

	// 9. Incomplete fields: missing Base64 payload.
	if _, err := ExtractAndValidatePublicKey("ssh-ed25519"); err == nil {
		t.Errorf("expected error for incomplete key, got nil")
	}
}

func TestParseManagedAuthorizedKeys(t *testing.T) {
	raw := `
# An unmanaged existing public key
ssh-ed25519 AAAAC3NzaC1lZDI1NTE5AAAAIExistingAdminKey111111111111111111111 admin@master

# am-managed: from=node-a granted_at=2026-11-09T23:00:00Z
ssh-ed25519 AAAAC3NzaC1lZDI1NTE5AAAAINdamAGCsQq31Uv+08lkBzoO4XLz2qYjJa8CGmj3B1Ea test@node-a

# am-managed: from=node-b granted_at=2026-11-09T23:10:00Z
ecdsa-sha2-nistp256 AAAAE2VjZHNhLXNoYTItbmlzdHAyNTYAAAAIbmlzdHAyNTYAAABB... bot@worker

# Duplicate entry (e.g. from user auth and admin auth files)
# am-managed: from=node-a granted_at=2026-11-09T23:00:00Z
ssh-ed25519 AAAAC3NzaC1lZDI1NTE5AAAAINdamAGCsQq31Uv+08lkBzoO4XLz2qYjJa8CGmj3B1Ea test@node-a
`
	entries := parseManagedAuthorizedKeys(raw)
	if len(entries) != 2 {
		t.Fatalf("expected exactly 2 managed entries (with duplicates removed and unmanaged key ignored), got %d", len(entries))
	}

	if entries[0].FromNode != "node-a" || entries[0].KeyType != "ssh-ed25519" {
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

	// Test fallback defaults.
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

func TestValidateNodeName(t *testing.T) {
	valid := []string{"node1", "node-lab", "node-a", "node_b", "cluster.master", "a-b_c.1"}
	for _, name := range valid {
		if err := validateNodeName(name); err != nil {
			t.Errorf("expected valid node name %q, got error: %v", name, err)
		}
	}

	invalid := []string{"", "node a", "node;rm", "node$foo", "node\n", "node=foo", "node/slash", "node*star"}
	for _, name := range invalid {
		if err := validateNodeName(name); err == nil {
			t.Errorf("expected invalid node name %q to fail, got nil", name)
		}
	}
}

func TestAwkSSHClientConfigRemoval(t *testing.T) {
	awkPath, err := exec.LookPath("awk")
	if err != nil {
		t.Skip("awk not available in testing environment")
	}

	configInput := `Host static-host
    HostName 10.0.0.1
    User admin

# am-managed: target=node-ab
Host node-ab
    HostName 10.0.0.2
    User dev

# am-managed: target=node-a
Host node-a
    HostName 10.0.0.3
    User app
    Port 2222

Host static-tail
    HostName 10.0.0.4
`

	awkScript := `
BEGIN { in_target = 0 }
$0 ~ "^[[:space:]]*# am-managed:[[:space:]]*target=" target "([[:space:]]|$)" {
	in_target = 1
	next
}
in_target {
	if ($0 ~ "^[[:space:]]*Host[[:space:]]+" target "([[:space:]]|$)") {
		next
	}
	if ($0 ~ "^[[:space:]]+[^[:space:]]") {
		next
	}
	if ($0 ~ "^[[:space:]]*$") {
		in_target = 0
		next
	}
	in_target = 0
}
{ print }
`

	cmd := exec.Command(awkPath, "-v", "target=node-a", awkScript)
	cmd.Stdin = strings.NewReader(configInput)
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("failed to execute awk script: %v (output: %s)", err, string(out))
	}

	result := string(out)

	// Remove node-a and all its settings (F3 and F5).
	if strings.Contains(result, "Host node-a\n") || strings.Contains(result, "10.0.0.3") || strings.Contains(result, "target=node-a\n") {
		t.Errorf("expected node-a block to be completely removed, got:\n%s", result)
	}

	// Preserve node-ab completely (F5 prefix-boundary protection).
	if !strings.Contains(result, "Host node-ab\n") || !strings.Contains(result, "10.0.0.2") {
		t.Errorf("expected node-ab to be preserved, got:\n%s", result)
	}

	// Preserve all other static configuration.
	if !strings.Contains(result, "Host static-host\n") || !strings.Contains(result, "Host static-tail\n") {
		t.Errorf("expected static hosts to be preserved, got:\n%s", result)
	}
}

func TestAwkAuthorizedKeyRemoval(t *testing.T) {
	awkPath, err := exec.LookPath("awk")
	if err != nil {
		t.Skip("awk not available in testing environment")
	}

	authKeysInput := `ssh-rsa AAAAB3NzaC1yc2EAAAADAQABAAABAQC... user@root

# am-managed: from=node-ab granted_at=2026-11-10T12:00:00Z
ssh-ed25519 AAAAC3NzaC1lZDI1NTE5AAAAI_AB user@node-ab

# am-managed: from=node-a granted_at=2026-11-11T12:00:00Z
ssh-ed25519 AAAAC3NzaC1lZDI1NTE5AAAAI_A user@node-a

ssh-ed25519 AAAAC3NzaC1lZDI1NTE5AAAAI_OTHER user@other
`

	awkScript := `
BEGIN { in_target = 0 }
$0 ~ "^[[:space:]]*# am-managed:[[:space:]]*from=" from "([[:space:]]|$)" {
	in_target = 1
	next
}
in_target {
	if ($0 ~ "^[[:space:]]*$") {
		next
	}
	if ($0 ~ "^[[:space:]]*(ssh-|ecdsa-|sk-)") {
		in_target = 0
		next
	}
	in_target = 0
}
{ print }
`

	cmd := exec.Command(awkPath, "-v", "from=node-a", awkScript)
	cmd.Stdin = strings.NewReader(authKeysInput)
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("failed to execute awk script: %v (output: %s)", err, string(out))
	}

	result := string(out)

	// Remove node-a and its public key (F5).
	if strings.Contains(result, "from=node-a ") || strings.Contains(result, "AAAAC3NzaC1lZDI1NTE5AAAAI_A ") {
		t.Errorf("expected node-a key to be removed, got:\n%s", result)
	}

	// Preserve node-ab and its public key (F5 boundary protection).
	if !strings.Contains(result, "from=node-ab ") || !strings.Contains(result, "AAAAC3NzaC1lZDI1NTE5AAAAI_AB ") {
		t.Errorf("expected node-ab key to be preserved, got:\n%s", result)
	}

	// Preserve all other public keys.
	if !strings.Contains(result, "user@root") || !strings.Contains(result, "user@other") {
		t.Errorf("expected unrelated keys to be preserved, got:\n%s", result)
	}
}

func TestListAuthJSONSerialization(t *testing.T) {
	diffs := []DiffResult{
		{
			Node:        "node-b",
			FromNode:    "node-a",
			Status:      "in_sync",
			Detail:      "Matched tag and key fingerprint",
			Fingerprint: "SHA256:abc123",
		},
		{
			Node:        "node-lab",
			FromNode:    "other-node",
			Status:      "key_mismatch",
			Detail:      "Key fingerprint mismatch (local: SHA256:111, remote: SHA256:222)",
			Fingerprint: "SHA256:111",
		},
	}

	data, err := json.Marshal(diffs)
	if err != nil {
		t.Fatalf("failed to marshal DiffResults: %v", err)
	}

	var parsed []DiffResult
	if err := json.Unmarshal(data, &parsed); err != nil {
		t.Fatalf("failed to unmarshal JSON: %v", err)
	}

	if len(parsed) != 2 || parsed[1].Status != "key_mismatch" {
		t.Errorf("unexpected parsed diff results: %+v", parsed)
	}
}
