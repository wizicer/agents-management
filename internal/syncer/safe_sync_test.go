package syncer

import (
	"strings"
	"testing"
	"time"

	"agents_management/internal/compare"
	"agents_management/internal/config"
	"agents_management/internal/runner"
	"agents_management/internal/workspace"
)

func TestEvaluateSyncDecision_ColdStart(t *testing.T) {
	// 1. Cold start with a clean local workspace.
	resClean := &compare.NodeCompareResult{
		Node:            "node-a",
		WorkspaceExists: false,
		Git: &compare.GitComparison{
			Local: compare.GitStatusInfo{
				Branch:  "main",
				IsClean: true,
			},
		},
	}
	action, branch, err := EvaluateSyncDecision(resClean, "")
	if err != nil {
		t.Fatalf("expected nil error for cold start clean, got %v", err)
	}
	if action != SyncActionColdPush || branch != "main" {
		t.Fatalf("expected SyncActionColdPush and branch main, got %s, %s", action, branch)
	}

	// 2. Cold start with a dirty local workspace.
	resDirty := &compare.NodeCompareResult{
		Node:            "node-a",
		WorkspaceExists: false,
		Git: &compare.GitComparison{
			Local: compare.GitStatusInfo{
				Branch:        "main",
				IsClean:       false,
				ModifiedFiles: []string{"dirty.txt"},
			},
		},
	}
	_, _, err = EvaluateSyncDecision(resDirty, "")
	if err == nil || !strings.Contains(err.Error(), "local uncommitted changes") {
		t.Fatalf("expected error for cold start with dirty local, got %v", err)
	}
}

func TestEvaluateSyncDecision_BranchMismatch(t *testing.T) {
	// Remote and local branches differ.
	res := &compare.NodeCompareResult{
		Node:            "node-a",
		WorkspaceExists: true,
		Git: &compare.GitComparison{
			BranchMatch: false,
			Local: compare.GitStatusInfo{
				Branch:  "main",
				IsClean: true,
			},
			Remote: compare.GitStatusInfo{
				Branch:  "feature",
				IsClean: true,
			},
		},
	}
	_, _, err := EvaluateSyncDecision(res, "")
	if err == nil || !strings.Contains(err.Error(), "branch mismatch") {
		t.Fatalf("expected branch mismatch error, got %v", err)
	}

	// The requested branch differs from the local checkout.
	resMatch := &compare.NodeCompareResult{
		Node:            "node-a",
		WorkspaceExists: true,
		Git: &compare.GitComparison{
			BranchMatch: true,
			Local: compare.GitStatusInfo{
				Branch:  "main",
				IsClean: true,
			},
			Remote: compare.GitStatusInfo{
				Branch:  "main",
				IsClean: true,
			},
		},
	}
	_, _, err = EvaluateSyncDecision(resMatch, "dev")
	if err == nil || !strings.Contains(err.Error(), "does not match current local branch") {
		t.Fatalf("expected requested branch mismatch error, got %v", err)
	}
}

func TestEvaluateSyncDecision_DirtyTree(t *testing.T) {
	// 1. Dirty local workspace.
	resLocalDirty := &compare.NodeCompareResult{
		Node:            "node-a",
		WorkspaceExists: true,
		Git: &compare.GitComparison{
			BranchMatch: true,
			Local: compare.GitStatusInfo{
				Branch:        "main",
				IsClean:       false,
				ModifiedFiles: []string{"app.go"},
			},
			Remote: compare.GitStatusInfo{
				Branch:  "main",
				IsClean: true,
			},
		},
	}
	_, _, err := EvaluateSyncDecision(resLocalDirty, "")
	if err == nil || !strings.Contains(err.Error(), "local uncommitted changes") {
		t.Fatalf("expected local dirty error, got %v", err)
	}

	// 2. Dirty remote workspace.
	resRemoteDirty := &compare.NodeCompareResult{
		Node:            "node-a",
		WorkspaceExists: true,
		Git: &compare.GitComparison{
			BranchMatch: true,
			Local: compare.GitStatusInfo{
				Branch:  "main",
				IsClean: true,
			},
			Remote: compare.GitStatusInfo{
				Branch:        "main",
				IsClean:       false,
				ModifiedFiles: []string{"remote.go"},
			},
		},
	}
	_, _, err = EvaluateSyncDecision(resRemoteDirty, "")
	if err == nil || !strings.Contains(err.Error(), "remote uncommitted changes") {
		t.Fatalf("expected remote dirty error, got %v", err)
	}
}

func TestEvaluateSyncDecision_DivergenceProtection(t *testing.T) {
	// 1. CommitStatus == "diverged"
	resDiverged := &compare.NodeCompareResult{
		Node:            "node-a",
		WorkspaceExists: true,
		Git: &compare.GitComparison{
			BranchMatch:  true,
			CommitStatus: "diverged",
			AheadCount:   2,
			BehindCount:  1,
			Summary:      "Branches have diverged",
			Local: compare.GitStatusInfo{
				Branch:  "main",
				IsClean: true,
			},
			Remote: compare.GitStatusInfo{
				Branch:  "main",
				IsClean: true,
			},
		},
	}
	_, _, err := EvaluateSyncDecision(resDiverged, "")
	if err == nil || !strings.Contains(err.Error(), "diverged") {
		t.Fatalf("expected divergence protection error, got %v", err)
	}

	// 2. AheadCount > 0 && BehindCount > 0
	resBothAhead := &compare.NodeCompareResult{
		Node:            "node-a",
		WorkspaceExists: true,
		Git: &compare.GitComparison{
			BranchMatch:  true,
			CommitStatus: "ahead",
			AheadCount:   1,
			BehindCount:  1,
			Local: compare.GitStatusInfo{
				Branch:  "main",
				IsClean: true,
			},
			Remote: compare.GitStatusInfo{
				Branch:  "main",
				IsClean: true,
			},
		},
	}
	_, _, err = EvaluateSyncDecision(resBothAhead, "")
	if err == nil || !strings.Contains(err.Error(), "diverged") {
		t.Fatalf("expected divergence protection error when both ahead and behind > 0, got %v", err)
	}
}

