package status

import (
	"encoding/json"
	"strings"
	"testing"

	"agents_management/internal/compare"
)

func TestNodeStatusReportJSON(t *testing.T) {
	rep := &NodeStatusReport{
		Node:            "node-a",
		IsDefaultNode:   true,
		RemotePath:      "~/Works/repo",
		RemoteOS:        "POSIX",
		Online:          true,
		WorkspaceExists: true,
		LocalBranch:     "main",
		RemoteBranch:    "main",
		LocalHead:       "1234567",
		RemoteHead:      "1234567",
		UpstreamState:   "in_sync",
		RelationSummary: "Identical revision",
		AuthTrust:       "registered in local ledger",
		Suggestion:      "Everything up to date with node-a.",
		LocalSize: &compare.WorkspaceSizeInfo{
			RepoSize:      1000000,
			GitDirSize:    400000,
			TrackedSize:   500000,
			UntrackedSize: 10000,
			IgnoredSize:   90000,
		},
		RemoteSize: &compare.WorkspaceSizeInfo{
			RepoSize:      1200000,
			GitDirSize:    400000,
			TrackedSize:   500000,
			UntrackedSize: 0,
			IgnoredSize:   300000,
		},
	}

	data, err := json.Marshal(rep)
	if err != nil {
		t.Fatalf("json.Marshal failed: %v", err)
	}

	str := string(data)
	if !strings.Contains(str, `"node": "node-a"`) && !strings.Contains(str, `"node":"node-a"`) {
		t.Errorf("expected node in json: %s", str)
	}
	if !strings.Contains(str, `"upstream_state": "in_sync"`) && !strings.Contains(str, `"upstream_state":"in_sync"`) {
		t.Errorf("expected in_sync in json: %s", str)
	}
	if !strings.Contains(str, `"local_size"`) || !strings.Contains(str, `"remote_size"`) {
		t.Errorf("expected local_size and remote_size in json: %s", str)
	}
	if !strings.Contains(str, `"git_dir_size": 400000`) && !strings.Contains(str, `"git_dir_size":400000`) {
		t.Errorf("expected git_dir_size in json: %s", str)
	}
}

func TestStatusOptions(t *testing.T) {
	opts := StatusOptions{
		TargetNode: "node-b",
		AllNodes:   true,
		JSON:       true,
	}

	if opts.TargetNode != "node-b" || !opts.AllNodes || !opts.JSON {
		t.Errorf("unexpected options: %+v", opts)
	}
}

func TestCollectDifferences(t *testing.T) {
	// 1. 完全一致时: 无任何差异标记
	repIdentical := &NodeStatusReport{
		Online:          true,
		WorkspaceExists: true,
		LocalBranch:     "main",
		RemoteBranch:    "main",
		UpstreamState:   "in_sync",
		LocalDirty:      false,
		RemoteDirty:     false,
	}
	diffs := repIdentical.CollectDifferences()
	if len(diffs) != 0 {
		t.Errorf("expected 0 differences when identical, got %d: %v", len(diffs), diffs)
	}

	// 2. 分支不同、提交落后、本地 Dirty、工作环境不同
	repDiff := &NodeStatusReport{
		Online:          true,
		WorkspaceExists: true,
		LocalBranch:     "feature-test",
		RemoteBranch:    "main",
		UpstreamState:   "ahead",
		AheadCount:      2,
		LocalDirty:      true,
		RemoteOS:        "windows", // 假定与本机或不同环境
	}
	diffs2 := repDiff.CollectDifferences()
	if len(diffs2) < 3 {
		t.Errorf("expected at least 3 differences (Branch, Git, Working Tree), got %d: %v", len(diffs2), diffs2)
	}
}
