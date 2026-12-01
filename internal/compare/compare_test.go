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
512 "data/space name.json"
10240 "中文 测试 报告.pdf"
---AM_SIZE---
git_dir_bytes:409600
tracked_bytes:102400
ignored_bytes:51200
`

	gitInfo, untrackedFiles, sizeInfo := parseRemoteData(raw)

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

	if len(untrackedFiles) != 4 {
		t.Fatalf("expected 4 untracked files, got %d", len(untrackedFiles))
	}
	if untrackedFiles["data/sample.json"] != 1024 {
		t.Errorf("expected 1024 bytes, got %d", untrackedFiles["data/sample.json"])
	}
	if untrackedFiles["scratch/test.py"] != 204800 {
		t.Errorf("expected 204800 bytes, got %d", untrackedFiles["scratch/test.py"])
	}
	if untrackedFiles["data/space name.json"] != 512 {
		t.Errorf("expected 512 bytes for data/space name.json, got %d", untrackedFiles["data/space name.json"])
	}
	if untrackedFiles["中文 测试 报告.pdf"] != 10240 {
		t.Errorf("expected 10240 bytes for 中文 测试 报告.pdf, got %d", untrackedFiles["中文 测试 报告.pdf"])
	}

	if sizeInfo == nil {
		t.Fatalf("expected sizeInfo not nil")
	}
	if sizeInfo.GitDirSize != 409600 {
		t.Errorf("expected git dir 409600, got %d", sizeInfo.GitDirSize)
	}
	if sizeInfo.TrackedSize != 102400 {
		t.Errorf("expected tracked 102400, got %d", sizeInfo.TrackedSize)
	}
	if sizeInfo.IgnoredSize != 51200 {
		t.Errorf("expected ignored 51200, got %d", sizeInfo.IgnoredSize)
	}
	// UntrackedSize should be sum of untracked files (1024 + 204800 + 512 + 10240 = 216576)
	if sizeInfo.UntrackedSize != 216576 {
		t.Errorf("expected untracked 216576, got %d", sizeInfo.UntrackedSize)
	}
	// RepoSize should be sum of all 4 (409600 + 102400 + 51200 + 216576 = 779776)
	if sizeInfo.RepoSize != 779776 {
		t.Errorf("expected repo 779776, got %d", sizeInfo.RepoSize)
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
	if res.NewerSide != "same" {
		t.Errorf("expected NewerSide=same, got %s", res.NewerSide)
	}
}

func TestCompareGitAheadBehind(t *testing.T) {
	c := &Comparator{}
	h1 := "1111111111111111111111111111111111111111"
	h2 := "2222222222222222222222222222222222222222"
	h3 := "3333333333333333333333333333333333333333"

	// Local ahead: Local has [h3, h2, h1], Remote has [h1]
	localAhead := &GitStatusInfo{
		Branch:          "main",
		HeadCommitHash:  h3,
		HeadCommitShort: "3333333",
		HeadCommitMsg:   "c3",
		HeadCommitTime:  3000,
		RecentHashes:    []string{h3, h2, h1},
	}
	remoteBehind := &GitStatusInfo{
		Branch:          "main",
		HeadCommitHash:  h1,
		HeadCommitShort: "1111111",
		HeadCommitMsg:   "c1",
		HeadCommitTime:  1000,
		RecentHashes:    []string{h1},
	}

	res := c.compareGit(localAhead, remoteBehind)
	if res.CommitStatus != "ahead" || res.AheadCount != 2 || res.NewerSide != "local" {
		t.Errorf("expected ahead by 2 with newer_side=local, got status=%s, ahead=%d, newer=%s",
			res.CommitStatus, res.AheadCount, res.NewerSide)
	}

	// Local behind: reverse
	resBehind := c.compareGit(remoteBehind, localAhead)
	if resBehind.CommitStatus != "behind" || resBehind.BehindCount != 2 || resBehind.NewerSide != "remote" {
		t.Errorf("expected behind by 2 with newer_side=remote, got status=%s, behind=%d, newer=%s",
			resBehind.CommitStatus, resBehind.BehindCount, resBehind.NewerSide)
	}
}

func TestCompareGitDiverged(t *testing.T) {
	c := &Comparator{}
	root := "0000000000000000000000000000000000000000"
	l1 := "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
	l2 := "bbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbbb"
	r1 := "cccccccccccccccccccccccccccccccccccccccc"

	local := &GitStatusInfo{
		Branch:          "main",
		HeadCommitHash:  l2,
		HeadCommitShort: "bbbbbbb",
		HeadCommitMsg:   "local commit 2",
		HeadCommitTime:  2000,
		RecentHashes:    []string{l2, l1, root},
	}
	remote := &GitStatusInfo{
		Branch:          "main",
		HeadCommitHash:  r1,
		HeadCommitShort: "ccccccc",
		HeadCommitMsg:   "remote commit 1",
		HeadCommitTime:  1500,
		RecentHashes:    []string{r1, root},
	}

	res := c.compareGit(local, remote)
	if res.CommitStatus != "diverged" {
		t.Errorf("expected diverged, got %s", res.CommitStatus)
	}
	if res.AheadCount != 2 || res.BehindCount != 1 {
		t.Errorf("expected ahead=2, behind=1, got ahead=%d, behind=%d", res.AheadCount, res.BehindCount)
	}
	if res.CommonAncestor != root {
		t.Errorf("expected common ancestor %s, got %s", root, res.CommonAncestor)
	}
	if res.NewerSide != "local" {
		t.Errorf("expected NewerSide=local, got %s", res.NewerSide)
	}
}

func TestJSONOutputSerialization(t *testing.T) {
	results := []*NodeCompareResult{
		{
			Node:            "node-a",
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

	if !strings.Contains(string(data), `"node-a"`) || !strings.Contains(string(data), `"in_sync"`) {
		t.Errorf("JSON output missing expected content: %s", string(data))
	}
}

func TestCompareCollectDifferences(t *testing.T) {
	// 1. Matching states produce no difference markers.
	resSync := &NodeCompareResult{
		WorkspaceExists: true,
		Git: &GitComparison{
			Local:        GitStatusInfo{Branch: "main", IsClean: true},
			Remote:       GitStatusInfo{Branch: "main", IsClean: true},
			BranchMatch:  true,
			CommitStatus: "in_sync",
		},
		Untracked: &UntrackedComparison{},
	}
	diffs := resSync.CollectDifferences()
	if len(diffs) != 0 {
		t.Errorf("expected 0 differences for synchronized result, got %d: %v", len(diffs), diffs)
	}

	// 2. Branch mismatch, ahead commits, and a dirty working tree.
	resDiff := &NodeCompareResult{
		WorkspaceExists: true,
		RemoteOS:        "windows",
		Git: &GitComparison{
			Local:        GitStatusInfo{Branch: "feat", IsClean: false, ModifiedFiles: []string{"a.txt"}},
			Remote:       GitStatusInfo{Branch: "main", IsClean: true},
			BranchMatch:  false,
			CommitStatus: "ahead",
			AheadCount:   1,
		},
		Untracked: &UntrackedComparison{LocalOnlyCount: 1},
	}
	diffs2 := resDiff.CollectDifferences()
	if len(diffs2) < 3 {
		t.Errorf("expected at least 3 differences, got %d: %v", len(diffs2), diffs2)
	}
}
