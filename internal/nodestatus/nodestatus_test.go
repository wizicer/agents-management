package nodestatus

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"

	"agents_management/internal/config"
	"agents_management/internal/evac"
	"agents_management/internal/runner"
)

func TestValidateNodeName(t *testing.T) {
	valid := []string{"node-a", "node_1", "18835", "macmini2", "server.local"}
	for _, name := range valid {
		if err := ValidateNodeName(name); err != nil {
			t.Errorf("expected valid node name %q, got error: %v", name, err)
		}
	}

	invalid := []string{"", "node a", "node;rm", "node/a", "node$1"}
	for _, name := range invalid {
		if err := ValidateNodeName(name); err == nil {
			t.Errorf("expected error for invalid node name %q, got nil", name)
		}
	}
}

func TestParseKeyMeta(t *testing.T) {
	// Standard ed25519 key with comment
	keyStr := "ssh-ed25519 AAAAC3NzaC1lZDI1NTE5AAAAINdamAGCsQq31Uv+08lkBzoO4XLz2qYjJa8CGmj3B1Ea test@node-a"
	keyType, fp, comment := ParseKeyMeta(keyStr)
	if keyType != "ssh-ed25519" {
		t.Errorf("expected keyType ssh-ed25519, got %q", keyType)
	}
	if fp != "SHA256:bbXpuKG6zhzdmnxq256TlqzFBzRl2f6OOg722cYNbU8" && !stringsHasPrefix(fp, "SHA256:") {
		t.Errorf("expected valid SHA256 fingerprint, got %q", fp)
	}
	if comment != "test@node-a" {
		t.Errorf("expected comment 'test@node-a', got %q", comment)
	}

	// Key with preceding options
	keyWithOptions := `no-port-forwarding,no-X11-forwarding ssh-ed25519 AAAAC3NzaC1lZDI1NTE5AAAAINdamAGCsQq31Uv+08lkBzoO4XLz2qYjJa8CGmj3B1Ea custom-comment`
	kType2, fp2, c2 := ParseKeyMeta(keyWithOptions)
	if kType2 != "ssh-ed25519" {
		t.Errorf("expected keyType ssh-ed25519, got %q", kType2)
	}
	if fp2 != fp {
		t.Errorf("expected matching fingerprint %q, got %q", fp, fp2)
	}
	if c2 != "custom-comment" {
		t.Errorf("expected comment 'custom-comment', got %q", c2)
	}

	// Invalid key
	kTypeBad, fpBad, _ := ParseKeyMeta("invalid-key-data")
	if kTypeBad != "unknown" || fpBad != "unknown" {
		t.Errorf("expected unknown for invalid key, got %q, %q", kTypeBad, fpBad)
	}
}

func stringsHasPrefix(s, prefix string) bool {
	return len(s) >= len(prefix) && s[:len(prefix)] == prefix
}

func TestParseAuthorizedKeys(t *testing.T) {
	raw := `
# Normal comment
ssh-ed25519 AAAAC3NzaC1lZDI1NTE5AAAAID1AF8PoQ4lakrcKp00bfrycmCzPLsSWjMDNVfEq9GYM test@workstation.local

# am-managed: from=18835 granted_at=2026-11-10T00:01:38Z
ssh-ed25519 AAAAC3NzaC1lZDI1NTE5AAAAINdamAGCsQq31Uv+08lkBzoO4XLz2qYjJa8CGmj3B1Ea test@node-a

# Duplicate key
ssh-ed25519 AAAAC3NzaC1lZDI1NTE5AAAAID1AF8PoQ4lakrcKp00bfrycmCzPLsSWjMDNVfEq9GYM duplicate@comment
`
	entries := ParseAuthorizedKeys(raw)
	if len(entries) != 2 {
		t.Fatalf("expected 2 unique keys, got %d", len(entries))
	}

	if entries[0].Managed {
		t.Errorf("expected first key to be unmanaged")
	}
	if entries[0].Comment != "test@workstation.local" {
		t.Errorf("expected comment 'test@workstation.local', got %q", entries[0].Comment)
	}

	if !entries[1].Managed {
		t.Errorf("expected second key to be managed")
	}
	if entries[1].FromNode != "18835" {
		t.Errorf("expected fromNode '18835', got %q", entries[1].FromNode)
	}
	if entries[1].GrantedAt != "2026-11-10T00:01:38Z" {
		t.Errorf("expected grantedAt '2026-11-10T00:01:38Z', got %q", entries[1].GrantedAt)
	}
}

