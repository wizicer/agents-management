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

	// 5. 测试全局设置 (Settings & DefaultNode)
	defNode, err := mgr.GetDefaultNode()
	if err != nil {
		t.Fatalf("GetDefaultNode failed: %v", err)
	}
	if defNode != "" {
		t.Errorf("expected empty default node initially, got %q", defNode)
	}

	if err := mgr.SetDefaultNode("node-b"); err != nil {
		t.Fatalf("SetDefaultNode failed: %v", err)
	}
	defNode, _ = mgr.GetDefaultNode()
	if defNode != "node-b" {
		t.Errorf("expected 'node-b', got %q", defNode)
	}

	settings, err := mgr.LoadSettings()
	if err != nil || settings.DefaultNode != "node-b" || settings.UpdatedAt == "" {
		t.Errorf("unexpected settings: %+v, err: %v", settings, err)
	}

	if err := mgr.ClearDefaultNode(); err != nil {
		t.Fatalf("ClearDefaultNode failed: %v", err)
	}
	defNode, _ = mgr.GetDefaultNode()
	if defNode != "" {
		t.Errorf("expected empty default node after clear, got %q", defNode)
	}

	// 6. 测试按工作区目录隔离的默认对手节点 (Workspace / Per-Directory)
	wsA := "project-a/repo"
	wsB := "project-b/repo"

	nodeA, err := mgr.GetWorkspaceDefaultNode(wsA)
	if err != nil || nodeA != "" {
		t.Errorf("expected empty default node for wsA, got %q, err %v", nodeA, err)
	}

	// 为目录 A 设置 node-a，为目录 B 设置 node-b
	if err := mgr.SetWorkspaceDefaultNode(wsA, "node-a"); err != nil {
		t.Fatalf("SetWorkspaceDefaultNode wsA failed: %v", err)
	}
	if err := mgr.SetWorkspaceDefaultNode(wsB, "node-b"); err != nil {
		t.Fatalf("SetWorkspaceDefaultNode wsB failed: %v", err)
	}

	nodeA, _ = mgr.GetWorkspaceDefaultNode(wsA)
	if nodeA != "node-a" {
		t.Errorf("expected wsA default node 'node-a', got %q", nodeA)
	}

	nodeB, _ := mgr.GetWorkspaceDefaultNode(wsB)
	if nodeB != "node-b" {
		t.Errorf("expected wsB default node 'node-b', got %q", nodeB)
	}

	// 清除目录 A 的配置，不应影响目录 B
	if err := mgr.ClearWorkspaceDefaultNode(wsA); err != nil {
		t.Fatalf("ClearWorkspaceDefaultNode wsA failed: %v", err)
	}
	nodeA, _ = mgr.GetWorkspaceDefaultNode(wsA)
	if nodeA != "" {
		t.Errorf("expected empty nodeA after clear, got %q", nodeA)
	}
	nodeB, _ = mgr.GetWorkspaceDefaultNode(wsB)
	if nodeB != "node-b" {
		t.Errorf("expected wsB to remain 'node-b', got %q", nodeB)
	}
}
