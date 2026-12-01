package evac

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	"agents_management/internal/compare"
)

func TestCheckPreflightBlockers(t *testing.T) {
	// 1. Matching clean workspaces have no blockers.
	cleanRes := &compare.NodeCompareResult{
		Git: &compare.GitComparison{
			CommitStatus: "in_sync",
			BranchMatch:  true,
			Remote: compare.GitStatusInfo{
				IsClean: true,
			},
		},
		Untracked: &compare.UntrackedComparison{
			RemoteOnlyCount: 0,
			MismatchCount:   0,
		},
	}
	blockers := CheckPreflightBlockers(cleanRes)
	if len(blockers) != 0 {
		t.Errorf("expected 0 blockers for clean workspace, got %d: %v", len(blockers), blockers)
	}

	// 2. The remote has additional commits: local is behind or histories diverge.
	aheadRes := &compare.NodeCompareResult{
		Git: &compare.GitComparison{
			CommitStatus: "behind",
			BehindCount:  2,
			BranchMatch:  true,
			Remote: compare.GitStatusInfo{
				IsClean:         true,
				HeadCommitShort: "abc1234",
				HeadCommitMsg:   "feat: remote commit",
			},
		},
	}
	blockers = CheckPreflightBlockers(aheadRes)
	if len(blockers) != 1 || !strings.Contains(blockers[0], "Remote has 2 commit(s) ahead") {
		t.Errorf("expected commit blocker, got %v", blockers)
	}

	// 3. The remote has uncommitted changes or untracked files.
	dirtyRes := &compare.NodeCompareResult{
		Git: &compare.GitComparison{
			CommitStatus: "in_sync",
			BranchMatch:  true,
			Remote: compare.GitStatusInfo{
				IsClean:       false,
				ModifiedFiles: []string{"main.go", "config.json"},
			},
		},
		Untracked: &compare.UntrackedComparison{
			RemoteOnlyCount: 3,
		},
	}
	blockers = CheckPreflightBlockers(dirtyRes)
	if len(blockers) != 2 {
		t.Errorf("expected 2 blockers (dirty + untracked), got %d: %v", len(blockers), blockers)
	}
}

func TestTrashEntryMetadata(t *testing.T) {
	now := time.Now()
	entry := TrashEntry{
		RelPath:      "project-a",
		TrashRel:     "project-a_20261116",
		OriginalPath: "~/Works/project-a",
		TrashPath:    "~/Works/.trash/project-a_20261116",
		EvacuatedAt:  now.Format(time.RFC3339),
		Timestamp:    now.Unix(),
		Branch:       "main",
		HeadCommit:   "7805723",
		Forced:       true,
	}

	data, err := json.Marshal([]TrashEntry{entry})
	if err != nil {
		t.Fatalf("failed to marshal TrashEntry: %v", err)
	}

	var parsed []TrashEntry
	if err := json.Unmarshal(data, &parsed); err != nil {
		t.Fatalf("failed to unmarshal TrashEntry: %v", err)
	}

	if len(parsed) != 1 || parsed[0].RelPath != "project-a" || parsed[0].Timestamp != now.Unix() || !parsed[0].Forced {
		t.Errorf("unexpected parsed entry: %+v", parsed[0])
	}
}