func TestLocalBuildReport(t *testing.T) {
	tmpDir := t.TempDir()
	t.Setenv("HOME", tmpDir)

	cfg, err := config.New()
	if err != nil {
		t.Fatalf("failed to create config manager: %v", err)
	}

	// 1. Setup nodes.json
	_ = cfg.AddNode("node-a")
	_ = cfg.AddNode("node-b")

	// 2. Setup settings.json
	_ = cfg.SetWorkspaceDefaultNode("project-1", "node-a")
	_ = cfg.AddWorkspaceNode("project-1", "node-b")
	_ = cfg.SetWorkspaceDefaultNode("project-2", "node-b")

	// 3. Setup auth_ledger.json
	_ = cfg.RecordGrant("node-a", "node-b", "ssh-ed25519", "SHA256:fp-a-b")
	_ = cfg.RecordGrant("node-c", "node-a", "ssh-ed25519", "SHA256:fp-c-a")

	r := runner.New(false, false)
	inspector := New(r, cfg)

	// Inspect node-a
	report, err := inspector.BuildReport(Options{
		Node:   "node-a",
		Remote: false,
	})
	if err != nil {
		t.Fatalf("BuildReport failed: %v", err)
	}

	if !report.IsRegistered {
		t.Errorf("expected node-a to be registered")
	}
	if len(report.AssociatedRepos) != 1 {
		t.Fatalf("expected 1 associated repo, got %d", len(report.AssociatedRepos))
	}
	if report.AssociatedRepos[0].RelPath != "project-1" || !report.AssociatedRepos[0].IsDefault {
		t.Errorf("expected project-1 as default, got %+v", report.AssociatedRepos[0])
	}

	if len(report.Permissions.OutboundGrants) != 1 {
		t.Fatalf("expected 1 outbound grant, got %d", len(report.Permissions.OutboundGrants))
	}
	if report.Permissions.OutboundGrants[0].To != "node-b" {
		t.Errorf("expected outbound to node-b, got %q", report.Permissions.OutboundGrants[0].To)
	}

	if len(report.Permissions.InboundGrants) != 1 {
		t.Fatalf("expected 1 inbound grant, got %d", len(report.Permissions.InboundGrants))
	}
	if report.Permissions.InboundGrants[0].From != "node-c" {
		t.Errorf("expected inbound from node-c, got %q", report.Permissions.InboundGrants[0].From)
	}

	// Inspect unregistered node-x
	reportX, err := inspector.BuildReport(Options{
		Node:   "node-x",
		Remote: false,
	})
	if err != nil {
		t.Fatalf("BuildReport failed for node-x: %v", err)
	}
	if reportX.IsRegistered {
		t.Errorf("expected node-x to be unregistered")
	}
	if len(reportX.AssociatedRepos) != 0 {
		t.Errorf("expected 0 repos for node-x")
	}

	// Verify JSON output
	data, err := json.Marshal(report)
	if err != nil {
		t.Fatalf("json marshal failed: %v", err)
	}
	if len(data) == 0 {
		t.Errorf("empty json output")
	}

	// PrintReport should not panic
	PrintReport(report)
}

