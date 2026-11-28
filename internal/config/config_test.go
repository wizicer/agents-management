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

	// 1. 测试节点列表初始化
	nodes, err := mgr.LoadNodes()
	if err != nil {
		t.Fatalf("LoadNodes failed: %v", err)
	}
	if len(nodes) != 0 {
		t.Errorf("expected 0 nodes, got %d", len(nodes))
	}

	// 2. 测试添加节点
	if err := mgr.AddNode("node-a"); err != nil {
		t.Fatalf("AddNode failed: %v", err)
	}
	if err := mgr.AddNode("node-b"); err != nil {
		t.Fatalf("AddNode failed: %v", err)
	}
	// 重复添加测试
	if err := mgr.AddNode("node-a"); err != nil {
		t.Fatalf("AddNode duplicate failed: %v", err)
	}

	nodes, _ = mgr.LoadNodes()
	if len(nodes) != 2 {
		t.Errorf("expected 2 unique nodes, got %d", len(nodes))
	}

	// 3. 测试移除节点
	if err := mgr.RemoveNode("node-a"); err != nil {
		t.Fatalf("RemoveNode failed: %v", err)
	}
	nodes, _ = mgr.LoadNodes()
	if len(nodes) != 1 || nodes[0].Name != "node-b" {
		t.Errorf("expected only node-b remaining, got %+v", nodes)
	}

	// 4. 测试权限账本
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

	// 5. 测试按工作区目录隔离的默认对手节点与关联节点列表
	wsA := "project-a/repo"
	wsB := "project-b/repo"

	nodeA, err := mgr.GetWorkspaceDefaultNode(wsA)
	if err != nil || nodeA != "" {
		t.Errorf("expected empty default node for wsA, got %q, err %v", nodeA, err)
	}

	// 为目录 A 设置默认 node-a (自动将其纳入关联列表)
	if err := mgr.SetWorkspaceDefaultNode(wsA, "node-a"); err != nil {
		t.Fatalf("SetWorkspaceDefaultNode wsA failed: %v", err)
	}
	// 为目录 A 额外关联 node-c
	if err := mgr.AddWorkspaceNode(wsA, "node-c"); err != nil {
		t.Fatalf("AddWorkspaceNode wsA failed: %v", err)
	}
	// 为目录 B 设置默认 node-b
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

	// 移除目录 A 的非默认关联节点 node-c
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

	// 移除目录 A 的默认节点 node-a，默认节点应同时被置空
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

	// 目录 B 不受影响
	nodeB, _ = mgr.GetWorkspaceDefaultNode(wsB)
	if nodeB != "node-b" {
		t.Errorf("expected wsB to remain 'node-b', got %q", nodeB)
	}

	// 测试 ClearWorkspaceDefaultNode (保留关联节点，只清除 default)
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

	// 模拟老版本 settings.json 物理存储状态 (仅有 default_node，无 nodes 数组)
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

	// 1. 读取老版本配置，应自动能识别出 18835 既是 default_node 也在关联 nodes 中
	def, err := mgr.GetWorkspaceDefaultNode(ws)
	if err != nil || def != "18835" {
		t.Fatalf("expected default node 18835, got %q, err %v", def, err)
	}
	nodes, err := mgr.GetWorkspaceNodes(ws)
	if err != nil || len(nodes) != 1 || nodes[0] != "18835" {
		t.Fatalf("expected nodes ['18835'], got %+v, err %v", nodes, err)
	}

	// 2. 在未手动迁移的情况下，直接向该工作区执行 AddWorkspaceNode
	if err := mgr.AddWorkspaceNode(ws, "macmini2"); err != nil {
		t.Fatalf("AddWorkspaceNode failed: %v", err)
	}

	// 3. 验证 18835 依然是 default_node，且关联列表中同时包含 18835 和 macmini2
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

	// 1. 测试 ParseSizeToBytes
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

	// 2. 测试 ResolveSizePreset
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

	// 3. 测试 FormatSpeedProfile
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

	// 4. 测试添加与设置节点大小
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

	// 更改节点大小为自定义数值
	if err := mgr.SetNodeMaxSize("node-default", "50M"); err != nil {
		t.Fatalf("SetNodeMaxSize failed: %v", err)
	}
	if s := mgr.GetNodeMaxSize("node-default"); s != "50M" {
		t.Errorf("expected 50M for node-default, got %q", s)
	}

	// 更改已有节点为 slow
	if err := mgr.SetNodeMaxSize("node-default", "slow"); err != nil {
		t.Fatalf("SetNodeMaxSize slow failed: %v", err)
	}
	if s := mgr.GetNodeMaxSize("node-default"); s != "1M" {
		t.Errorf("expected 1M for node-default after setting slow, got %q", s)
	}

	// 设置不存在的节点会自动创建并赋予设定的大小
	if err := mgr.SetNodeMaxSize("node-new", "100M"); err != nil {
		t.Fatalf("SetNodeMaxSize new node failed: %v", err)
	}
	if s := mgr.GetNodeMaxSize("node-new"); s != "100M" {
		t.Errorf("expected 100M for node-new, got %q", s)
	}

	// 未注册节点的查询回退为 300M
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