func TestEvaluateSyncDecision_SafeActions(t *testing.T) {
	// 1. Already synchronized.
	resInSync := &compare.NodeCompareResult{
		Node:            "node-a",
		WorkspaceExists: true,
		Git: &compare.GitComparison{
			BranchMatch:  true,
			CommitStatus: "in_sync",
			AheadCount:   0,
			BehindCount:  0,
			Local: compare.GitStatusInfo{
				Branch:          "main",
				IsClean:         true,
				HeadCommitShort: "a1b2c3d",
				HeadCommitMsg:   "fix: bug",
			},
			Remote: compare.GitStatusInfo{
				Branch:          "main",
				IsClean:         true,
				HeadCommitShort: "a1b2c3d",
				HeadCommitMsg:   "fix: bug",
			},
		},
	}
	action, branch, err := EvaluateSyncDecision(resInSync, "")
	if err != nil {
		t.Fatalf("expected nil error for in_sync, got %v", err)
	}
	if action != SyncActionNone || branch != "main" {
		t.Fatalf("expected SyncActionNone, got %s", action)
	}

	// 2. Local is behind the remote and should pull safely.
	resBehind := &compare.NodeCompareResult{
		Node:            "node-a",
		WorkspaceExists: true,
		Git: &compare.GitComparison{
			BranchMatch:  true,
			CommitStatus: "behind",
			AheadCount:   0,
			BehindCount:  3,
			Local: compare.GitStatusInfo{
				Branch:  "main",
				IsClean: true,
			},
			Remote: compare.GitStatusInfo{
				Branch:  "main",
				IsClean: true,
			},
		},
	}
	action, branch, err = EvaluateSyncDecision(resBehind, "")
	if err != nil {
		t.Fatalf("expected nil error for behind, got %v", err)
	}
	if action != SyncActionPull || branch != "main" {
		t.Fatalf("expected SyncActionPull, got %s", action)
	}

	// 3. Local is ahead of the remote and should push safely.
	resAhead := &compare.NodeCompareResult{
		Node:            "node-a",
		WorkspaceExists: true,
		Git: &compare.GitComparison{
			BranchMatch:  true,
			CommitStatus: "ahead",
			AheadCount:   2,
			BehindCount:  0,
			Local: compare.GitStatusInfo{
				Branch:  "main",
				IsClean: true,
			},
			Remote: compare.GitStatusInfo{
				Branch:  "main",
				IsClean: true,
			},
		},
	}
	action, branch, err = EvaluateSyncDecision(resAhead, "")
	if err != nil {
		t.Fatalf("expected nil error for ahead, got %v", err)
	}
	if action != SyncActionPush || branch != "main" {
		t.Fatalf("expected SyncActionPush, got %s", action)
	}
}

func TestSafeSync_NotGitRepo(t *testing.T) {
	nonRepoDir := t.TempDir()
	r := runner.New(false, true)
	ws := &workspace.Info{
		RepoRoot:  nonRepoDir,
		RelPath:   "test/rel",
		Branch:    "main",
		IsGitRepo: false,
	}
	s := New(r, ws)
	cfg := &config.Manager{}
	comp := compare.New(r, ws, cfg)

	err := s.SafeSync("dummy-node", comp, SafeSyncOptions{})
	if err == nil {
		t.Fatalf("expected error for non-git workspace, got nil")
	}

	watchErr := s.WatchSync("dummy-node", comp, WatchSyncOptions{})
	if watchErr == nil {
		t.Fatalf("expected error for watch on non-git workspace, got nil")
	}
}

func TestSafeSyncDetailed_NotGitRepo(t *testing.T) {
	nonRepoDir := t.TempDir()
	r := runner.New(false, true)
	ws := &workspace.Info{
		RepoRoot:  nonRepoDir,
		RelPath:   "test/rel",
		Branch:    "main",
		IsGitRepo: false,
	}
	s := New(r, ws)
	cfg := &config.Manager{}
	comp := compare.New(r, ws, cfg)

	action, err := s.SafeSyncDetailed("dummy-node", comp, SafeSyncOptions{})
	if err == nil {
		t.Fatalf("expected error for non-git workspace, got nil")
	}
	if action != "" {
		t.Fatalf("expected empty action on error, got %q", action)
	}
}

func TestFormatRelativeTime(t *testing.T) {
	now := time.Now().Unix()

	tests := []struct {
		epoch    int64
		expected string
	}{
		{0, ""},
		{now - 5, "just now"},
		{now - 30, "30 seconds ago"},
		{now - 90, "1 minute ago"},
		{now - 300, "5 minutes ago"},
		{now - 3600, "1 hour ago"},
		{now - 7200, "2 hours ago"},
		{now - 90000, "yesterday"},
		{now - 86400*3, "3 days ago"},
		{now - 86400*10, "1 week ago"},
		{now - 86400*21, "3 weeks ago"},
		{now - 86400*45, "1 month ago"},
		{now - 86400*180, "6 months ago"},
		{now - 86400*400, "1 year ago"},
		{now - 86400*800, "2 years ago"},
	}

	for _, tt := range tests {
		actual := formatRelativeTime(tt.epoch)
		if actual != tt.expected {
			t.Errorf("formatRelativeTime(%d) = %q, expected %q", tt.epoch, actual, tt.expected)
		}
	}
}
