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
}