func TestLocalBuildReportMultipleRepos(t *testing.T) {
	tmpDir := t.TempDir()
	cfgDir := filepath.Join(tmpDir, ".config", "agents-management")
	_ = os.MkdirAll(cfgDir, 0755)

	t.Setenv("HOME", tmpDir)

	cfg, _ := config.New()
	_ = cfg.AddNode("target-node")

	_ = cfg.AddWorkspaceNode("repo-z", "target-node")
	_ = cfg.AddWorkspaceNode("repo-a", "target-node")
	_ = cfg.SetWorkspaceDefaultNode("repo-m", "target-node")

	inspector := New(runner.New(false, false), cfg)
	report, err := inspector.BuildReport(Options{Node: "target-node"})
	if err != nil {
		t.Fatalf("BuildReport error: %v", err)
	}

	if len(report.AssociatedRepos) != 3 {
		t.Fatalf("expected 3 repos, got %d", len(report.AssociatedRepos))
	}

	// Repos should be sorted alphabetically: repo-a, repo-m, repo-z
	if report.AssociatedRepos[0].RelPath != "repo-a" || report.AssociatedRepos[0].IsDefault {
		t.Errorf("expected repo-a non-default, got %+v", report.AssociatedRepos[0])
	}
	if report.AssociatedRepos[1].RelPath != "repo-m" || !report.AssociatedRepos[1].IsDefault {
		t.Errorf("expected repo-m default, got %+v", report.AssociatedRepos[1])
	}
	if report.AssociatedRepos[2].RelPath != "repo-z" || report.AssociatedRepos[2].IsDefault {
		t.Errorf("expected repo-z non-default, got %+v", report.AssociatedRepos[2])
	}
}

func TestNodeStatusReport_TrashJSON(t *testing.T) {
	report := NodeStatusReport{
		Node:         "node-x",
		IsRegistered: true,
		MaxSize:      "300MB",
		Trash: []evac.TrashEntry{
			{
				RelPath:      "project-1",
				TrashRel:     "project-1_20261119",
				OriginalPath: "~/Works/project-1",
				TrashPath:    "~/Works/.trash/project-1_20261119",
				EvacuatedAt:  "2026-11-19T08:00:00Z",
				Timestamp:    1763539200,
				Branch:       "main",
				HeadCommit:   "abc1234",
				Forced:       false,
			},
		},
	}

	data, err := json.Marshal(report)
	if err != nil {
		t.Fatalf("json.Marshal failed: %v", err)
	}

	var parsed NodeStatusReport
	if err := json.Unmarshal(data, &parsed); err != nil {
		t.Fatalf("json.Unmarshal failed: %v", err)
	}

	if len(parsed.Trash) != 1 {
		t.Fatalf("expected 1 trash entry, got %d", len(parsed.Trash))
	}
	if parsed.Trash[0].RelPath != "project-1" || parsed.Trash[0].TrashRel != "project-1_20261119" {
		t.Errorf("unexpected trash entry: %+v", parsed.Trash[0])
	}
}

func TestParseSSHConfigOutput(t *testing.T) {
	raw := `user testuser
hostname 198.51.100.20
port 2201
identityfile ~/.ssh/id_ed25519
identityfile ~/.ssh/id_rsa
identityfile ~/.ssh/id_ed25519
proxyjump bastion
proxycommand none
controlmaster auto
forwardagent yes
`
	info := ParseSSHConfigOutput(raw)
	if info.HostName != "198.51.100.20" || info.User != "testuser" || info.Port != "2201" {
		t.Fatalf("unexpected basic ssh fields: %+v", info)
	}
	if len(info.IdentityFiles) != 2 {
		t.Fatalf("expected 2 deduplicated identity files, got %v", info.IdentityFiles)
	}
	if info.ProxyJump != "bastion" || info.ProxyCommand != "" {
		t.Fatalf("unexpected proxy fields: %+v", info)
	}
	if info.ControlMaster != "auto" || info.ForwardAgent != "yes" {
		t.Fatalf("unexpected control/agent fields: %+v", info)
	}
}
