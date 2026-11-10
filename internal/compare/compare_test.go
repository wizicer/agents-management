package compare

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestParseRemoteData(t *testing.T) {
	raw := `main
4224e3d9b3c03d29d3fed2711ab020e48b11cfb9|||4224e3d|||docs: remove design documents
---AM_MODIFIED---
 M internal/auth/auth.go
 D TODO.md
---AM_UNTRACKED---
1024 data/sample.json
204800 scratch/test.py
`

	gitInfo, untrackedFiles := parseRemoteData(raw)

	if gitInfo.Branch != "main" {
		t.Errorf("expected branch 'main', got %q", gitInfo.Branch)
	}
	if gitInfo.HeadCommitShort != "4224e3d" {
		t.Errorf("expected commit short '4224e3d', got %q", gitInfo.HeadCommitShort)
	}
	if gitInfo.HeadCommitMsg != "docs: remove design documents" {
		t.Errorf("expected commit msg 'docs: remove design documents', got %q", gitInfo.HeadCommitMsg)
	}
	if gitInfo.IsClean {
		t.Errorf("expected IsClean=false when modified files exist")
	}
	if len(gitInfo.ModifiedFiles) != 2 {
		t.Fatalf("expected 2 modified files, got %d", len(gitInfo.ModifiedFiles))
	}

	if len(untrackedFiles) != 2 {
		t.Fatalf("expected 2 untracked files, got %d", len(untrackedFiles))
	}
	if untrackedFiles["data/sample.json"] != 1024 {
		t.Errorf("expected 1024 bytes, got %d", untrackedFiles["data/sample.json"])
	}
	if untrackedFiles["scratch/test.py"] != 204800 {
		t.Errorf("expected 204800 bytes, got %d", untrackedFiles["scratch/test.py"])
	}
}

func TestCompareUntracked(t *testing.T) {
	local := map[string]int64{
		"local_only.txt":    100,
		"common_match.txt":  500,
		"common_differ.txt": 1000,
	}

	remote := map[string]int64{
		"remote_only.txt":   200,
		"common_match.txt":  500,
		"common_differ.txt": 1200,
	}

	cmp := compareUntracked(local, remote)

	if cmp.LocalOnlyCount != 1 {
		t.Errorf("expected 1 local only, got %d", cmp.LocalOnlyCount)
	}
	if cmp.RemoteOnlyCount != 1 {
		t.Errorf("expected 1 remote only, got %d", cmp.RemoteOnlyCount)
	}
	if cmp.BothCount != 2 {
		t.Errorf("expected 2 in both, got %d", cmp.BothCount)
	}
	if cmp.MismatchCount != 1 {
		t.Errorf("expected 1 mismatch, got %d", cmp.MismatchCount)
	}

	foundMap := make(map[string]UntrackedFileDiff)
	for _, f := range cmp.Files {
		foundMap[f.RelPath] = f
	}

	if foundMap["local_only.txt"].Status != "local_only" {
		t.Errorf("expected local_only for local_only.txt, got %s", foundMap["local_only.txt"].Status)
	}
	if foundMap["remote_only.txt"].Status != "remote_only" {
		t.Errorf("expected remote_only for remote_only.txt, got %s", foundMap["remote_only.txt"].Status)
	}
	if foundMap["common_match.txt"].Status != "both_match" {
		t.Errorf("expected both_match for common_match.txt, got %s", foundMap["common_match.txt"].Status)
	}
	if foundMap["common_differ.txt"].Status != "both_size_mismatch" {
		t.Errorf("expected both_size_mismatch for common_differ.txt, got %s", foundMap["common_differ.txt"].Status)
	}
}

func TestCompareGitIdentical(t *testing.T) {
	c := &Comparator{}
	local := &GitStatusInfo{
		Branch:          "main",
		HeadCommitHash:  "abc1234567890",
		HeadCommitShort: "abc1234",
		HeadCommitMsg:   "feat: test commit",
		IsClean:         true,
	}
	remote := &GitStatusInfo{
		Branch:          "main",
		HeadCommitHash:  "abc1234567890",
		HeadCommitShort: "abc1234",
		HeadCommitMsg:   "feat: test commit",
		IsClean:         true,
	}

	res := c.compareGit(local, remote)
	if res.CommitStatus != "in_sync" {
		t.Errorf("expected in_sync, got %s", res.CommitStatus)
	}
	if !res.BranchMatch {
		t.Errorf("expected BranchMatch=true")
	}
}

func TestJSONOutputSerialization(t *testing.T) {
	results := []*NodeCompareResult{
		{
			Node:            "18835",
			RemotePath:      "~/Works/repo",
			RemoteOS:        "linux",
			WorkspaceExists: true,
			Git: &GitComparison{
				Local: GitStatusInfo{
					Branch: "main",
				},
				Remote: GitStatusInfo{
					Branch: "main",
				},
				BranchMatch:  true,
				CommitStatus: "in_sync",
				Summary:      "Both repositories at identical revision",
			},
			Untracked: &UntrackedComparison{
				LocalOnlyCount: 0,
			},
		},
	}

	data, err := json.Marshal(results)
	if err != nil {
		t.Fatalf("failed to marshal JSON: %v", err)
	}

	if !strings.Contains(string(data), `"18835"`) || !strings.Contains(string(data), `"in_sync"`) {
		t.Errorf("JSON output missing expected content: %s", string(data))
	}
}
