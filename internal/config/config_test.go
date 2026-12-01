package config

import (
	"os"
	"testing"
)

func TestConfigManagerNodesAndLedger(t *testing.T) {
	tempDir, err := os.MkdirTemp("", "am-config-test-*")
	if err != nil {
		t.Fatal(err)
	}
	defer os.RemoveAll(tempDir)

	mgr := &Manager{configDir: tempDir}

	// 1. Test initial node inventory.
	nodes, err := mgr.LoadNodes()
	if err != nil {
		t.Fatalf("LoadNodes failed: %v", err)
	}
	if len(nodes) != 0 {
		t.Errorf("expected 0 nodes, got %d", len(nodes))
	}

	// 2. Test node registration.
	if err := mgr.AddNode("node-a"); err != nil {
		t.Fatalf("AddNode failed: %v", err)
	}
	if err := mgr.AddNode("node-b"); err != nil {
		t.Fatalf("AddNode failed: %v", err)
	}
	// Test duplicate registration.
	if err := mgr.AddNode("node-a"); err != nil {
		t.Fatalf("AddNode duplicate failed: %v", err)
	}

	nodes, _ = mgr.LoadNodes()
	if len(nodes) != 2 {
		t.Errorf("expected 2 unique nodes, got %d", len(nodes))
	}

	// 3. Test node removal.
	if err := mgr.RemoveNode("node-a"); err != nil {
		t.Fatalf("RemoveNode failed: %v", err)
	}
	nodes, _ = mgr.LoadNodes()
	if len(nodes) != 1 || nodes[0].Name != "node-b" {
		t.Errorf("expected only node-b remaining, got %+v", nodes)
	}

	// 4. Test the authorization ledger.
	ledger, err := mgr.LoadLedger()
	if err != nil {
		t.Fatalf("LoadLedger failed: %v", err)
	}
	if len(ledger.Grants) != 0 {
		t.Errorf("expected 0 grants initially, got %d", len(ledger.Grants))
	}

	if err := mgr.RecordGrant("node-a", "node-b", "ssh-ed25519", "SHA256:xyz"); err != nil {
		t.Fatalf("RecordGrant failed: %v", err)
	}
	ledger, _ = mgr.LoadLedger()
	if len(ledger.Grants) != 1 || ledger.Grants[0].From != "node-a" {
		t.Errorf("expected 1 grant recorded, got %+v", ledger.Grants)
	}

	if err := mgr.RemoveGrant("node-a", "node-b"); err != nil {
		t.Fatalf("RemoveGrant failed: %v", err)
	}
	ledger, _ = mgr.LoadLedger()
	if len(ledger.Grants) != 0 {
		t.Errorf("expected 0 grants after remove, got %d", len(ledger.Grants))
	}

	// 5. Test workspace isolation of default nodes and associated node lists.
	wsA := "project-a/repo"
	wsB := "project-b/repo"

	nodeA, err := mgr.GetWorkspaceDefaultNode(wsA)
	if err != nil || nodeA != "" {
		t.Errorf("expected empty default node for wsA, got %q, err %v", nodeA, err)
	}

	// Set node-a as workspace A's default and associate it automatically.
	if err := mgr.SetWorkspaceDefaultNode(wsA, "node-a"); err != nil {
		t.Fatalf("SetWorkspaceDefaultNode wsA failed: %v", err)
	}
	// Also associate node-c with workspace A.
	if err := mgr.AddWorkspaceNode(wsA, "node-c"); err != nil {
		t.Fatalf("AddWorkspaceNode wsA failed: %v", err)
	}
	// Set node-b as workspace B's default.
	if err := mgr.SetWorkspaceDefaultNode(wsB, "node-b"); err != nil {
		t.Fatalf("SetWorkspaceDefaultNode wsB failed: %v", err)
	}

	nodeA, _ = mgr.GetWorkspaceDefaultNode(wsA)
	if nodeA != "node-a" {
		t.Errorf("expected wsA default node 'node-a', got %q", nodeA)
	}

	nodesA, _ := mgr.GetWorkspaceNodes(wsA)
	if len(nodesA) != 2 || nodesA[0] != "node-a" || nodesA[1] != "node-c" {
		t.Errorf("expected wsA nodes ['node-a', 'node-c'], got %+v", nodesA)
	}

	nodeB, _ := mgr.GetWorkspaceDefaultNode(wsB)
	if nodeB != "node-b" {
		t.Errorf("expected wsB default node 'node-b', got %q", nodeB)
	}

	// Remove workspace A's non-default node-c association.
	if err := mgr.RemoveWorkspaceNode(wsA, "node-c"); err != nil {
		t.Fatalf("RemoveWorkspaceNode node-c failed: %v", err)
	}
	nodesA, _ = mgr.GetWorkspaceNodes(wsA)
	if len(nodesA) != 1 || nodesA[0] != "node-a" {
		t.Errorf("expected wsA nodes ['node-a'], got %+v", nodesA)
	}
	nodeA, _ = mgr.GetWorkspaceDefaultNode(wsA)
	if nodeA != "node-a" {
		t.Errorf("expected wsA default node still 'node-a', got %q", nodeA)
	}

	// Removing workspace A's default node-a must also clear its default setting.
	if err := mgr.RemoveWorkspaceNode(wsA, "node-a"); err != nil {
		t.Fatalf("RemoveWorkspaceNode node-a failed: %v", err)
	}
	nodeA, _ = mgr.GetWorkspaceDefaultNode(wsA)
	if nodeA != "" {
		t.Errorf("expected empty nodeA after removing default node, got %q", nodeA)
	}
	nodesA, _ = mgr.GetWorkspaceNodes(wsA)
	if len(nodesA) != 0 {
		t.Errorf("expected 0 nodes in wsA, got %+v", nodesA)
	}

	// Workspace B must remain unaffected.
	nodeB, _ = mgr.GetWorkspaceDefaultNode(wsB)
	if nodeB != "node-b" {
		t.Errorf("expected wsB to remain 'node-b', got %q", nodeB)
	}

	// Clear only the default while retaining associated nodes.
	if err := mgr.AddWorkspaceNode(wsB, "node-d"); err != nil {
		t.Fatalf("AddWorkspaceNode wsB failed: %v", err)
	}
	if err := mgr.ClearWorkspaceDefaultNode(wsB); err != nil {
		t.Fatalf("ClearWorkspaceDefaultNode wsB failed: %v", err)
	}
	nodeB, _ = mgr.GetWorkspaceDefaultNode(wsB)
	if nodeB != "" {
		t.Errorf("expected empty nodeB after ClearWorkspaceDefaultNode, got %q", nodeB)
	}
	nodesB, _ := mgr.GetWorkspaceNodes(wsB)
	if len(nodesB) != 2 {
		t.Errorf("expected wsB nodes to be preserved, got %+v", nodesB)
	}
}

func TestWorkspaceLegacyDefaultNodeMigration(t *testing.T) {
	tempDir, err := os.MkdirTemp("", "am-config-legacy-*")
	if err != nil {
		t.Fatal(err)
	}
	defer os.RemoveAll(tempDir)

	mgr := &Manager{configDir: tempDir}
	ws := "project-legacy/repo"

	// Simulate legacy settings.json with default_node but no nodes array.
	legacyJSON := `{
  "workspaces": {
    "project-legacy/repo": {
      "default_node": "18835"
    }
  }
}`
	if err := os.WriteFile(mgr.settingsFilePath(), []byte(legacyJSON), 0644); err != nil {
		t.Fatal(err)
	}

	// 1. Recognize 18835 as both the default and an associated node in legacy settings.
	def, err := mgr.GetWorkspaceDefaultNode(ws)
	if err != nil || def != "18835" {
		t.Fatalf("expected default node 18835, got %q, err %v", def, err)
	}
	nodes, err := mgr.GetWorkspaceNodes(ws)
	if err != nil || len(nodes) != 1 || nodes[0] != "18835" {
		t.Fatalf("expected nodes ['18835'], got %+v, err %v", nodes, err)
	}

	// 2. Call AddWorkspaceNode without manually migrating the workspace first.
	if err := mgr.AddWorkspaceNode(ws, "macmini2"); err != nil {
		t.Fatalf("AddWorkspaceNode failed: %v", err)
	}

	// 3. Preserve default 18835 and retain both 18835 and macmini2 in the node list.
	def, _ = mgr.GetWorkspaceDefaultNode(ws)
	if def != "18835" {
		t.Errorf("expected default node still '18835', got %q", def)
	}

	nodes, _ = mgr.GetWorkspaceNodes(ws)
	if len(nodes) != 2 || nodes[0] != "18835" || nodes[1] != "macmini2" {
		t.Errorf("expected nodes ['18835', 'macmini2'], got %+v", nodes)
	}
}

func TestNodeMaxSizeAndSpeedPresets(t *testing.T) {
	tempDir, err := os.MkdirTemp("", "am-speed-test-*")
	if err != nil {
		t.Fatal(err)
	}
	defer os.RemoveAll(tempDir)

	mgr := &Manager{configDir: tempDir}

	// 1. Test ParseSizeToBytes.
	bFast, err := ParseSizeToBytes("300M")
	if err != nil || bFast != 300*1024*1024 {
		t.Errorf("expected 300MB, got %d, err %v", bFast, err)
	}
	bSlow, err := ParseSizeToBytes("1M")
	if err != nil || bSlow != 1024*1024 {
		t.Errorf("expected 1MB, got %d, err %v", bSlow, err)
	}
	bZero, err := ParseSizeToBytes("0")
	if err != nil || bZero != 0 {
		t.Errorf("expected 0, got %d, err %v", bZero, err)
	}
	if _, err := ParseSizeToBytes("bad-size"); err == nil {
		t.Errorf("expected error for bad-size")
	}

	// 2. Test ResolveSizePreset.
	if s, err := ResolveSizePreset("fast"); err != nil || s != "300M" {
		t.Errorf("expected 300M, got %q, err %v", s, err)
	}
	if s, err := ResolveSizePreset("slow"); err != nil || s != "1M" {
		t.Errorf("expected 1M, got %q, err %v", s, err)
	}
	if s, err := ResolveSizePreset("50M"); err != nil || s != "50M" {
		t.Errorf("expected 50M, got %q, err %v", s, err)
	}
	if s, err := ResolveSizePreset("0"); err != nil || s != "0" {
		t.Errorf("expected 0, got %q, err %v", s, err)
	}
	if _, err := ResolveSizePreset("unknown_preset"); err == nil {
		t.Errorf("expected error for unknown_preset")
	}

	// 3. Test FormatSpeedProfile.
	if p := FormatSpeedProfile("300M"); p != "⚡ fast (default)" {
		t.Errorf("expected fast profile, got %q", p)
	}
	if p := FormatSpeedProfile(""); p != "⚡ fast (default)" {
		t.Errorf("expected fast profile for empty, got %q", p)
	}
	if p := FormatSpeedProfile("1M"); p != "🐢 slow" {
		t.Errorf("expected slow profile, got %q", p)
	}
	if p := FormatSpeedProfile("50M"); p != "🔧 custom" {
		t.Errorf("expected custom profile, got %q", p)
	}

	// 4. Test node registration and size settings.
	if err := mgr.AddNode("node-default"); err != nil {
		t.Fatalf("AddNode failed: %v", err)
	}
	if s := mgr.GetNodeMaxSize("node-default"); s != "300M" {
		t.Errorf("expected default 300M, got %q", s)
	}

	if err := mgr.AddNodeWithMaxSize("node-slow", "slow"); err != nil {
		t.Fatalf("AddNodeWithMaxSize slow failed: %v", err)
	}
	if s := mgr.GetNodeMaxSize("node-slow"); s != "1M" {
		t.Errorf("expected 1M for node-slow, got %q", s)
	}

	// Change the node limit to a custom size.
	if err := mgr.SetNodeMaxSize("node-default", "50M"); err != nil {
		t.Fatalf("SetNodeMaxSize failed: %v", err)
	}
	if s := mgr.GetNodeMaxSize("node-default"); s != "50M" {
		t.Errorf("expected 50M for node-default, got %q", s)
	}

	// Switch an existing node to slow mode.
	if err := mgr.SetNodeMaxSize("node-default", "slow"); err != nil {
		t.Fatalf("SetNodeMaxSize slow failed: %v", err)
	}
	if s := mgr.GetNodeMaxSize("node-default"); s != "1M" {
		t.Errorf("expected 1M for node-default after setting slow, got %q", s)
	}

	// Setting a limit on an unknown node registers it with that limit.
	if err := mgr.SetNodeMaxSize("node-new", "100M"); err != nil {
		t.Fatalf("SetNodeMaxSize new node failed: %v", err)
	}
	if s := mgr.GetNodeMaxSize("node-new"); s != "100M" {
		t.Errorf("expected 100M for node-new, got %q", s)
	}

	// Unknown nodes use the 300M fallback.
	if s := mgr.GetNodeMaxSize("non-existent"); s != "300M" {
		t.Errorf("expected 300M for non-existent node, got %q", s)
	}
}

func TestWorkspaceFirstCommitHash(t *testing.T) {
	tmpDir := t.TempDir()
	mgr := &Manager{configDir: tmpDir}

	hash := "abc1234567890"
	if err := mgr.SetWorkspaceFirstCommitHash("1-playground/old-repo", hash); err != nil {
		t.Fatalf("SetWorkspaceFirstCommitHash failed: %v", err)
	}
	if err := mgr.SetWorkspaceFirstCommitHash("1-playground/new-repo", hash); err != nil {
		t.Fatalf("SetWorkspaceFirstCommitHash second failed: %v", err)
	}

	matches, err := mgr.FindWorkspacesByFirstCommitHash(hash, "1-playground/new-repo")
	if err != nil {
		t.Fatalf("FindWorkspacesByFirstCommitHash failed: %v", err)
	}
	if len(matches) != 1 || matches[0] != "1-playground/old-repo" {
		t.Fatalf("expected [1-playground/old-repo], got %v", matches)
	}
}

